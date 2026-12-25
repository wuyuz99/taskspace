# Moving between task windows

[Back to the README](../README.md)

One tspace task is a tmux **session**. Its repository terminals, `_root`, and
extra `_NAME` terminals are **windows**. If you split a window, those subdivisions
are panes. Every task shares your tmux server, so with ten tasks there are ten
`api` windows, and tmux's own Ctrl-b w picker mixes them with your other sessions.

## The window picker: Ctrl-b W

Press **Ctrl-b W** (uppercase) for a picker of every task's windows, grouped by
task, with each task's name and title beside it. Your other tmux sessions are
left out. The window you are in is selected. Move with the arrow keys and press Enter,
or press the key shown beside a row, to go there; this switches the client and
does not nest tmux. Right expands a window to its panes; q cancels. The picker works while an
agent occupies the pane: tmux handles the prefix, so nothing is typed into the agent.

tspace binds the key itself each time it starts or attaches a task. A tmux
binding belongs to the server, so after a server restart the key comes back
with your next `tspace start` or `tspace attach`. A key you have already bound
to something else is left alone. To choose another key, or none, set an option
in your tmux configuration:

```tmux
set -g @tspace_picker_key T      # Ctrl-b T instead
set -g @tspace_picker_key none   # no binding
```

If you added the per-task picker that earlier versions of this page suggested,
it keeps Ctrl-b W. Remove it from your configuration and unbind it
(`tmux unbind-key W`) to get the picker of all tasks, or set
`@tspace_picker_key` to another key to keep both.

The picker shows windows that are running. A stopped task has no windows; start
it from `tspace dash`, which also shows each task's status. Ctrl-b s, tmux's
session picker, still lists every session, tspace's and yours.

## How it works

The binding is tmux's tree mode, filtered to the sessions tspace names
`tspace@...`:

```tmux
bind-key -T prefix W choose-tree -Zw -f "#{m:tspace@*,#{session_name}}" \
  -F "#{?pane_format,#{pane_current_command},#{?window_format,#{window_name}#{window_flags},#{@tspace_label}}}"
```

Tree mode already includes extra windows and split panes, which `tspace dash`
does not list, so no new interface is needed. Tasks from another tspace state
root (`TSPACE_ROOT`) on the same tmux server are listed too: the filter knows
sessions only by name.

These bindings are tmux's. zellij and adapters such as herdr keep key bindings
in their own configuration, so tspace does not add one there.

## Verification

`TestRealTmuxPickerBinding` starts tasks on a private tmux server and checks
that the binding is installed, that its filter keeps every task's windows and
no others, and that a key you bound is kept. `scripts/check-tmux-navigation.py`
drives the binding from a terminal: ten tasks and one other session, Ctrl-b W,
q to cancel, and Enter on another task's window.

```sh
python3 scripts/check-tmux-navigation.py
```

Verified on tmux 3.4 under WSL. The options and tree-mode behaviour are described
in the [tmux manual](https://man.openbsd.org/tmux.1#choose-tree).
