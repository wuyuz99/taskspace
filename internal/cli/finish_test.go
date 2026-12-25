package cli

import (
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wuyuz99/taskspace/internal/runtime/runtimetest"
	"github.com/wuyuz99/taskspace/internal/task"
)

func TestTaskCreateStart(t *testing.T) {
	h := newHarness(t)
	rt := runtimetest.New()
	h.app.Runtime = rt
	if err := h.exec(t, h.app.newTaskCmd(), "create", "PAY-1", "--agent", "claude", "--repo", "backend="+h.repo, "--start"); err != nil {
		t.Fatal(err)
	}
	tk := h.load(t, "PAY-1")
	if _, err := os.Stat(tk.Repos["backend"].Worktree); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}
	if _, ok := startedWindow(rt, "backend"); !ok {
		t.Fatalf("session not started: %+v", started(rt))
	}
	if !strings.Contains(h.out.String(), "session tspace@PAY-1 is up") {
		t.Fatalf("out:\n%s", h.out.String())
	}
}

func TestTaskCreateStartNeedsARepo(t *testing.T) {
	h := newHarness(t)
	if err := h.exec(t, h.app.newTaskCmd(), "create", "PAY-1", "--start"); err == nil || !strings.Contains(err.Error(), "--start needs a repository") {
		t.Fatalf("create --start = %v", err)
	}
	if h.app.Store.Exists("PAY-1") {
		t.Fatal("refused create still made the task")
	}
}

// A start that fails leaves the task created, and says so.
func TestTaskCreateStartFailureKeepsTheTask(t *testing.T) {
	h := newHarness(t)
	h.fake().Fail(runtimetest.OpStart, os.ErrPermission)
	err := h.exec(t, h.app.newTaskCmd(), "create", "PAY-1", "--repo", "backend="+h.repo, "--start")
	if err == nil || !strings.Contains(err.Error(), "was created, but starting it failed") {
		t.Fatalf("create --start = %v", err)
	}
	if !h.app.Store.Exists("PAY-1") {
		t.Fatal("task gone after a failed start")
	}
}

func TestCleanRmFinishesTheTask(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	if err := h.app.Store.WriteNote("PAY-1", task.BriefFile, "# brief\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm"); err != nil {
		t.Fatal(err)
	}
	if h.app.Store.Exists("PAY-1") {
		t.Fatal("record still there")
	}
	for _, p := range []string{tk.Repos[tk.RepoNames()[0]].Worktree, h.app.Store.TaskDir("PAY-1")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still there: %v", p, err)
		}
	}
	if !strings.Contains(h.out.String(), "removed task PAY-1") || !strings.Contains(h.out.String(), "TASK.md") {
		t.Fatalf("out:\n%s", h.out.String())
	}
}

// A refused clean must not delete the record either.
func TestCleanRmRefusedKeepsTheRecord(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	if err := os.WriteFile(tk.Repos[tk.RepoNames()[0]].Worktree+"/wip.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm"); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("clean --rm = %v", err)
	}
	if !h.app.Store.Exists("PAY-1") {
		t.Fatal("refused clean deleted the record")
	}
}

func TestCleanRmOfTaskWithoutRepos(t *testing.T) {
	h := newHarness(t)
	if err := h.exec(t, h.app.newTaskCmd(), "create", "PAY-1"); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm"); err != nil {
		t.Fatal(err)
	}
	if h.app.Store.Exists("PAY-1") {
		t.Fatal("record still there")
	}
}

// A task emptied by repo rm may still have a session and worktrees on disk:
// clean --rm stops the one and keeps the record while the others remain.
func TestCleanRmOfEmptiedTask(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	repo := tk.RepoNames()[0]
	if err := h.exec(t, h.app.newRepoCmd(), "rm", "PAY-1", repo, "--keep-worktree"); err != nil {
		t.Fatal(err)
	}
	rt := sessionWith("PAY-1")
	h.app.Runtime = rt
	err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm")
	if err == nil || !strings.Contains(err.Error(), "kept the record of PAY-1") || !strings.Contains(err.Error(), repo) {
		t.Fatalf("clean --rm = %v", err)
	}
	if !stopped(rt) {
		t.Error("session left running")
	}
	if !h.app.Store.Exists("PAY-1") {
		t.Fatal("record deleted while a worktree is left")
	}
}

