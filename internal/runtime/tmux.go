package runtime

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tsexec "github.com/wuyuz99/taskspace/internal/exec"
)

// Tmux implements Runtime on top of tmux.
type Tmux struct {
	run tsexec.Runner
	// StopGrace is how long processes get after SIGINT before the session is
	// killed. A hard kill can land mid-edit, so it is worth waiting.
	StopGrace time.Duration
	// Shell overrides the interactive shell used for agent-less windows.
	Shell string
	// Socket is the tmux server's socket, as tmux -S; empty lets tmux choose.
	// NewTmux takes it from $TSPACE_TMUX_SOCKET outside tmux; inside, it stays
	// empty, so tmux uses the client's server and switch-client works.
	Socket string
}

// NewTmux returns a tmux runtime.
func NewTmux(r tsexec.Runner) *Tmux {
	if r == nil {
		r = tsexec.Real()
	}
	t := &Tmux{run: r, StopGrace: 2 * time.Second}
	// Inside tmux, the client's own server wins: a TSPACE_TMUX_SOCKET handed to
	// a tab can leak into a tmux started there, and would point elsewhere.
	if os.Getenv("TMUX") == "" {
		t.Socket = os.Getenv(EnvTmuxSocket)
	}
	return t
}

func (t *Tmux) tmux(ctx context.Context, args ...string) (tsexec.Result, error) {
	return t.run.Run(tsexec.WithoutRepositoryEnv(ctx), "", t.argv(args...)...)
}

// EnvTmuxSocket names the socket of the tmux server tspace uses, as tmux -S
// does. Without it tmux chooses: inside tmux, $TMUX's server, else the
// default one. A new tab runs outside tmux, so tspace sets it there from
// $TMUX (see TmuxSocket), for the tab to reach the same server.
const EnvTmuxSocket = "TSPACE_TMUX_SOCKET"

// argv is the tmux command line for args, on t.Socket's server when set.
func (t *Tmux) argv(args ...string) []string {
	argv := []string{"tmux"}
	if t.Socket != "" {
		argv = append(argv, "-S", t.Socket)
	}
	return append(argv, args...)
}

// TmuxSocket is the socket of the tmux server tspace uses with environ, for
// a process outside tmux to use the same one: the socket in $TMUX (the
// client's server wins, as in NewTmux), else $TSPACE_TMUX_SOCKET, else "" for
// tmux's default.
func TmuxSocket(environ []string) string {
	var named string
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, "TMUX="); ok && v != "" {
			// $TMUX is the socket's path, the server's pid and the session's
			// index, separated by commas.
			inside, _, _ := strings.Cut(v, ",")
			return inside
		}
		if v, ok := strings.CutPrefix(kv, EnvTmuxSocket+"="); ok {
			named = v
		}
	}
	return named
}

// Available implements Runtime.
func (t *Tmux) Available(ctx context.Context) error {
	if _, err := t.tmux(ctx, "-V"); err != nil {
		return fmt.Errorf("tmux is required but not usable (%w); install it, or choose another multiplexer, such as: tspace config multiplexer zellij", err)
	}
	return nil
}

// SessionName implements Runtime.
func (t *Tmux) SessionName(task string) string { return sessionName(task) }

// target builds an exact-match tmux target. The '=' prefix disables tmux's
// prefix matching, without which "tspace-pay" would match session "tspace-payments".
func target(session string) string { return "=" + session }

func windowTarget(session, window string) string { return "=" + session + ":=" + window }

// HasSession implements Runtime. tmux exits 1 for any failure, so only an
// answer that there is no such session, or no server to hold one, says it is
// missing; any other, such as a server tmux cannot talk to, is an error.
func (t *Tmux) HasSession(ctx context.Context, session string) (bool, error) {
	res, err := t.tmux(ctx, "has-session", "-t", target(session))
	if err == nil {
		return true, nil
	}
	if tsexec.IsExit(err) && noSession(res.Stderr) {
		return false, nil
	}
	return false, err
}

// noSession reports whether has-session's stderr says the session is not
// there: no such session, no server running, or no socket for one.
func noSession(stderr string) bool {
	for _, s := range []string{"can't find session", "session not found", "no server running", "No such file or directory"} {
		if strings.Contains(stderr, s) {
			return true
		}
	}
	return false
}

