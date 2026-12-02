package runtime_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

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

// The herdr adapter in docs/, through tspace's adapter protocol, in a herdr
// session of its own so it can't touch anyone's workspaces.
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
	session := fmt.Sprintf("tspace-conf-%d", os.Getpid())
	t.Setenv("HERDR_SESSION", session)
	t.Setenv("HERDR_ENV", "")
	t.Setenv("TSPACE_HERDR_GRACE", "0")
	// Run from inside a herdr pane, this would point at that pane's server.
	if v, ok := os.LookupEnv("HERDR_SOCKET_PATH"); ok {
		os.Unsetenv("HERDR_SOCKET_PATH")
		t.Cleanup(func() { os.Setenv("HERDR_SOCKET_PATH", v) })
	}
	t.Cleanup(func() {
		exec.Command("herdr", "session", "stop", session).Run()
		exec.Command("herdr", "session", "delete", session).Run()
	})

	a := runtime.NewAdapter("herdr", []string{"sh", script}, tsexec.Real())
	if err := a.Available(context.Background()); err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	runtimetest.Conformance(t, func(*testing.T) runtimetest.Target {
		return runtimetest.Target{
			Runtime: a,
			Session: func(*testing.T) string { return fmt.Sprintf("tspace@hc-%d", n.Add(1)) },
		}
	})
}
