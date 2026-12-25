# Multiplexers

[Back to the README](../README.md)

tspace keeps each task's agents and shells in a session of a terminal
multiplexer: one session per task, one window per repository and, for multi-repository
tasks, a task-root window. Single-repository tasks normally run without a root
window; see [workspace layout](WORKSPACE.md#workspace-structure). Which multiplexer
is a user-wide choice:

```bash
tspace config multiplexer zellij                        # built in
tspace config multiplexer wezterm                       # runs tspace-mux-wezterm from PATH
tspace config multiplexer wezterm ~/bin/wez-adapter     # or a command of your choosing
TSPACE_MULTIPLEXER=tmux tspace status                   # override for one command
```

Run `tspace config multiplexer` to show the current choice, or
`tspace config multiplexer --unset` to return to tmux.

The choice applies to every task at once: tspace looks for each task's session
in the chosen multiplexer. Stop running sessions (`tspace stop TASK`) before
switching; `tspace config multiplexer` names any that are still up.

## Built in

| | tmux (default) | zellij (0.44 or later) |
| --- | --- | --- |
| window | window | tab |
| exited command stays readable | `remain-on-exit` | held command pane |
| `tspace restart` | respawns the pane | reruns the held pane in place |
| `tspace attach` from inside | switches the client | switches the session |
| detach | prefix, then `d` | `Ctrl-o`, then `d` |
| [any task's window](TMUX_NAVIGATION.md) | prefix, then `W` | `tspace dash` |
| task's name and title | status line, while `status-left` is tmux's own | terminal tab only |

A task's windows are named after its repositories, so every task has an `api`
window. tspace labels each session with its task's name and title, such as
`PAY-142 - Totals endpoint`, when it starts and when `tspace task update
--title` changes the title. On tmux the label is the session's `@tspace_label`
option, and the status line shows it while `status-left` is still tmux's
default. If you have a `status-left` of your own, tspace leaves it alone; put
`#{@tspace_label}` in it where you want the label. zellij has nowhere to show
it, so there the terminal tab's title carries it.

Inside tmux, tspace uses the server your client is on, so `tmux -L work` keeps
its tasks on the `work` server. Outside tmux it uses tmux's default server, or
the one whose socket `TSPACE_TMUX_SOCKET` names, as `tmux -S` does. A tab that
dash's `t` or `--new-tab` opens gets that variable set to the server you were
on.

zellij cannot add a tab to a session that no client is attached to. The tab
gets no size and is dropped when a client attaches, while its process keeps
running. So tspace creates a zellij session from a single layout holding every
window, and refuses to add tabs (`tspace window`, or `tspace start` for a
repository added later) until you are attached. The same applies to
`tspace restart` after a window's command has changed; an unchanged command is
rerun in place without a client.

## Any other multiplexer: adapters

A name that is not built in is driven through an **adapter**, a program that
translates tspace's operations into that multiplexer's commands. tspace runs
`tspace-mux-NAME` from `PATH`, or the command you give it:

```bash
tspace config multiplexer wezterm                         # runs tspace-mux-wezterm
tspace config multiplexer wezterm ~/bin/wez-adapter --x   # runs this instead
```

Giving a command for a built-in name (`tspace config multiplexer tmux ~/bin/my-tmux`)
replaces the built-in support. Choosing the name again without a command
(`tspace config multiplexer tmux`, or `--unset` for tmux) forgets the command,
going back to the built-in support, or to `tspace-mux-NAME` for other names.

The adapter only translates. tspace checks the adapter's own state report
before every change, so an adapter never has to decide whether a window may be
started or relaunched. Those rules are enforced in one place:

- `start` creates only windows that are missing, so it is safe to re-run;
- `window` refuses a name that already exists;
- `restart` refuses a window whose command is still running.

[`tspace-mux-tmux.sh`](tspace-mux-tmux.sh) is a complete adapter in about 100
lines of POSIX sh. Start from it, and see `internal/runtime/adapter_real_test.go`
for how it is tested.

### Protocol 1

Every operation is one invocation, `ADAPTER OPERATION ARGS...`. Exit 0 for
success. Any other status is a failure, and tspace shows the adapter's stderr.

| Operation | Does |
| --- | --- |
| `check PROTOCOL` | Exit 0 if the multiplexer is usable and you speak `PROTOCOL` (currently `1`); otherwise explain on stderr. |
| `state SESSION` | Print `exists` or `missing` on the first line, then one line per pane: `NAME<TAB>live\|dead<TAB>COMMAND`. Several lines for one window (split panes) are fine; the window is live if any pane is. COMMAND, the program currently running, is informational and may be empty. Two more fields may follow: `<TAB>BELL<TAB>OUTPUT`, where BELL is `bell` if the window rang the terminal bell since a person last looked at it, and OUTPUT is when it last printed, in seconds since the epoch. Leave either empty, or both out, if your multiplexer doesn't track them; they only feed the hints in [Agent status](STATUS.md). |
| `new-session SESSION WIN` | Create a detached session whose first window is WIN. |
| `new-window SESSION WIN` | Add WIN to an existing session. |
| `respawn SESSION WIN` | Relaunch WIN, whose command has exited, in its existing window. |
| `stop SESSION` | End the session. Interrupt its processes and give them a moment before killing anything: an agent killed mid-write can corrupt a file. |
| `attach SESSION` | Hand the terminal to the session. stdin, stdout and stderr are the user's terminal. Inside the same multiplexer, switch the current client instead of nesting. |
| `focus SESSION NAME` | If tspace is running inside a client of this multiplexer, show window NAME and print `yes`. Otherwise print nothing, and tspace will offer to attach. |
| `select SESSION NAME` | Make NAME the window the next `attach` lands on. |
| `rename SESSION OLD NEW` | Optional. Rename window OLD to NEW. Without it, `tspace window --rename` fails with your error and everything else works. |
| `close SESSION NAME` | Optional. Close window NAME, interrupting its processes first as `stop` does. Closing the last window may end the session. Without it, `tspace stop TASK REPO` and dash's `X` fail with your error and everything else works. |
| `label SESSION TEXT` | Optional. Show TEXT, the task's name and title such as `PAY-142 - Totals endpoint`, wherever your multiplexer can describe a session. Keep the session's name: it is how tspace finds it. TEXT is a title someone typed, so show it as text, never as markup or a command. Without it, tspace ignores the failure and the terminal tab still shows the label. |

`WIN` is four arguments and the command: `NAME DIR keep|close -- COMMAND...`.

- `COMMAND` is never empty; for a shell window tspace passes the user's shell.
- `DIR` may be empty, meaning any directory.
- `keep` means the window must stay open after `COMMAND` exits, so its output
  can be read and `state` reports it `dead`. `close` lets it close.
- Names (`SESSION`, `NAME`) contain only `A-Z a-z 0-9 @ _ ~ -`. tspace has
  already escaped everything else.

Future protocol versions will be announced through `check`. An adapter that
sees a version it does not know should exit non-zero.

### herdr

[`tspace-mux-herdr.sh`](tspace-mux-herdr.sh) drives [herdr](https://herdr.dev),
a multiplexer that tracks what coding agents in its panes are doing. It needs
herdr (checked with 0.9.5) and `jq`:

```bash
cp docs/tspace-mux-herdr.sh ~/.local/bin/tspace-mux-herdr
chmod +x ~/.local/bin/tspace-mux-herdr
tspace config multiplexer herdr
```

Each task is a herdr session of its own, such as `tspace_PAY-142` for
`tspace@PAY-142`, started with the task and deleted when it stops, and each
window a tab in it. herdr's focus belongs to its server, so a server per task
is what lets attaching one task leave other herdr windows where they are; its
sidebar shows that task's windows only.

- A herdr pane always runs your shell, so a window's command is typed into it.
  When the command exits, the shell's prompt comes back under its output and
  `tspace status` shows the window as exited.
- An agent herdr sees as blocked, or done and not yet looked at, shows as
  `bell` in `tspace status`.
- `tspace attach` from inside the task's own herdr session does nothing more;
  from inside another task's, it fails, since herdr refuses to nest a client:
  attach from a terminal outside herdr.
- The task's title is a workspace token named `title`, for a sidebar row that
  shows `$title`.
- `TSPACE_HERDR_GRACE` sets how many seconds `stop` and `close` wait after
  interrupting a window, 2 by default.
- `TSPACE_HERDR_PREFIX` starts every herdr session name tspace uses, empty by
  default.

## Adding a built-in multiplexer

Implement `runtime.Runtime` (`internal/runtime/runtime.go`) and add one line
to the `builtins` map in `internal/runtime/registry.go`. Nothing outside the
`runtime` package knows which multiplexer is in use. The tmux and zellij
implementations show how each rule above is kept when the multiplexer itself
does not help. Each has fake-runner tests for the commands it builds, and a
test against the real program that is skipped when the program is not
installed.

## Session names and upgrades

Session names now use the `tspace@` namespace; dots are encoded as `~2e`, with the
escape marker itself escaped. `a.b` and `a-b` have distinct sessions and windows.
Window targets are exact matches, and automatic renaming is disabled.

## Git hook environments and existing sessions

New tspace launches clear inherited Git repository and hook context, including
`GIT_DIR`, `GIT_INDEX_FILE`, `GIT_PREFIX`, `GIT_EDITOR`, `GIT_SEQUENCE_EDITOR`,
`GIT_AUTHOR_NAME`, `GIT_AUTHOR_EMAIL`, `GIT_AUTHOR_DATE`, and quarantine paths.
They also drop `GIT_CONFIG_COUNT` and `GIT_CONFIG_PARAMETERS`; tokens or other
settings injected through those variables are not retained (issue #132).
SSH/askpass settings and global/system config file locations remain available.
tspace can't tell who set these, so values you exported are cleared too. Set
`core.editor`, `VISUAL`, or `EDITOR` for the editor, and `user.name` and
`user.email` for identity.

Git also runs a hook with `GIT_EXEC_PATH` set and the same directory first in
`PATH`. Found together like that, both are dropped, so a server started from a
hook doesn't keep a git helper directory that an upgrade may remove.
`GIT_EXEC_PATH` set any other way is kept.

This does not repair already-running processes or an existing server's saved
environment. On a server started with an older tspace from a hook, panes you
create directly with tmux (splits or prefix-c) can still inherit that context.
New tspace-managed windows and tmux restarts clear it inside the pane. Finish
or stop the old sessions and start a clean server before using manual panes.
