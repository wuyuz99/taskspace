package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// On a private server: starting a task binds prefix W to a tree of every
// task's windows, and only theirs; a changed key moves the picker, and a key
// the user bound is kept.
func TestRealTmuxPickerBinding(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}
	dir, err := os.MkdirTemp("", "tspace-pick-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	r := isolatedRunner{filepath.Join(dir, "socket")}
	tmux := func(args ...string) string {
		t.Helper()
		res, err := r.Run(ctx(), "", append([]string{"tmux"}, args...)...)
		if err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, res.Stderr)
		}
		return strings.TrimSpace(res.Stdout)
	}
	t.Cleanup(func() { r.Run(ctx(), "", "tmux", "kill-server") })

	tmux("new-session", "-d", "-s", "mine", "-n", "notes", "sleep 60")
	tm := NewTmux(r)
	tm.StopGrace = 0
	for _, s := range []string{"tspace@a", "tspace@b"} {
		if err := tm.Start(ctx(), s, []Window{{Name: "api", Command: []string{"sleep", "60"}}, {Name: "_logs", Command: []string{"sleep", "60"}}}); err != nil {
			t.Fatalf("Start %s: %v", s, err)
		}
	}

	if binding := tmux("list-keys", "-T", "prefix", "W"); !strings.Contains(binding, "choose-tree -Zw") {
		t.Fatalf("prefix W = %q, want the picker", binding)
	}
	// The filter, as tree mode applies it, keeps both tasks' windows and none
	// of the other session's.
	got := tmux("list-windows", "-a", "-f", pickerFilter, "-F", "#{session_name}:#{window_name}")
	if want := "tspace@a:api\ntspace@a:_logs\ntspace@b:api\ntspace@b:_logs"; got != want {
		t.Errorf("picker rows =\n%s\nwant\n%s", got, want)
	}

	// Newer tmux binds T by default (select-pane -T); free it, as a user would.
	tmux("unbind-key", "-T", "prefix", "T")
	tmux("set-option", "-g", pickerKeyOption, "T")
	tm.ensurePicker(ctx())
	if _, err := r.Run(ctx(), "", "tmux", "list-keys", "-T", "prefix", "W"); err == nil {
		t.Errorf("prefix W still bound after the key moved to T")
	}
	if binding := tmux("list-keys", "-T", "prefix", "T"); !strings.Contains(binding, "choose-tree -Zw") {
		t.Errorf("prefix T = %q, want the picker", binding)
	}

	tmux("set-option", "-gu", pickerKeyOption)
	tmux("unbind-key", "-T", "prefix", "T")
	tmux("set-option", "-gu", pickerBoundOption)
	tmux("bind-key", "-T", "prefix", "W", "display-message", "mine")
	tm.ensurePicker(ctx())
	if binding := tmux("list-keys", "-T", "prefix", "W"); !strings.Contains(binding, "display-message mine") {
		t.Errorf("prefix W = %q, want the user's binding kept", binding)
	}
}
