package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wuyuz99/taskspace/internal/fspath"
	"github.com/wuyuz99/taskspace/internal/runtime"
	"github.com/wuyuz99/taskspace/internal/runtime/runtimetest"
)

// runningTask is a task whose session is up in the fake runtime.
func (h *harness) runningTask(t *testing.T, name string) {
	t.Helper()
	if _, err := h.app.Store.Create(name); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newRepoCmd(), "add", name, h.repo); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newStartCmd(), name); err != nil {
		t.Fatal(err)
	}
}

// setTerminal makes the test binary the terminal: it records what it was run
// with in the returned file.
func (h *harness) setTerminal(t *testing.T) string {
	t.Helper()
	out := fakeShell(t)
	self, _ := os.Executable()
	if err := h.exec(t, h.app.newConfigCmd(), "terminal", self); err != nil {
		t.Fatal(err)
	}
	return out
}

// attach --new-tab hands the session to a new tab, and returns without
// attaching here, from inside a task's session as well.
func TestAttachNewTab(t *testing.T) {
	h := newHarness(t)
	h.runningTask(t, "PAY-1")
	out := h.setTerminal(t)
	t.Setenv(envTask, "OTHER")
	t.Setenv(envWindow, "_root")
	h.out.Reset()
	if err := h.exec(t, h.app.newAttachCmd(), "PAY-1", "--new-tab"); err != nil {
		t.Fatal(err)
	}
	env := readShellEnv(t, out)
	if !strings.HasSuffix(env["ARGS"], " attach PAY-1") {
		t.Errorf("the terminal ran %q", env["ARGS"])
	}
	if env[envTask] != "" || env[envWindow] != "" {
		t.Errorf("the tab inherited the caller's window: %q", env)
	}
	if !strings.Contains(h.out.String(), "opened PAY-1 in a new tab") {
		t.Errorf("output: %q", h.out.String())
	}
	rt := h.fake()
	if got := append(rt.Calls(runtimetest.OpAttach), rt.Calls(runtimetest.OpSelect)...); len(got) != 0 {
		t.Errorf("the current client was moved: %v", got)
	}
}

// Every way --new-tab can fail says how to attach by hand instead, except a
// stopped session, which no tab could attach to.
func TestAttachNewTabFailures(t *testing.T) {
	h := newHarness(t)
	h.runningTask(t, "PAY-1")
	fallback := "tspace attach PAY-1"

	err := h.exec(t, h.app.newAttachCmd(), "PAY-1", "--new-tab")
	if !errors.Is(err, errNoTerminal) || !strings.Contains(err.Error(), fallback) || strings.Contains(err.Error(), "press enter") {
		t.Errorf("without a terminal: %v", err)
	}

	h.setTerminal(t)
	t.Setenv("TSPACE_TEST_SHELL_FAIL", "1")
	// What the terminal said is the error.
	if err := h.exec(t, h.app.newAttachCmd(), "PAY-1", "--new-tab"); err == nil || !strings.Contains(err.Error(), fallback) || !strings.Contains(err.Error(), "failed on purpose") {
		t.Errorf("failing terminal: %v", err)
	}
	t.Setenv("TSPACE_TEST_SHELL_FAIL", "")

	busy := errors.New("server busy")
	h.fake().Fail(runtimetest.OpHasSession, busy)
	if err := h.exec(t, h.app.newAttachCmd(), "PAY-1", "--new-tab"); !errors.Is(err, busy) || !strings.Contains(err.Error(), fallback) {
		t.Errorf("unreadable session: %v", err)
	}
	// A multiplexer that is not installed is not a stopped session, and
	// neither starting nor attaching by hand would get further. The error is
	// the availability check's, which says how to set the multiplexer up.
	missing := fmt.Errorf("exec tmux: %w", osexec.ErrNotFound)
	h.fake().Fail(runtimetest.OpHasSession, missing)
	h.fake().Fail(runtimetest.OpAvailable, fmt.Errorf("install tmux: %w", missing))
	if err := h.exec(t, h.app.newAttachCmd(), "PAY-1", "--new-tab"); !errors.Is(err, missing) || !strings.Contains(err.Error(), "install tmux") || strings.Contains(err.Error(), fallback) || strings.Contains(err.Error(), "tspace start") {
		t.Errorf("no multiplexer: %v", err)
	}
	h.fake().Fail(runtimetest.OpHasSession, nil)
	h.fake().Fail(runtimetest.OpAvailable, nil)

	if _, err := h.app.Store.Create("STOPPED"); err != nil {
		t.Fatal(err)
	}
	if err := h.exec(t, h.app.newAttachCmd(), "STOPPED", "--new-tab"); err == nil || !strings.Contains(err.Error(), "tspace start STOPPED") {
		t.Errorf("stopped session: %v", err)
	}
	if got := h.fake().Calls(runtimetest.OpAttach); len(got) != 0 {
		t.Errorf("attached here: %v", got)
	}
}

