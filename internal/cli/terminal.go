package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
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
var multiplexerEnv = []string{"TSPACE_MULTIPLEXER", "TMUX_TMPDIR", "ZELLIJ_SOCKET_DIR", "HERDR_SESSION"}

// multiplexerVars is environ's multiplexerEnv, as NAME=value, plus the tmux
// server's socket (see runtime.EnvTmuxSocket), for a process outside this
// multiplexer client to use the same servers.
func multiplexerVars(environ []string) []string {
	var vars []string
	if socket := runtime.TmuxSocket(environ); socket != "" {
		vars = append(vars, runtime.EnvTmuxSocket+"="+socket)
	}
	for _, name := range multiplexerEnv {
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
// The program writes to a pipe that launch reads for launchWait, for a
// failure's message. Some programs run until their window closes, such as
// `wezterm start`, and tspace may exit long before, as `attach --new-tab`
// does. So when the pipe is still open after that, a drain process takes it
// over and discards what comes: the program never loses its output, nor
// fills a file with it for as long as its window stays open (#217). On Unix,
// unless tspace is in its terminal's foreground, both run in a session of
// their own, outside the process group that whoever ran tspace, such as an
// agent's shell, may end with it; in the foreground they stay, to reach the
// terminal (see detach).
func (a *App) launch(ctx context.Context, argv []string) error {
	cmd := osexec.Command(argv[0], argv[1:]...)
	if cmd.Err != nil {
		return fmt.Errorf("%s not found (%v); change it with tspace config", argv[0], cmd.Err)
	}
	cmd.Env = newTabEnv(os.Environ(), a.Store.Root())
	removeStaleLaunchLogs()
	// A pipe needs a drain once tspace exits, or a long-running program's next
	// write kills it (SIGPIPE). Without tspace's own path to start one, the
	// program writes to the null device instead, and only its exit status is
	// reported.
	self, err := os.Executable()
	if err != nil {
		cmd.Stdout, cmd.Stderr = nil, nil
		detach(cmd)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("%s: %w", argv[0], err)
		}
		_ = cmd.Process.Release()
		return nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = w, w
	detach(cmd)
	err = cmd.Start()
	_ = w.Close()
	if err != nil {
		_ = r.Close()
		return fmt.Errorf("%s: %w", argv[0], err)
	}
	out := &launchOutput{}
	eof := make(chan struct{})
	// The reader leaves closing r to launch: a drain may still be handed r,
	// and closing it then would race the drain's start.
	go func() {
		_, _ = io.Copy(out, io.LimitReader(r, launchOutputMax))
		_, _ = io.Copy(io.Discard, r)
		close(eof)
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timeout := time.NewTimer(launchWait)
	defer timeout.Stop()
	var failed error
	select {
	case failed = <-done:
		// A failure's message may still be in the pipe; a process it started
		// may hold the pipe open, so this waits only as long as launchWait.
		// A success needs no output, so it returns at once.
		if failed != nil {
			select {
			case <-eof:
			case <-timeout.C:
			}
		}
	case <-timeout.C:
	case <-ctx.Done():
	}
	select {
	case <-eof:
		_ = r.Close()
	default:
		// The pipe is still open, so something still writes to it, after
		// tspace may be gone. r stays open for launch's reader, as long as
		// tspace runs.
		drainLaunchOutput(self, r)
	}
	if failed != nil {
		msg := strings.TrimSpace(out.String())
		if msg == "" {
			msg = failed.Error()
		}
		return fmt.Errorf("%s: %s", argv[0], msg)
	}
	return nil
}

// launchLogPrefix names the output files launch wrote before #217.
const launchLogPrefix = "tspace-launch-"

// removeStaleLaunchLogs removes output files earlier versions left, an hour
// old or more, which they could not remove because the program still had them
// open. Nothing writes them now; this goes once they have had time to go.
func removeStaleLaunchLogs() {
	logs, _ := filepath.Glob(filepath.Join(os.TempDir(), launchLogPrefix+"*.log"))
	for _, p := range logs {
		if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > time.Hour {
			_ = os.Remove(p)
		}
	}
}

// launchOutputMax is how much of a launched program's output launch keeps
// for a failure's message.
const launchOutputMax = 64 << 10

// launchOutput is the start of a launched program's output; launch's reader
// may still write it while a failure's message reads it.
type launchOutput struct {
	mu  sync.Mutex
	buf []byte
}

func (o *launchOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf = append(o.buf, p...)
	return len(p), nil
}

func (o *launchOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return string(o.buf)
}

// drainArg runs tspace as a drain: it reads its standard input to the end
// and discards it. Execute handles it before any command.
const drainArg = "__launch-drain"

// isDrain reports whether this process was started as a drain.
func isDrain() bool { return len(os.Args) == 2 && os.Args[1] == drainArg }

// drainLaunchOutput hands the read end of a launched program's output pipe to
// a drain process, which keeps reading it once tspace has exited. launch's own
// reader stays until then; whichever reads, it is discarded. launch has found
// tspace's path first, so a drain that still fails to start is rare; it is not
// an error, though the program's writes then fail once tspace exits.
func drainLaunchOutput(self string, r *os.File) {
	drain := osexec.Command(self, drainArg)
	drain.Stdin = r
	// Out of tspace's directory, often a task's worktree, which an open
	// directory would keep from being removed on Windows.
	drain.Dir = os.TempDir()
	detach(drain)
	if drain.Start() == nil {
		_ = drain.Process.Release()
	}
}

// runDrain is the drain process drainLaunchOutput starts.
func runDrain() int {
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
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
		envTask + "=", envWindow + "=", task.EnvLocked + "=", task.EnvRoot + "=", runtime.EnvTmuxSocket + "="}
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