// A branch --delete-branch had to keep outlives the record, and clean says so.
func TestCleanRmWarnsAboutKeptBranch(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	wt := tk.Repos[tk.RepoNames()[0]].Worktree
	if err := os.WriteFile(wt+"/new.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "new.txt"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "unpushed"}} {
		c := osexec.Command("git", args...)
		c.Dir = wt
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--delete-branch", "--rm"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.errb.String(), "kept branch") || !strings.Contains(h.errb.String(), "no task will refer to it") {
		t.Fatalf("stderr:\n%s", h.errb.String())
	}
}

// handMade adds a linked worktree of the harness's repository to a task's
// directory with plain git, as a person would.
func (h *harness) handMade(t *testing.T, taskName, dir string, args ...string) string {
	t.Helper()
	path := h.app.Store.WorktreePath(taskName, dir)
	gitIn(t, h.repo, append([]string{"worktree", "add", "-q"}, append(args, path)...)...)
	return path
}

// A worktree tspace did not create keeps the record, and the error says how
// to remove it too; --all-worktrees does, and keeps its branch.
func TestCleanRmAllWorktrees(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	extra := h.handMade(t, "PAY-1", "extra", "-b", "by-hand")

	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--all-worktrees"); err == nil || !strings.Contains(err.Error(), "needs --rm") {
		t.Fatalf("--all-worktrees without --rm = %v", err)
	}
	err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm")
	if err == nil || !strings.Contains(err.Error(), "still holds extra") || !strings.Contains(err.Error(), "tspace clean PAY-1 --rm --all-worktrees") {
		t.Fatalf("clean --rm = %v", err)
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatalf("clean --rm removed it: %v", err)
	}

	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm", "--all-worktrees", "--delete-branch"); err != nil {
		t.Fatal(err)
	}
	if h.app.Store.Exists("PAY-1") {
		t.Error("record still there")
	}
	if _, err := os.Stat(h.app.Store.TaskDir("PAY-1")); !os.IsNotExist(err) {
		t.Errorf("task directory still there: %v", err)
	}
	if got := gitIn(t, h.repo, "branch", "--list", "by-hand"); got == "" {
		t.Error("its branch was deleted")
	}
	if !strings.Contains(h.errb.String(), "kept branch by-hand") {
		t.Errorf("stderr:\n%s", h.errb.String())
	}
	if got := gitIn(t, h.repo, "branch", "--list", tk.Repos[tk.RepoNames()[0]].Branch); got != "" {
		t.Errorf("the task's own merged branch was kept: %q", got)
	}
}

// Work in an unrecorded worktree refuses the whole clean before anything is
// stopped or removed, the recorded worktrees included.
func TestCleanRmAllWorktreesRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		setup func(t *testing.T, h *harness, tk *task.Task, extra string)
		want  string
	}{
		"dirty": {[]string{"-b", "by-hand"}, func(t *testing.T, h *harness, _ *task.Task, extra string) {
			if err := os.WriteFile(filepath.Join(extra, "wip.txt"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "extra: 1 uncommitted change"},
		"locked": {[]string{"-b", "by-hand"}, func(t *testing.T, h *harness, _ *task.Task, extra string) {
			gitIn(t, h.repo, "worktree", "lock", extra)
		}, "extra: worktree is locked"},
		"detached": {[]string{"--detach"}, func(t *testing.T, h *harness, _ *task.Task, extra string) {
			commitFile(t, extra, "new.txt", "x\n", "only here")
		}, "extra: detached HEAD"},
		// The only ref holding its commit is the branch about to be deleted.
		"detached on the task's branch": {[]string{"--detach"}, func(t *testing.T, h *harness, tk *task.Task, extra string) {
			r := tk.Repos[tk.RepoNames()[0]]
			commitFile(t, extra, "new.txt", "x\n", "on the task's branch")
			gitIn(t, r.Worktree, "reset", "-q", "--hard", gitIn(t, extra, "rev-parse", "HEAD"))
		}, "extra: detached HEAD"},
		"another task's": {[]string{"-b", "by-hand"}, func(t *testing.T, h *harness, _ *task.Task, extra string) {
			other, err := h.app.Store.Create("other")
			if err != nil {
				t.Fatal(err)
			}
			other.SetRepo("theirs", task.Repo{Path: h.repo, Branch: "by-hand", Worktree: extra})
			if err := h.app.Store.Save(other); err != nil {
				t.Fatal(err)
			}
		}, "is other's theirs"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			gitIdentity(t)
			tk := h.startedTask(t, "PAY-1")
			extra := h.handMade(t, "PAY-1", "extra", tc.args...)
			tc.setup(t, h, tk, extra)
			rt := sessionWith("PAY-1")
			h.app.Runtime = rt

			err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm", "--all-worktrees", "--delete-branch")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("clean = %v, want %q", err, tc.want)
			}
			if stopped(rt) {
				t.Error("a refused clean stopped the session")
			}
			for _, dir := range []string{extra, tk.Repos[tk.RepoNames()[0]].Worktree} {
				if _, err := os.Stat(dir); err != nil {
					t.Errorf("a refused clean removed %s: %v", dir, err)
				}
			}
			if !h.app.Store.Exists("PAY-1") {
				t.Error("a refused clean deleted the record")
			}
		})
	}
}