// open --new-tab starts the task, then opens it in a new tab, not here.
func TestOpenNewTab(t *testing.T) {
	h := newHarness(t)
	h.startedTask(t, "PAY-1")
	// Without a terminal, nothing is started for a tab that can't open.
	if err := h.exec(t, h.app.newOpenCmd(), "PAY-1", "--new-tab"); !errors.Is(err, errNoTerminal) || !strings.Contains(err.Error(), "tspace open PAY-1") {
		t.Fatalf("without a terminal: %v", err)
	}
	if got := started(h.fake()); len(got) != 0 {
		t.Fatalf("started without a terminal: %v", got)
	}
	out := h.setTerminal(t)
	if err := h.exec(t, h.app.newOpenCmd(), "PAY-1", "--new-tab"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(readShellEnv(t, out)["ARGS"], " attach PAY-1") {
		t.Error("no tab opened")
	}
	rt := h.fake()
	if len(started(rt)) == 0 || len(rt.Calls(runtimetest.OpAttach)) != 0 {
		t.Fatalf("calls: %v", rt.Calls())
	}
}

func TestTerminalArgv(t *testing.T) {
	cmd := []string{"/bin/tspace", "attach", "PAY-1"}
	if got := terminalArgvFor("linux", []string{"wezterm", "cli", "spawn", "--"}, cmd); !slices.Equal(got, []string{"wezterm", "cli", "spawn", "--", "/bin/tspace", "attach", "PAY-1"}) {
		t.Errorf("appended: %q", got)
	}
	got := terminalArgvFor("darwin", []string{"osascript", "-e", `do script "{command}"`}, cmd)
	if len(got) != 3 || got[2] != `do script "/bin/tspace attach PAY-1"` {
		t.Errorf("placed: %q", got)
	}
	// Quoted for cmd.exe on Windows, not POSIX-style.
	win := terminalArgvFor("windows", []string{"wt.exe", "new-tab", "cmd", "/c", "{command}"}, []string{`C:\Program Files\tspace.exe`, "attach", "PAY-1"})
	if got := win[4]; got != `"C:\Program Files\tspace.exe" attach PAY-1` {
		t.Errorf("windows: %q", got)
	}
}

func TestTerminalRootInBothCommandForms(t *testing.T) {
	command := []string{"env", "TSPACE_ROOT=/tmp/state with spaces", "/bin/tspace", "attach", "PAY-1"}
	got := terminalArgvFor("linux", []string{"terminal", "--"}, command)
	if !slices.Equal(got[2:], command) {
		t.Fatalf("appended root lost: %q", got)
	}
	got = terminalArgvFor("linux", []string{"terminal", "{command}"}, command)
	if got[1] != "env 'TSPACE_ROOT=/tmp/state with spaces' /bin/tspace attach PAY-1" {
		t.Fatalf("placed root lost: %q", got)
	}
}

// The configured terminal is run with tspace open TASK; without one, the
// error says how to set it.
func TestOpenInNewTab(t *testing.T) {
	h := newHarness(t)
	if err := h.app.openInNewTab(t.Context(), "PAY-1"); !errors.Is(err, errNoTerminal) || !strings.Contains(err.Error(), "tspace config terminal") {
		t.Fatalf("without a terminal = %v", err)
	}
	out := h.setTerminal(t)
	// What chooses the multiplexer's server goes with the command, for
	// terminals that open tabs from a server with its own environment.
	t.Setenv("HERDR_SESSION", "work")
	// Inside tmux -L work, the tab, outside tmux, must reach that server.
	t.Setenv("TMUX", "/tmp/tmux-1/work,42,0")
	t.Setenv("TSPACE_TMUX_SOCKET", "")
	if err := h.app.openInNewTab(t.Context(), "PAY-1"); err != nil {
		t.Fatal(err)
	}
	env := readShellEnv(t, out)
	if !strings.Contains(env["ARGS"], "HERDR_SESSION=work") {
		t.Errorf("the command lost HERDR_SESSION: %q", env["ARGS"])
	}
	if !strings.Contains(env["ARGS"], "TSPACE_TMUX_SOCKET=/tmp/tmux-1/work ") || env["TSPACE_TMUX_SOCKET"] != "/tmp/tmux-1/work" {
		t.Errorf("the tab lost the tmux server: %q, %q", env["ARGS"], env["TSPACE_TMUX_SOCKET"])
	}
	if !fspath.Same(env["TSPACE_ROOT"], h.app.Store.Root()) {
		t.Errorf("the tab's TSPACE_ROOT = %q", env["TSPACE_ROOT"])
	}
	if !strings.HasSuffix(env["ARGS"], " attach PAY-1") {
		t.Errorf("the terminal ran %q", env["ARGS"])
	}
	if !strings.Contains(env["ARGS"], "env TSPACE_ROOT="+h.app.Store.Root()) {
		t.Errorf("the command lost its root: %q", env["ARGS"])
	}
	// A --unset after the command would be saved as part of it.
	if err := h.exec(t, h.app.newConfigCmd(), "terminal", "kitty", "--unset"); err == nil {
		t.Error("--unset after the command accepted")
	}
}

// The tab does not inherit what says where dash runs.
func TestNewTabEnv(t *testing.T) {
	env := newTabEnv([]string{"TMUX=/tmp/x,1,0", "ZELLIJ=0", "TSPACE_TASK=PAY-1", "TSPACE_WINDOW=_root", "TSPACE_ROOT=/old", "GIT_DIR=/wrong", "GIT_WORK_TREE=/wrong", "GIT_CONFIG_COUNT=1", "HOME=/h",
		"HERDR_ENV=1", "HERDR_WORKSPACE_ID=w1", "HERDR_TAB_ID=t1", "HERDR_PANE_ID=p1", "HERDR_SESSION=work"}, "/state")
	// HERDR_SESSION names the server, which the tab must reach too, and so
	// does $TMUX's socket, which goes as TSPACE_TMUX_SOCKET (#218).
	if !slices.Equal(env, []string{"HOME=/h", "TSPACE_TMUX_SOCKET=/tmp/x", "HERDR_SESSION=work", "TSPACE_ROOT=/state"}) {
		t.Fatalf("env %q", env)
	}
}

// dash's t without a terminal offers enter, its own way to attach.
func TestDashNewTabWithoutTerminal(t *testing.T) {
	h, _ := loadedDash(t)
	if err := h.exec(t, h.app.newStartCmd(), "A-1"); err != nil {
		t.Fatal(err)
	}
	m := newDashModel(context.Background(), h.app, time.Second)
	m = drive(t, m, dashDataMsg(h.app.dashLoad(context.Background())))
	for i, row := range m.data.Rows {
		if row.Task == "A-1" {
			m.cursor = i
			break
		}
	}
	m = drive(t, m, key("t"))
	if !m.noteErr || !strings.Contains(m.note, "press enter") || !strings.Contains(m.note, "tspace config terminal") {
		t.Fatalf("note: %q", m.note)
	}
}

// attach without a terminal adds a script line saying the session is up;
// a session that is not there must not get it.
func TestAttachToAStoppedSessionDoesNotSayItIsUp(t *testing.T) {
	h := newHarness(t)
	tk := h.startedTask(t, "PAY-1")
	err := h.exec(t, h.app.newAttachCmd(), tk.Name)
	if !errors.Is(err, runtime.ErrNoSession) {
		t.Fatalf("attach = %v, want the session reported missing", err)
	}
	if strings.Contains(err.Error(), "is up") {
		t.Fatalf("attach said a stopped session is up: %v", err)
	}
}

// A program that writes for longer than launchWait is not waited for, and its
// writes keep working (#217).
func TestLaunchLeavesALongRunningProgramWriting(t *testing.T) {
	h := newHarness(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	done := filepath.Join(t.TempDir(), "done")
	t.Setenv("TSPACE_TEST_LAUNCH_WRITER", done)
	start := time.Now()
	if err := h.app.launch(t.Context(), []string{self}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > launchWait+time.Second {
		t.Errorf("launch waited %v", took)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		b, err := os.ReadFile(done)
		if err == nil && len(b) > 0 {
			if string(b) != "ok" {
				t.Fatalf("the program's writes failed: %s", b)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the program never finished")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Once launch hands its pipe to a drain, the drain alone keeps it read: more
// than a pipe holds can be written with nobody else reading.
func TestDrainReadsWhatLaunchLeft(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	drainLaunchOutput(self, r)
	_ = r.Close()
	wrote := make(chan error, 1)
	go func() {
		_, err := w.Write(make([]byte, 4<<20))
		_ = w.Close()
		wrote <- err
	}()
	select {
	case err := <-wrote:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nothing read the pipe")
	}
}
