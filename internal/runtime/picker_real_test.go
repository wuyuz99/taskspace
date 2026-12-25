package runtime_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	tsexec "github.com/wuyuz99/taskspace/internal/exec"
	"github.com/wuyuz99/taskspace/internal/runtime"
)

// On a private server: starting a task binds prefix W to a tree of every
// task's windows, and only theirs; a key the user bound is kept.
func TestRealTmuxPickerBinding(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}
	dir, err := os.MkdirTemp("", "tspace-pick-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() })
	tmux := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("tmux", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	tmux("new-session", "-d", "-s", "mine", "-n", "notes", "sleep 60")
	tm := runtime.NewTmux(tsexec.Real())
	tm.StopGrace = 0
	for _, s := range []string{"tspace@a", "tspace@b"} {
		if err := tm.Start(context.Background(), s, []runtime.Window{{Name: "api", Command: []string{"sleep", "60"}}, {Name: "_logs", Command: []string{"sleep", "60"}}}); err != nil {
			t.Fatalf("Start %s: %v", s, err)
		}
	}

	binding := tmux("list-keys", "-T", "prefix", "W")
	if !strings.Contains(binding, "choose-tree -Zw") {
		t.Fatalf("prefix W = %q, want the picker", binding)
	}
	// The binding's filter, as tree mode applies it, keeps both tasks'
	// windows and none of the other session's.
	filter := binding[strings.Index(binding, `-f "`)+4:]
	filter = filter[:strings.Index(filter, `"`)]
	got := tmux("list-windows", "-a", "-f", filter, "-F", "#{session_name}:#{window_name}")
	if want := "tspace@a:api\ntspace@a:_logs\ntspace@b:api\ntspace@b:_logs"; got != want {
		t.Errorf("picker rows =\n%s\nwant\n%s", got, want)
	}

	tmux("bind-key", "-T", "prefix", "W", "display-message", "mine")
	if err := tm.Start(context.Background(), "tspace@a", []runtime.Window{{Name: "api"}}); err != nil {
		t.Fatal(err)
	}
	if binding := tmux("list-keys", "-T", "prefix", "W"); !strings.Contains(binding, "display-message mine") {
		t.Errorf("prefix W = %q, want the user's binding kept", binding)
	}
}