// It reaches a task emptied by repo rm --keep-worktree too, and leaves
// whatever is not a linked worktree, keeping the record for it.
func TestCleanRmAllWorktreesOfEmptiedTask(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	repo := tk.RepoNames()[0]
	if err := h.exec(t, h.app.newRepoCmd(), "rm", "PAY-1", repo, "--keep-worktree"); err != nil {
		t.Fatal(err)
	}
	clone := h.app.Store.WorktreePath("PAY-1", "clone")
	gitIn(t, h.repo, "clone", "-q", h.repo, clone)

	err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm", "--all-worktrees")
	if err == nil || !strings.Contains(err.Error(), "still holds clone,") || strings.Contains(err.Error(), "--all-worktrees") {
		t.Fatalf("clean = %v", err)
	}
	if _, err := os.Stat(tk.Repos[repo].Worktree); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}
	if _, err := os.Stat(clone); err != nil {
		t.Errorf("clone removed: %v", err)
	}
	if err := os.RemoveAll(clone); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm", "--all-worktrees"); err != nil {
		t.Fatal(err)
	}
	if h.app.Store.Exists("PAY-1") {
		t.Error("record still there")
	}
}

// The task's own branch, checked out in a worktree it does not record, is
// deleted all the same: that worktree goes first.
func TestCleanRmAllWorktreesFreesTheTasksBranch(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	r := tk.Repos[tk.RepoNames()[0]]
	gitIn(t, r.Worktree, "checkout", "-q", "--detach")
	gitIn(t, h.repo, "worktree", "add", "-q", h.app.Store.WorktreePath("PAY-1", "extra"), r.Branch)

	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm", "--all-worktrees", "--delete-branch"); err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, h.repo, "branch", "--list", r.Branch); got != "" {
		t.Errorf("merged branch kept: %q", got)
	}
	if h.errb.Len() > 0 {
		t.Errorf("stderr:\n%s", h.errb)
	}
}

// A worktree whose repository is gone is left where it is, and stops neither
// the others from going nor the hint about them.
func TestCleanRmAllWorktreesSkipsABrokenOne(t *testing.T) {
	h := newHarness(t)
	h.startedTask(t, "PAY-1")
	extra := h.handMade(t, "PAY-1", "extra", "-b", "by-hand")
	broken := h.app.Store.WorktreePath("PAY-1", "broken")
	if err := os.Mkdir(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: "+filepath.Join(t.TempDir(), "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm"); err == nil || !strings.Contains(err.Error(), "--all-worktrees") {
		t.Fatalf("clean --rm = %v", err)
	}
	err := h.exec(t, h.app.newCleanCmd(), "PAY-1", "--rm", "--all-worktrees")
	if err == nil || !strings.Contains(err.Error(), "still holds broken,") {
		t.Fatalf("clean = %v", err)
	}
	if _, err := os.Stat(extra); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}
	if _, err := os.Stat(broken); err != nil {
		t.Errorf("the broken one was removed: %v", err)
	}
}
