package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	tsexec "github.com/wuyuz99/taskspace/internal/exec"
	"github.com/wuyuz99/taskspace/internal/runtime"
	"github.com/wuyuz99/taskspace/internal/task"
)

// launchWait is how long openInNewTab waits for the terminal command, to
// report one that fails at once. Many return as soon as the tab is open; some
// run until their window closes, which is not a failure.
const launchWait = 2 * time.Second

// errNoTerminal is openInNewTab's error when `tspace config terminal` is not
// set. Its text is followed by setTerminalHint; dash puts its own choice,
// attaching in its terminal, before the hint.
var errNoTerminal = errors.New("no terminal is set for new tabs")

const setTerminalHint = "set yours with tspace config terminal, e.g.: tspace config terminal wezterm cli spawn --"

// newTabTerminal is the command set with `tspace config terminal`.
func (a *App) newTabTerminal() ([]string, error) {
	c, err := a.Store.LoadConfig()
	if err != nil {
		return nil, err
	}
	if len(c.Terminal) == 0 {
		return nil, fmt.Errorf("%w; %s", errNoTerminal, setTerminalHint)
	}
	// Checked here too, not only when launching, so that `open --new-tab`
	// fails before starting agents that nobody could then see.
	if _, err := osexec.LookPath(c.Terminal[0]); err != nil {
		return nil, fmt.Errorf("%s not found (%v); change it with tspace config terminal", c.Terminal[0], err)
	}
	return c.Terminal, nil
}

// multiplexerEnv is the environment that chooses which multiplexer, and
// which of its servers, tspace uses.
var multiplexerEnv = []string{"TSPACE_MULTIPLEXER", "TMUX_TMPDIR", runtime.EnvTmuxSocket, "ZELLIJ_SOCKET_DIR", "HERDR_SESSION"}

// multiplexerVars is environ's multiplexerEnv, as NAME=value, for a process
// outside this multiplexer client to use the same servers. Inside tmux, the
// server is $TMUX's, which such a process would not have, so it gets that
// server's socket as $TSPACE_TMUX_SOCKET.
func multiplexerVars(environ []string) []string {
	var vars []string
	for _, name := range multiplexerEnv {
		if name == runtime.EnvTmuxSocket {
			if socket := runtime.TmuxSocket(environ); socket != "" {
				vars = append(vars, name+"="+socket)
			}
			continue
		}
		for _, kv := range environ {
			if strings.HasPrefix(kv, name+"=") {
				vars = append(vars, kv)
				break
			}
		}
	}
	return vars
}

// openInNewTab attaches to the task's session in a new tab of the user's
// terminal, with the command from `tspace config terminal`.
func (a *App) openInNewTab(ctx context.Context, taskName string) error {
	terminal, err := a.newTabTerminal()
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// Carry the root, and what chooses the multiplexer, in the command too:
	// single-instance terminals launch tabs from their existing server, which
	// may have a different environment.
	command := []string{"env", task.EnvRoot + "=" + a.Store.Root()}
	command = append(command, multiplexerVars(os.Environ())...)
	command = append(command, self)
	if a.noTitle {
		command = append(command, "--no-title")
	}
	command = append(command, "attach", taskName)
	return a.launch(ctx, terminalArgv(terminal, command))
}

const newTabUsage = "attach in a new tab of the terminal set with tspace config terminal, not this one"

// attachInNewTab is `attach --new-tab`: it opens the task's session in a new
// tab, as long as the session is running for the tab to attach to.
func (a *App) attachInNewTab(ctx context.Context, taskName string) error {
	// Not SessionUp: it counts a multiplexer that is not installed as no
	// session, and here that would send the caller to a start that fails too.
	running, err := a.Runtime.HasSession(ctx, a.Runtime.SessionName(taskName))
	if err != nil {
		if unusable := a.Runtime.Available(ctx); unusable != nil {
			// The multiplexer can't be used at all, so attaching in a
			// terminal would fail the same way: no fallback line, and its
			// error, which says how to set it up.
			return unusable
		}
		return a.newTabFallback(err, taskName)
	}
	if !running {
		return fmt.Errorf("%s's session is not running; start it first with: tspace start %s, or start and open it with: tspace open %s --new-tab", taskName, taskName, taskName)
	}
	return a.openNewTab(ctx, taskName)
}

// openNewTab is the CLI's openInNewTab: it says so once the terminal command
// has started, and when it cannot, the error ends with the plain attach line,
// for a caller such as an agent to hand to the person.
func (a *App) openNewTab(ctx context.Context, taskName string) error {
	if err := a.openInNewTab(ctx, taskName); err != nil {
		return a.newTabFallback(err, taskName)
	}
	a.printf("opened %s in a new tab\n", taskName)
	return nil
}

func (a *App) newTabFallback(err error, taskName string) error {
	return fmt.Errorf("%w\nto attach in a terminal instead, run: tspace attach %s%s", err, taskName, a.rootNote())
}

