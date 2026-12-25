package runtime

import (
	"context"
	"strings"

	tsexec "github.com/wuyuz99/taskspace/internal/exec"
)

// pickerKeyOption is the tmux user option that picks the picker's key, or
// turns it off with "none". It lives in tmux.conf, beside other bindings.
const pickerKeyOption = "@tspace_picker_key"

// defaultPickerKey is unbound in tmux's defaults, next to w's picker of all
// sessions.
const defaultPickerKey = "W"

// pickerFilter keeps the sessions tspace made: every task shares the default
// server with the user's other sessions. It also marks a binding as ours.
const pickerFilter = "#{m:" + sessionPrefix + "*,#{session_name}}"

// pickerFormat shows each task's label beside its session, and windows and
// panes as tmux's default does, shortened.
const pickerFormat = "#{?pane_format,#{pane_current_command},#{?window_format,#{window_name}#{window_flags},#{@tspace_label}}}"

// pickerCommand is what the key runs: tree mode over every task's windows.
// The formats are evaluated by tree mode for each row, so they pass through
// bind-key unexpanded.
func pickerCommand() []string {
	return []string{"choose-tree", "-Zw", "-f", pickerFilter, "-F", pickerFormat}
}

// ensurePicker binds the cross-task window picker to prefix + KEY. Bindings
// belong to the server and end with it, so it is asserted again at each
// start and attach. A key the user bound to something else is left alone, and
// any failure is ignored: a missing shortcut must never stop a task.
func (t *Tmux) ensurePicker(ctx context.Context) {
	res, err := t.tmux(ctx, "show-options", "-gqv", pickerKeyOption)
	if err != nil {
		return
	}
	key := strings.TrimSpace(res.Stdout)
	switch key {
	case "":
		key = defaultPickerKey
	case "none", "off":
		return
	}
	res, err = t.tmux(ctx, "list-keys", "-T", "prefix", key)
	switch {
	case err == nil && !strings.Contains(res.Stdout, pickerFilter):
		return // the user's own binding
	case err != nil && !(tsexec.IsExit(err) && strings.Contains(res.Stderr, "unknown key")):
		return
	}
	_, _ = t.tmux(ctx, append([]string{"bind-key", "-T", "prefix", key}, pickerCommand()...)...)
}