// Start implements Runtime.
//
// It is safe to call repeatedly: an existing session is kept, and only missing
// windows are added. Restarting must never discard a running agent.
func (t *Tmux) Start(ctx context.Context, session string, windows []Window) error {
	if len(windows) == 0 {
		return fmt.Errorf("no windows to start for session %s", session)
	}
	// One State call, not one per window: each hasWindow probe costs two tmux
	// invocations, and the answer for every window is in the same list-panes.
	st, err := t.State(ctx, session)
	if err != nil {
		return err
	}

	if !st.Exists {
		first := windows[0]
		args := []string{"new-session", "-d", "-s", session, "-n", WindowName(first.Name)}
		if first.Dir != "" {
			args = append(args, "-c", first.Dir)
		}
		// Create a shell first so even an immediately exiting agent gets
		// remain-on-exit before it runs. Only this fresh shell is replaced.
		args = append(args, "/bin/sh")
		if _, err := t.tmux(ctx, args...); err != nil {
			return fmt.Errorf("create tmux session %s: %w", session, err)
		}
		if err := t.setRemainOnExit(ctx, session, first.Name); err != nil {
			return err
		}
		if err := t.launchFresh(ctx, session, first); err != nil {
			return err
		}
		windows = windows[1:]
	}

	for _, w := range missingWindows(st, windows) {
		if err := t.openWindow(ctx, session, w); err != nil {
			return err
		}
	}
	t.ensurePicker(ctx)
	return nil
}

// OpenWindow implements Runtime.
//
// The existence check is not redundant with the caller's: tmux allows two
// windows to share a name, so creating a duplicate and then respawning the
// target would kill whatever the *first* window is running — an agent, most
// likely. Refuse instead, and let restart be the way to relaunch a window.
func (t *Tmux) OpenWindow(ctx context.Context, session string, w Window) error {
	st, err := t.State(ctx, session)
	if err != nil {
		return err
	}
	if err := checkOpen(st, session, w); err != nil {
		return err
	}
	return t.openWindow(ctx, session, w)
}

// openWindow creates the window unconditionally. Callers must already know the
// name is free.
func (t *Tmux) openWindow(ctx context.Context, session string, w Window) error {
	args := []string{"new-window", "-d", "-t", target(session), "-n", WindowName(w.Name)}
	if w.Dir != "" {
		args = append(args, "-c", w.Dir)
	}
	args = append(args, "/bin/sh")

	if _, err := t.tmux(ctx, args...); err != nil {
		return fmt.Errorf("create tmux window %s in %s: %w", w.Name, session, err)
	}
	if w.Transient {
		if err := t.fixName(ctx, session, w.Name); err != nil {
			return err
		}
	} else if err := t.setRemainOnExit(ctx, session, w.Name); err != nil {
		return err
	}
	return t.launchFresh(ctx, session, w)
}

// launchFresh runs w's command in its just-created, single-pane window. It is
// respawn-pane, not respawn-window, because respawn-window makes the window
// the session's active one, undoing new-window -d.
func (t *Tmux) launchFresh(ctx context.Context, session string, w Window) error {
	args := []string{"respawn-pane", "-k", "-t", windowTarget(session, WindowName(w.Name))}
	if w.Dir != "" {
		args = append(args, "-c", w.Dir)
	}
	args = append(args, t.launchArgv(w)...)
	_, err := t.tmux(ctx, args...)
	return err
}

// Restart never uses -k: tmux itself refuses to replace a live pane even if
// another process starts one after our observation. Old dead-pane output is
// replaced. It is respawn-pane for the same reason as in launchFresh: an
// attached client must not be switched to the restarted window.
func (t *Tmux) Restart(ctx context.Context, session string, w Window) error {
	st, err := t.State(ctx, session)
	if err != nil {
		return err
	}
	if err := checkRestart(st, w); err != nil {
		return err
	}
	if err := t.setRemainOnExit(ctx, session, w.Name); err != nil {
		return err
	}
	args := []string{"respawn-pane", "-t", windowTarget(session, WindowName(w.Name))}
	if w.Dir != "" {
		args = append(args, "-c", w.Dir)
	}
	args = append(args, t.launchArgv(w)...)
	_, err = t.tmux(ctx, args...)
	return err
}