// rootNote is what a command line given for a person to run needs added when
// tspace runs with a state root other than the default, which their own
// terminal would use.
func (a *App) rootNote() string {
	if home, err := os.UserHomeDir(); err == nil && a.Store.Root() == filepath.Join(home, ".tspace") {
		return ""
	}
	return " (with " + task.EnvRoot + "=" + a.Store.Root() + ")"
}

// launch starts a program the user configured to open something of theirs,
// a terminal tab or an editor, and lets it be: it is not waited for, beyond
// launchWait to report one that fails at once, and neither ctx nor tspace
// exiting ends it. It gets newTabEnv's environment.
//
// tspace may exit long before the program does, as `attach --new-tab` does,
// so the program writes to a file rather than a pipe tspace reads, which
// would break once tspace is gone. On Unix, unless tspace is in its
// terminal's foreground, the program runs in a session of its own, outside
// the process group that whoever ran tspace, such as an agent's shell, may end
// with it; in the foreground it stays, to reach the terminal (see detach).
func (a *App) launch(ctx context.Context, argv []string) error {
	cmd := osexec.Command(argv[0], argv[1:]...)
	if cmd.Err != nil {
		return fmt.Errorf("%s not found (%v); change it with tspace config", argv[0], cmd.Err)
	}
	cmd.Env = newTabEnv(os.Environ(), a.Store.Root())
	removeStaleLaunchLogs()
	// Without a temp directory to write to, the program still runs; only a
	// failure's message is lost.
	out, err := os.CreateTemp("", launchLogPrefix+"*.log")
	if err == nil {
		// Removing it fails on Windows while the program still holds it open;
		// a later launch removes it.
		defer func() { _ = out.Close(); _ = os.Remove(out.Name()) }()
		cmd.Stdout, cmd.Stderr = out, out
	}
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", argv[0], err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			var msg string
			if out != nil {
				b, _ := os.ReadFile(out.Name())
				msg = strings.TrimSpace(string(b))
			}
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf("%s: %s", argv[0], msg)
		}
	case <-time.After(launchWait):
	case <-ctx.Done():
	}
	return nil
}

const launchLogPrefix = "tspace-launch-"

// removeStaleLaunchLogs removes the output files of launches an hour old or
// more, which launch could not remove because the program still had them open.
func removeStaleLaunchLogs() {
	logs, _ := filepath.Glob(filepath.Join(os.TempDir(), launchLogPrefix+"*.log"))
	for _, p := range logs {
		if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > time.Hour {
			_ = os.Remove(p)
		}
	}
}

// newTabEnv is the environment a new tab or editor is opened with: tspace's,
// without what says where tspace itself runs, which would make a tspace run
// in it switch this multiplexer client, or report for this task window. The
// variables naming a multiplexer server are kept, as multiplexerVars has them:
// the tab's tspace must reach the same sessions. TSPACE_ROOT is the state dash
// shows, for terminals whose new tabs inherit the environment.
func newTabEnv(environ []string, root string) []string {
	drop := []string{"TMUX=", "TMUX_PANE=", "ZELLIJ=", "ZELLIJ_SESSION_NAME=", "ZELLIJ_PANE_ID=",
		"HERDR_ENV=", "HERDR_WORKSPACE_ID=", "HERDR_TAB_ID=", "HERDR_PANE_ID=",
		envTask + "=", envWindow + "=", task.EnvLocked + "=", task.EnvRoot + "="}
	for _, name := range multiplexerEnv {
		drop = append(drop, name+"=")
	}
	var env []string
	for _, kv := range tsexec.RepositoryEnv(environ) {
		keep := true
		for _, d := range drop {
			if strings.HasPrefix(kv, d) {
				keep = false
			}
		}
		if keep {
			env = append(env, kv)
		}
	}
	env = append(env, multiplexerVars(environ)...)
	return append(env, task.EnvRoot+"="+root)
}

// terminalArgv is the terminal command to run command with: command added at
// the end, or, where an argument holds {command}, put there as one command
// line, quoted for the platform's shell.
func terminalArgv(terminal, command []string) []string {
	return terminalArgvFor(goruntime.GOOS, terminal, command)
}

func terminalArgvFor(goos string, terminal, command []string) []string {
	line := shellJoin(command)
	if goos == "windows" {
		line = windowsJoin(command)
	}
	argv := append([]string(nil), terminal...)
	placed := false
	for i, arg := range argv {
		if strings.Contains(arg, "{command}") {
			argv[i] = strings.ReplaceAll(arg, "{command}", line)
			placed = true
		}
	}
	if !placed {
		argv = append(argv, command...)
	}
	return argv
}

// windowsJoin quotes argv as cmd.exe and CommandLineToArgvW read a command
// line: double quotes around an argument with spaces or quotes in it.
func windowsJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\"") {
			a = `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
		}
		parts[i] = a
	}
	return strings.Join(parts, " ")
}
