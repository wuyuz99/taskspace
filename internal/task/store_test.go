package task

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	return NewStore(t.TempDir())
}

func TestCreateAndLoadRoundTrip(t *testing.T) {
	s := newTestStore(t)

	created, err := s.Create("checkout-redesign")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	created.SetRepo("backend", Repo{
		Path:       "/src/backend",
		Branch:     DefaultBranch("checkout-redesign"),
		Base:       "origin/main",
		Worktree:   s.WorktreePath("checkout-redesign", "backend"),
		PostCreate: "cp ../../.env .",
		Agent:      []string{"claude"},
	})
	if err := s.Save(created); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := s.Load("checkout-redesign")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Name != "checkout-redesign" {
		t.Errorf("Name = %q, want checkout-redesign", got.Name)
	}
	be, ok := got.Repo("backend")
	if !ok {
		t.Fatal("backend repo missing after round trip")
	}
	if be.Base != "origin/main" {
		t.Errorf("Base = %q, want origin/main", be.Base)
	}
	if be.PostCreate != "cp ../../.env ." {
		t.Errorf("PostCreate = %q", be.PostCreate)
	}
	if len(be.Agent) != 1 || be.Agent[0] != "claude" {
		t.Errorf("Agent = %v, want [claude]", be.Agent)
	}
}

func TestCreateRefusesDuplicate(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Create("dup"); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	_, err := s.Create("dup")
	if !errors.Is(err, ErrExists) {
		t.Fatalf("second Create error = %v, want ErrExists", err)
	}
}

func TestLoadMissingTask(t *testing.T) {
	s := newTestStore(t)
	_, err := s.Load("nope")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load error = %v, want ErrNotFound", err)
	}
}

func TestDeleteMissingTask(t *testing.T) {
	s := newTestStore(t)
	if err := s.Delete("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete error = %v, want ErrNotFound", err)
	}
}

// Save must not leave a partially written file behind, and must not leave temp
// files lying around in the tasks directory.
func TestSaveIsAtomicAndLeavesNoTempFiles(t *testing.T) {
	s := newTestStore(t)
	tk := New("atomic")
	for i := 0; i < 5; i++ {
		tk.SetRepo("r", Repo{Path: "/src/r", Branch: "agent/atomic", Worktree: "/wt/r"})
		if err := s.Save(tk); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}

	entries, err := os.ReadDir(s.TasksDir())
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("tasks dir has %d entries (%v), want exactly atomic.json", len(entries), names)
	}
	if entries[0].Name() != "atomic.json" {
		t.Errorf("leftover file %q", entries[0].Name())
	}
}

func TestListIsSortedAndSkipsNonTaskFiles(t *testing.T) {
	s := newTestStore(t)
	for _, n := range []string{"zeta", "alpha", "mid"} {
		if _, err := s.Create(n); err != nil {
			t.Fatalf("Create %s: %v", n, err)
		}
	}
	// Junk that must be ignored: a stray temp file and a non-JSON file.
	mustWrite(t, filepath.Join(s.TasksDir(), ".alpha.123.tmp"), "{}")
	mustWrite(t, filepath.Join(s.TasksDir(), "README.txt"), "not a task")

	tasks, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var got []string
	for _, tk := range tasks {
		got = append(got, tk.Name)
	}
	want := []string{"alpha", "mid", "zeta"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("List = %v, want %v", got, want)
	}
}

func TestListReportsUnreadableRecordsWithoutHidingTheRest(t *testing.T) {
	s := newTestStore(t)
	for _, n := range []string{"alpha", "zeta"} {
		if _, err := s.Create(n); err != nil {
			t.Fatalf("Create %s: %v", n, err)
		}
	}
	mustWrite(t, filepath.Join(s.TasksDir(), "corrupt.json"), "{not json")

	tasks, err := s.List()
	var skipped *SkippedError
	if !errors.As(err, &skipped) || len(skipped.Errs) != 1 {
		t.Fatalf("List = %v, want one skipped entry", err)
	}
	if len(tasks) != 2 || tasks[0].Name != "alpha" || tasks[1].Name != "zeta" {
		t.Errorf("readable tasks were dropped: %+v", tasks)
	}
}