// setRemainOnExit keeps a pane visible after its command exits.
//
// Without this the window closes the instant an agent crashes, taking the
// traceback with it — precisely when the user needs to read it. It is set per
// window rather than globally so tspace never changes the behaviour of the user's
// other tmux sessions.
func (t *Tmux) setRemainOnExit(ctx context.Context, session, window string) error {
	if err := t.fixName(ctx, session, window); err != nil {
		return err
	}
	_, err := t.tmux(ctx, "set-option", "-t", windowTarget(session, WindowName(window)), "-w", "remain-on-exit", "on")
	if err != nil {
		return fmt.Errorf("set remain-on-exit on %s:%s: %w", session, window, err)
	}
	return nil
}

// fixName stops tmux renaming the window after its running command: every
// later target addresses the window by the name tspace gave it.
func (t *Tmux) fixName(ctx context.Context, session, window string) error {
	_, err := t.tmux(ctx, "set-option", "-t", windowTarget(session, WindowName(window)), "-w", "automatic-rename", "off")
	return err
}

// Focus implements Runtime.
//
// Only a client inside tmux can be pointed at the window; from a plain
// terminal there is nothing to switch, and attaching would take the terminal
// over, which is not what asking for a window means.
func (t *Tmux) Focus(ctx context.Context, session, window string) (bool, error) {
	if os.Getenv("TMUX") == "" {
		return false, nil
	}
	if _, err := t.tmux(ctx, "switch-client", "-t", windowTarget(session, WindowName(window))); err != nil {
		return false, fmt.Errorf("switch to %s in %s: %w", window, session, err)
	}
	return true, nil
}

// Select implements Runtime.
func (t *Tmux) Select(ctx context.Context, session, window string) error {
	if _, err := t.tmux(ctx, "select-window", "-t", windowTarget(session, WindowName(window))); err != nil {
		return fmt.Errorf("select %s in %s: %w", window, session, err)
	}
	return nil
}

// RenameWindow implements Runtime.
func (t *Tmux) RenameWindow(ctx context.Context, session, from, to string) error {
	if _, err := t.tmux(ctx, "rename-window", "-t", windowTarget(session, WindowName(from)), WindowName(to)); err != nil {
		return fmt.Errorf("rename %s to %s in %s: %w", from, to, session, err)
	}
	return nil
}

// tmuxDefaultStatusLeft are tmux's own status-left: [#S] before 3.2, then
// spelled out. Only over one of these does SetLabel put the label in the
// status line; a status line of the user's own is theirs to arrange.
var tmuxDefaultStatusLeft = []string{"[#S] ", "[#{session_name}] "}

// labelOption holds a session's label, for the status line and the picker.
const labelOption = "@tspace_label"

// SetLabel implements Runtime. The label is kept in the session's
// @tspace_label option, with '#' doubled so the status line shows it as
// written: a title is text, never a style or a command. Where status-left is
// still tmux's default, the session's shows the label instead of the session
// name; anyone else can put #{@tspace_label} in theirs.
func (t *Tmux) SetLabel(ctx context.Context, session, label string) error {
	// set-option resolves "=NAME" as a pane and does not find it; "=NAME:"
	// is the session, matched exactly.
	at := target(session) + ":"
	if _, err := t.tmux(ctx, "set-option", "-t", at, labelOption, strings.ReplaceAll(label, "#", "##")); err != nil {
		return fmt.Errorf("label %s: %w", session, err)
	}
	res, err := t.tmux(ctx, "show-options", "-gv", "status-left")
	if err != nil {
		return fmt.Errorf("label %s: %w", session, err)
	}
	if !slices.Contains(tmuxDefaultStatusLeft, strings.TrimSuffix(res.Stdout, "\n")) {
		return nil
	}
	if _, err := t.tmux(ctx, "set-option", "-t", at, "status-left", "[#{"+labelOption+"}] "); err != nil {
		return fmt.Errorf("label %s: %w", session, err)
	}
	// tmux cuts status-left at 10 columns by default, less than most labels.
	width := strconv.Itoa(utf8.RuneCountInString(label) + 3)
	if _, err := t.tmux(ctx, "set-option", "-t", at, "status-left-length", width); err != nil {
		return fmt.Errorf("label %s: %w", session, err)
	}
	return nil
}

// launchArgv renders the command for a window. tmux takes the command as
// trailing arguments.
func (t *Tmux) launchArgv(w Window) []string { return launchArgv(w, t.Shell) }

func (t *Tmux) hasWindow(ctx context.Context, session, window string) (bool, error) {
	st, err := t.State(ctx, session)
	if err != nil {
		return false, err
	}
	_, ok := st.Pane(window)
	return ok, nil
}

