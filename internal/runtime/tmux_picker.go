package runtime

import (
	"context"
	"strings"
)

// pickerKeyOption is the tmux user option that picks the picker's key, or
// turns it off with "none". It lives in tmux.conf, beside other bindings.
const pickerKeyOption = "@tspace_picker_key"

// pickerBoundOption records the key tspace bound the picker to. It marks the
// binding as tspace's, so a changed key or "none" removes it, and it lives and
// ends with the server, as the binding does.
const pickerBoundOption = "@tspace_picker_bound"

// defaultPickerKey is unbound in tmux's defaults, next to w's picker of all
// sessions.
const defaultPickerKey = "W"

// pickerFilter keeps the sessions tspace made: every task shares the default
// server with the user's other sessions.
const pickerFilter = "#{m:" + sessionPrefix + "*,#{session_name}}"

// pickerFormat shows each task's label beside its session, and windows and
// panes as tmux's default does, shortened.
const pickerFormat = "#{?pane_format,#{pane_current_command},#{?window_format,#{window_name}#{window_flags},#{" + labelOption + "}}}"

// ensurePicker binds the cross-task window picker to prefix + KEY: tree mode
// over every task's windows. Its formats are evaluated by tree mode for each
// row, so they pass through bind-key unexpanded. Bindings belong to the server
// and end with it, so this runs at each start and attach; once bound, it costs
// two tmux reads. A key the user bound is left alone, and any failure is
// ignored: a missing shortcut must never stop a task.
func (t *Tmux) ensurePicker(ctx context.Context) {
	res, err := t.tmux(ctx, "show-options", "-gq", pickerKeyOption, ";", "show-options", "-gq", pickerBoundOption)
	if err != nil {
		return
	}
	opts := map[string]string{}
	for _, l := range strings.Split(res.Stdout, "\n") {
		if name, value, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			opts[name] = strings.Trim(value, `"'`)
		}
	}
	want, bound := opts[pickerKeyOption], opts[pickerBoundOption]
	switch want {
	case "":
		want = defaultPickerKey
	case "none":
		want = ""
	}
	if bound != "" {
		// The marker only says what tspace bound: the user may have rebound
		// or unbound that key since, and then it is theirs.
		res, err := t.tmux(ctx, "list-keys", "-T", "prefix", bound)
		switch ours := err == nil && strings.Contains(res.Stdout, pickerFilter); {
		case ours && bound == want:
			return
		case ours:
			if _, err := t.tmux(ctx, "unbind-key", "-T", "prefix", bound); err != nil {
				return
			}
		}
		_, _ = t.tmux(ctx, "set-option", "-gu", pickerBoundOption)
	}
	if want == "" {
		return
	}
	// A binding with no marker is the user's, unless an earlier tspace made it
	// before the marker existed.
	res, err = t.tmux(ctx, "list-keys", "-T", "prefix", want)
	if err == nil && strings.TrimSpace(res.Stdout) != "" && !strings.Contains(res.Stdout, pickerFilter) {
		return
	}
	if _, err := t.tmux(ctx, "bind-key", "-T", "prefix", want, "choose-tree", "-Zw", "-f", pickerFilter, "-F", pickerFormat); err != nil {
		return
	}
	_, _ = t.tmux(ctx, "set-option", "-g", pickerBoundOption, want)
}