// Records stay 0600 at every stage rather than widening to 0644 on the first
// update, matching the note files they point at.
func TestSavedRecordsAreOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful here")
	}
	s := newTestStore(t)
	created, err := s.Create("private")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for _, stage := range []string{"created", "updated"} {
		info, err := os.Stat(filepath.Join(s.TasksDir(), "private.json"))
		if err != nil {
			t.Fatalf("stat (%s): %v", stage, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("mode when %s = %o, want 600", stage, got)
		}
		created.Title = "second pass"
		if err := s.Save(created); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}
}

func TestListOnMissingDirectoryIsEmptyNotError(t *testing.T) {
	s := NewStore(filepath.Join(t.TempDir(), "does-not-exist"))
	tasks, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(tasks) != 0 {
		t.Errorf("List = %v, want empty", tasks)
	}
}

func TestValidateNameRejectsUnsafeNames(t *testing.T) {
	bad := []string{
		"", ".", "..",
		"has/slash", `has\backslash`,
		"has:colon", "has space", "-leading-dash", "has?question",
		"has$dollar", "café",
	}
	for _, n := range bad {
		if err := ValidateName("task", n); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", n)
		}
	}

	// Dots are allowed: repo names legitimately contain them. The tmux layer
	// sanitizes them when building a session name, since tmux reads '.' as
	// target syntax.
	good := []string{"checkout-redesign", "payments_fix", "task123", "a", "checkout.redesign"}
	for _, n := range good {
		if err := ValidateName("task", n); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", n, err)
		}
	}
}

func TestLoadRejectsUnsafeNameBeforeTouchingDisk(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Load("../../etc/passwd"); err == nil {
		t.Fatal("Load with traversal in name = nil, want error")
	}
}

func TestPathsFollowConvention(t *testing.T) {
	s := NewStore("/state")
	if got, want := s.WorktreePath("t1", "backend"), filepath.Join("/state", "worktrees", "t1", "backend"); got != want {
		t.Errorf("WorktreePath = %q, want %q", got, want)
	}
	// Reserved so worktrees can reach it as ../.context/ without a later migration.
	if got, want := s.ContextDir("t1"), filepath.Join("/state", "worktrees", "t1", ".context"); got != want {
		t.Errorf("ContextDir = %q, want %q", got, want)
	}
}

func TestDefaultRootHonoursAWRoot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TSPACE_ROOT", dir)
	got, err := DefaultRoot()
	if err != nil {
		t.Fatalf("DefaultRoot: %v", err)
	}
	if got != dir {
		t.Errorf("DefaultRoot = %q, want %q", got, dir)
	}
}

func TestRepoNamesAreSorted(t *testing.T) {
	tk := New("t")
	for _, n := range []string{"infra", "backend", "frontend"} {
		tk.SetRepo(n, Repo{})
	}
	got := strings.Join(tk.RepoNames(), ",")
	if got != "backend,frontend,infra" {
		t.Errorf("RepoNames = %s, want backend,frontend,infra", got)
	}
}