// Stop implements Runtime.
//
// Processes get SIGINT and a grace period before the session is killed, because
// killing an agent outright can land in the middle of a file write.
func (t *Tmux) Stop(ctx context.Context, session string) error {
	exists, err := t.HasSession(ctx, session)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	// Pane ids, not window targets: tmux resolves a window target to its active
	// pane, so a split opened to probe something would never see the interrupt
	// and would be hard-killed below.
	panes, err := t.livePanes(ctx, session)
	if err != nil {
		return err
	}
	interrupted := false
	for _, pane := range panes {
		if _, err := t.tmux(ctx, "send-keys", "-t", pane, "C-c"); err == nil {
			interrupted = true
		}
	}

	if interrupted {
		if err := waitForExit(ctx, t.StopGrace); err != nil {
			return err
		}
	}

	if _, err := t.tmux(ctx, "kill-session", "-t", target(session)); err != nil {
		// A session that ended on its own during the grace period is a success,
		// not a failure.
		if ok, checkErr := t.HasSession(ctx, session); checkErr == nil && !ok {
			return nil
		}
		return fmt.Errorf("stop session %s: %w", session, err)
	}
	return nil
}

// Attach implements Runtime.
//
// Inside an existing tmux client, attaching would nest, so it switches instead.
func (t *Tmux) Attach(ctx context.Context, session string) error {
	exists, err := t.HasSession(ctx, session)
	if err != nil {
		return err
	}
	if !exists {
		return missingSession("tmux", session)
	}
	t.ensurePicker(ctx)
	verb := "attach-session"
	if os.Getenv("TMUX") != "" {
		verb = "switch-client"
	}
	if err := attachTerminal(ctx, t.argv(verb, "-t", target(session))); err != nil {
		return fmt.Errorf("attach to %s: %w", session, err)
	}
	return nil
}

// livePaneFormat lists individual panes rather than windows, for the one
// caller that must reach every process in a session.
const livePaneFormat = "#{pane_id}\t#{pane_dead}"

// livePanes returns the pane ids of every pane whose command is still running.
// Pane ids are unique across the tmux server, so they need no session prefix.
func (t *Tmux) livePanes(ctx context.Context, session string) ([]string, error) {
	res, err := t.tmux(ctx, "list-panes", "-s", "-t", target(session), "-F", livePaneFormat)
	if err != nil {
		if tsexec.IsExit(err) {
			// The session went away between the check and here.
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, raw := range strings.Split(res.Stdout, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		id, dead, ok := strings.Cut(line, "\t")
		if !ok || id == "" || dead == "1" {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// stateFormat is a tmux format string. Formats are a stable interface; the
// human-readable output of list-panes is not, and must never be parsed.
//
// window_bell_flag and window_activity are kept for every window whatever
// the user's monitor-* options. A tmux too old to know one prints nothing for
// it, which reads as no bell and no known output time.
const stateFormat = "#{window_name}\t#{pane_dead}\t#{pane_current_command}\t#{window_bell_flag}\t#{window_activity}"

// State implements Runtime.
func (t *Tmux) State(ctx context.Context, session string) (SessionState, error) {
	st := SessionState{Name: session, Panes: map[string]PaneState{}}

	exists, err := t.HasSession(ctx, session)
	if err != nil {
		return st, err
	}
	if !exists {
		return st, nil
	}
	st.Exists = true

	res, err := t.tmux(ctx, "list-panes", "-s", "-t", target(session), "-F", stateFormat)
	if err != nil {
		if tsexec.IsExit(err) {
			// The session went away between the two calls.
			st.Exists = false
			return st, nil
		}
		return st, err
	}
	for name, pane := range parsePanes(res.Stdout) {
		st.Panes[name] = pane
	}
	return st, nil
}

// parsePanes reads the tab-separated stateFormat output.
//
// A window with several panes collapses to one entry: the window is considered
// alive if any of its panes is alive, since a split opened for probing should
// not make the agent look dead.
func parsePanes(out string) map[string]PaneState {
	panes := map[string]PaneState{}
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		p := PaneState{Window: fields[0], Dead: fields[1] == "1"}
		if len(fields) > 2 {
			p.Command = fields[2]
		}
		if len(fields) > 3 {
			p.Bell = fields[3] == "1"
		}
		if len(fields) > 4 {
			p.Output = unixTime(fields[4])
		}
		panes[p.Window] = mergePane(panes, p)
	}
	return panes
}
