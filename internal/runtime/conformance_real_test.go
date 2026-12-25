package runtime_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tsexec "github.com/wuyuz99/taskspace/internal/exec"
	"github.com/wuyuz99/taskspace/internal/runtime"
	"github.com/wuyuz99/taskspace/internal/runtime/runtimetest"
)

// The same cases as runtimetest's fake, on a private tmux server.
func TestRealTmuxConformance(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}
	// Socket length is limited on Unix; Go's per-test directory can be long.
	dir, err := os.MkdirTemp("", "tspace-conf-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Cleanup(func() { exec.Command("tmux", "kill-server").Run() })

	var n atomic.Int32
	runtimetest.Conformance(t, func(*testing.T) runtimetest.Target {
		tm := runtime.NewTmux(tsexec.Real())
		tm.StopGrace = 0
		return runtimetest.Target{
			Runtime: tm,
			Session: func(*testing.T) string { return fmt.Sprintf("tspace@conf-%d", n.Add(1)) },
		}
	})
}

// zellij has no private-socket option, so sessions get names no person would
// use, and it needs a client to add a tab.
func TestRealZellijConformance(t *testing.T) {
	if _, err := exec.LookPath("zellij"); err != nil {
		t.Skip("zellij unavailable")
	}
	z := runtime.NewZellij(tsexec.Real())
	z.StopGrace = 0
	if err := z.Available(context.Background()); err != nil {
		t.Skip(err)
	}
	t.Setenv("ZELLIJ", "")

	var n atomic.Int32
	runtimetest.Conformance(t, func(*testing.T) runtimetest.Target {
		return runtimetest.Target{
			Runtime:     z,
			NeedsClient: true,
			// Not checked on zellij: tspace relies on it only for tmux.
			KeepsEmptySession: true,
			Session: func(t *testing.T) string {
				s := fmt.Sprintf("tspace@zc-%d-%d", os.Getpid(), n.Add(1))
				t.Cleanup(func() {
					exec.Command("zellij", "kill-session", s).Run()
					exec.Command("zellij", "delete-session", s).Run()
				})
				return s
			},
		}
	})
}

// The herdr adapter in docs/, through tspace's adapter protocol, in herdr
// sessions named apart so it can't touch anyone's workspaces.
func TestRealHerdrAdapterConformance(t *testing.T) {
	for _, bin := range []string{"herdr", "jq", "sh"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " unavailable")
		}
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "docs", "tspace-mux-herdr.sh"))
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("tspace-conf-%d-", os.Getpid())
	t.Setenv("TSPACE_HERDR_PREFIX", prefix)
	t.Setenv("HERDR_ENV", "")
	t.Setenv("TSPACE_HERDR_GRACE", "0")
	// Run from inside a herdr pane, this would point at that pane's server.
	if v, ok := os.LookupEnv("HERDR_SOCKET_PATH"); ok {
		os.Unsetenv("HERDR_SOCKET_PATH")
		t.Cleanup(func() { os.Setenv("HERDR_SOCKET_PATH", v) })
	}
	// Stop ends a task's herdr session; this is for a test that failed first.
	t.Cleanup(func() {
		for _, name := range herdrSessions(prefix) {
			exec.Command("herdr", "session", "stop", name).Run()
			exec.Command("herdr", "session", "delete", name).Run()
		}
	})

	a := runtime.NewAdapter("herdr", []string{"sh", script}, tsexec.Real())
	if err := a.Available(context.Background()); err != nil {
		t.Fatal(err)
	}

	// One herdr server per task (#215).
	t.Run("server per task", func(t *testing.T) {
		ctx := context.Background()
		for _, s := range []string{"tspace@hs-a", "tspace@hs-b"} {
			if err := a.Start(ctx, s, []runtime.Window{{Name: "root", Dir: t.TempDir()}}); err != nil {
				t.Fatal(err)
			}
		}
		want := []string{prefix + "tspace_hs-a", prefix + "tspace_hs-b"}
		got := herdrSessions(prefix)
		slices.Sort(got) // herdr's order is not documented
		if !slices.Equal(got, want) {
			t.Errorf("herdr sessions = %q, want %q", got, want)
		}
		for _, s := range []string{"tspace@hs-a", "tspace@hs-b"} {
			if err := a.Stop(ctx, s); err != nil {
				t.Fatal(err)
			}
		}
		if got := herdrSessions(prefix); len(got) != 0 {
			t.Errorf("stopped tasks left herdr sessions %q", got)
		}
	})
	// A server that stopped without tspace (a reboot, a crash) restores its
	// workspaces when it starts again, with nothing running in them. The
	// session is missing until then, so start must replace that leftover,
	// not refuse it as existing.
	t.Run("start after the server stopped", func(t *testing.T) {
		ctx := context.Background()
		s := "tspace@hs-r"
		w := runtime.Window{Name: "root", Dir: t.TempDir(), Command: []string{"sleep", "600"}}
		if err := a.Start(ctx, s, []runtime.Window{w}); err != nil {
			t.Fatal(err)
		}
		// Until its command runs, a window counts as starting, so alive.
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			st, err := a.State(ctx, s)
			if err != nil {
				t.Fatal(err)
			}
			if p, _ := st.Pane("root"); p.Command != "" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("root never ran: %+v", st.Panes)
			}
		}
		for _, name := range herdrSessions(prefix) {
			if !strings.HasSuffix(name, "hs-r") {
				continue
			}
			if out, err := exec.Command("herdr", "session", "stop", name).CombinedOutput(); err != nil {
				t.Fatalf("herdr session stop: %v: %s", err, out)
			}
		}
		if ok, err := a.HasSession(ctx, s); err != nil || ok {
			t.Fatalf("with its server stopped, HasSession = %v, %v", ok, err)
		}
		if err := a.Start(ctx, s, []runtime.Window{w}); err != nil {
			t.Fatalf("start after the server stopped: %v", err)
		}
		st, err := a.State(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		if p, ok := st.Pane("root"); !ok || p.Dead || len(st.Panes) != 1 {
			t.Fatalf("after start, panes = %+v", st.Panes)
		}
		if err := a.Stop(ctx, s); err != nil {
			t.Fatal(err)
		}
	})
	var n atomic.Int32
	runtimetest.Conformance(t, func(*testing.T) runtimetest.Target {
		return runtimetest.Target{
			Runtime: a,
			Session: func(*testing.T) string { return fmt.Sprintf("tspace@hc-%d", n.Add(1)) },
		}
	})
}

// herdrSessions lists the herdr sessions whose names start with prefix.
func herdrSessions(prefix string) []string {
	out, _ := exec.Command("herdr", "session", "list").Output()
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		if name, _, _ := strings.Cut(line, " "); strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	return names
}