func TestAgentLabelDefaultsToShell(t *testing.T) {
	if got := (Repo{}).AgentLabel(); got != "shell" {
		t.Errorf("AgentLabel() = %q, want shell", got)
	}
	if got := (Repo{Agent: []string{"/usr/local/bin/claude", "--foo"}}).AgentLabel(); got != "claude" {
		t.Errorf("AgentLabel() = %q, want claude", got)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// Records written before tasks had a root agent must load and save unchanged.
func TestTaskAgentIsOptionalInRecords(t *testing.T) {
	s := newTestStore(t)
	if err := os.MkdirAll(s.TasksDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	old := `{"version":1,"name":"old","repos":{"backend":{"path":"/src/backend","branch":"agent/old","worktree":"/w","agent":["codex"]}}}`
	if err := os.WriteFile(filepath.Join(s.TasksDir(), "old.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	tk, err := s.Load("old")
	if err != nil {
		t.Fatal(err)
	}
	if tk.Agent != nil || tk.AgentLabel() != "shell" {
		t.Fatalf("Agent = %q, label %q", tk.Agent, tk.AgentLabel())
	}
	if err := s.Save(tk); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(s.TasksDir(), "old.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), `"agent"`) != 1 {
		t.Fatalf("task-level agent written for a task without one:\n%s", b)
	}

	tk.Agent = []string{"claude"}
	if err := s.Save(tk); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load("old"); err != nil || len(got.Agent) != 1 || got.Agent[0] != "claude" {
		t.Fatalf("round trip: %v %v", got, err)
	}
}

func TestOpenAndInitUseTheDefaultRoot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv("TSPACE_ROOT", dir)
	s, err := Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.Root() != dir {
		t.Fatalf("Root = %q, want %q", s.Root(), dir)
	}
	if err := s.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	for _, d := range []string{s.TasksDir(), s.WorktreesDir()} {
		if info, err := os.Stat(d); err != nil || !info.IsDir() {
			t.Errorf("%s not created: %v", d, err)
		}
	}
	// Init is idempotent.
	if err := s.Init(); err != nil {
		t.Fatalf("second Init: %v", err)
	}
}

func TestDefaultRootFallsBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TSPACE_ROOT", "   ")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	got, err := DefaultRoot()
	if err != nil {
		t.Fatalf("DefaultRoot: %v", err)
	}
	if want := filepath.Join(home, ".tspace"); got != want {
		t.Errorf("DefaultRoot = %q, want %q", got, want)
	}
}

func TestDefaultRootMakesARelativeRootAbsolute(t *testing.T) {
	t.Setenv("TSPACE_ROOT", "rel-state")
	got, err := DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) || filepath.Base(got) != "rel-state" {
		t.Errorf("DefaultRoot = %q, want an absolute path ending in rel-state", got)
	}
}

func TestSkippedErrorListsAndUnwrapsEveryEntry(t *testing.T) {
	first, second := errors.New("bad one"), errors.New("bad two")
	err := SkippedError{Errs: []error{first, second}}.orNil()
	if got := err.Error(); got != "skipped unreadable entries: bad one; bad two" {
		t.Errorf("Error() = %q", got)
	}
	if !errors.Is(err, first) || !errors.Is(err, second) {
		t.Error("errors.Is does not see the skipped entries")
	}
	if (SkippedError{}).orNil() != nil {
		t.Error("an empty SkippedError is not nil")
	}
}

func TestStoreFailuresAreReported(t *testing.T) {
	// A file where the state root should be makes every directory unwritable.
	root := filepath.Join(t.TempDir(), "root")
	mustWrite(t, root, "")
	s := NewStore(root)
	if err := s.Init(); err == nil {
		t.Error("Init succeeded under a file")
	}
	if err := s.Save(New("t")); err == nil {
		t.Error("Save succeeded under a file")
	}
	if _, err := s.Create("t"); err == nil {
		t.Error("Create succeeded under a file")
	}
	if err := s.Save(New("../escape")); err == nil {
		t.Error("Save accepted an unsafe name")
	}
	if _, err := s.Create("../escape"); err == nil {
		t.Error("Create accepted an unsafe name")
	}
	if err := s.Delete("../escape"); err == nil {
		t.Error("Delete accepted an unsafe name")
	}
}

func TestSaveAndDeleteRefuseADirectoryInPlaceOfARecord(t *testing.T) {
	s := newTestStore(t)
	// A directory with the record's name cannot be replaced or removed as a file.
	dir := filepath.Join(s.TasksDir(), "t.json")
	if err := os.MkdirAll(filepath.Join(dir, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(New("t")); err == nil {
		t.Error("Save replaced a directory")
	}
	if err := s.Delete("t"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Delete of a non-empty directory = %v, want a real error", err)
	}
	if _, err := s.Load("t"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("Load of a directory = %v, want a read error", err)
	}
	// Whatever failed, no temp file is left behind.
	entries, _ := os.ReadDir(s.TasksDir())
	if len(entries) != 1 {
		t.Errorf("tasks dir holds %d entries, want only the directory", len(entries))
	}
}

func TestDeleteRemovesTheRecord(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Create("t"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("t"); err != nil {
		t.Fatal(err)
	}
	if s.Exists("t") {
		t.Fatal("record survived Delete")
	}
}

func TestNearestRootNeedsBothStateDirectories(t *testing.T) {
	dir := t.TempDir()
	below := filepath.Join(dir, "tasks", "sub")
	if err := os.MkdirAll(below, 0o755); err != nil {
		t.Fatal(err)
	}
	// A project's own tasks folder and config.json do not make a root.
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := NearestRoot(below); got != "" {
		t.Fatalf("NearestRoot = %q, want none", got)
	}
	if err := NewStore(dir).Init(); err != nil {
		t.Fatal(err)
	}
	if got := NearestRoot(below); got != dir {
		t.Fatalf("NearestRoot = %q, want %q", got, dir)
	}
}

func TestCommitRename(t *testing.T) {
	s := NewStore(t.TempDir())
	original := New("OLD")
	if err := s.CreatePrepared(original); err != nil {
		t.Fatal(err)
	}
	renamed := *original
	renamed.Name = "NEW"
	if err := s.CommitRename("OLD", &renamed); err != nil {
		t.Fatal(err)
	}
	if s.Exists("OLD") || !s.Exists("NEW") {
		t.Fatal("record identity not moved")
	}
	missing := New("missing")
	if err := s.CommitRename("absent", missing); err == nil || s.Exists("missing") {
		t.Fatalf("failed rename left record: %v", err)
	}
	if err := s.CommitRename("../bad", New("safe")); err == nil || s.Exists("safe") {
		t.Fatalf("unsafe rename: %v", err)
	}
	if err := s.CommitRename("NEW", New("NEW")); !errors.Is(err, ErrExists) || !s.Exists("NEW") {
		t.Fatalf("overwrite: %v", err)
	}
}

// A command started through env is labelled with what env runs, as an
// unsaved window running it is.
func TestCommandLabelLooksPastEnv(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{nil, "shell"},
		{[]string{"lazygit"}, "lazygit"},
		{[]string{"env", "TERM=xterm-256color", "lazygit"}, "lazygit"},
		{[]string{"/usr/bin/env", "-u", "GIT_DIR", "-i", "A=1", "B=2", "/opt/bin/claude", "--resume"}, "claude"},
		{[]string{"env", "--", "codex"}, "codex"},
		{[]string{"env", "-C", "/tmp", "--unset=X", "npx", "x"}, "npx"},
		{[]string{"env", "-S", "claude --resume"}, "claude"},
		{[]string{"env", "--split-string=A=1 codex -x", "y"}, "codex"},
		{[]string{"env", "-P", "/usr/local/bin", "lazygit"}, "lazygit"},
		{[]string{"env", "-iu", "GIT_DIR", "lazygit"}, "lazygit"},
		{[]string{"env", "-uGIT_DIR", "lazygit"}, "lazygit"},
		{[]string{"env", "-u"}, "env"},
		{[]string{"env", "A=1"}, "env"},
		{[]string{"env"}, "env"},
	} {
		if got := CommandLabel(c.argv); got != c.want {
			t.Errorf("CommandLabel(%q) = %q, want %q", c.argv, got, c.want)
		}
	}
}
