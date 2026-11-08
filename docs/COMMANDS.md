# Command reference

[Back to the README](../README.md)

Inside a task directory or worktree, `.` names that task for start/open,
restart, attach, shell, path, exec, window, editor, task show/update/brief/handoff,
repo add/update, status, and project save's `--from`. The directory, resolved
through symlinks, decides; inherited `TSPACE_TASK` does not. `editor`, `attach`,
`task show`, and `exec -- COMMAND` may omit TASK entirely. `status` with no task
still shows all tasks. `stop`, `clean`, `task rm`, `repo rm` and `repo move`
require explicit task names.

## Commands

| Command | What it does |
| --- | --- |
| `tspace init` | Create/report state directories (never required) |
| `tspace config` / `tspace config agent [CMD ARGS... / --unset]` | Show defaults; set the default task-root agent |
| `tspace config resume [CMD ARGS... / --unset]` | Set how the default agent resumes, for `restart --resume` |
| `tspace config repo [NAME [PATH / URL [--into DIR]] / NAME --unset]` | Register source repositories by name; a URL is cloned first |
| `tspace config branch-prefix [PREFIX / --unset]` | Set the prefix of new task branches (default `agent/`) |
| `tspace config ticket-pattern [REGEXP / --unset]` | Read new tasks' tickets from their names |
| `tspace config terminal [CMD ARGS... / --unset]` | How dash's `t` opens a task in a new terminal tab |
| `tspace config carry-conversations [AGENT... / --unset]` | Move an agent's conversation history along when task rename or repo move moves its directory |
| `tspace config editor [CMD ARGS... / --unset]` | The editor `tspace editor` opens a task's workspace with |
| `tspace config multiplexer [NAME [CMD ARGS...] / --unset]` | Choose tmux, zellij or an adapter; see [Multiplexers](MULTIPLEXERS.md) |
| `tspace project save NAME --from TASK [--replace]` | Save a reusable repository recipe |
| `tspace project list` / `tspace project show NAME` | Inspect saved recipes |
| `tspace task create NAME [REPO...] [--ref REPO[:BASE]...] [--agent CMD / --shell] [--project P] [--kind K] [--with-root] [--start]` | Create a task; each REPO is `REPO[@BRANCH][:BASE]`, and each `--ref` a reference; `--start` starts it too. Also `tspace new` and `task new` |
| `tspace task update NAME [--agent CMD / --shell] [--agent-at-root / --agent-in REPO] [--title ...] [--kind ...]` | Update a task's agent, where it runs, and details such as its kind |
| `tspace task list [--kind K] [--json]` | List tasks, or those of one kind |
| `tspace task show [NAME] [--json]` | Show a task's repos in detail |
| `tspace task brief NAME [TEXT / --file F / --edit / --clear]` | Show or replace the task's brief |
| `tspace task handoff NAME [TEXT / --file F / --edit / --clear]` | Show or replace the task's handoff |
| `tspace task rename OLD NEW [--branches]` | Rename a stopped task, moving worktrees and notes; optionally rename unpublished default branches. Directory-based agent conversations stay at the old paths unless carried (`config carry-conversations`). Dash: `N` |
| `tspace task rm NAME [--force]` | Delete the record; refuses while worktrees exist unless `--force` |
| `tspace repo add TASK REPO [--name --branch --base --agent --post-create]` | Attach a repository, by registered name or path; in a running task, also create its worktree and open its window |
| `tspace repo add TASK REPO[:BASE] --ref [--name]` | Attach a reference: a repository the task only reads, checked out at its base, detached and read-only, with no branch or window |
| `tspace repo rm TASK REPO [--force \| --keep-worktree]` | Clean the repository's worktree and windows safely, then detach it; `--force` discards work clean would refuse to lose; `--keep-worktree` only forgets it |
| `tspace repo update TASK REPO [--agent CMD / --shell] [--post-create SH] [--branch NAME] [--base REF [--rebase]]` | Update a repository's agent, setup, branch or base; `--branch` names the branch the worktree is on after a `git switch` to make it the task's. For a reference, `--base` fetches and moves it there, the same base bringing it up to date, and `--branch` makes it a working repository on a new branch |
| `tspace repo move OLD REPO --to NEW [--name NAME]` | Move a repository to another task with its worktree, uncommitted files, settings and saved windows; rolls back on failure. Refuses while its windows are open. Directory-based agent conversations stay at the old path unless carried (`config carry-conversations`). Dash: `m` |
| `tspace start TASK [REPO... / --root] [--no-runtime] [--fresh]` | Create worktrees, launch the session, resuming agents' conversations where they ran before; naming REPOs or `--root` starts only those windows; `--no-runtime` stops after the worktrees |
| `tspace start --interrupted [--fresh]` | Start every task a computer restart, or anything but stop and clean, interrupted |
| `tspace open TASK [--fresh] [--new-tab]` | Prepare worktrees, show brief/handoff, and attach; `--new-tab` attaches in a new terminal tab instead, as `attach --new-tab` does |
| `tspace restart TASK REPO` / `tspace restart TASK --root` [`--resume` / `--fresh`] | Relaunch a dead repository or root window (or saved `_WINDOW`), resuming its conversation when it has a resume command |
| `tspace stop TASK [REPO / _WINDOW / --root]` | Interrupt agents, end the session (or only that window), keep worktrees |
| `tspace attach [TASK] [--new-tab]` | Attach (or switch the client when already inside the multiplexer); `--new-tab` opens the running session in a new tab of the terminal set with `config terminal` and returns without waiting for it, so an agent can run it. Dash: `t` |
| `tspace window TASK [REPO / --root] [--agent / -- CMD] [--name N [--save]] [-d]` | Open another window in the running session, and with `--save` on every start |
| `tspace window TASK --save N` | Save an open extra window as it was opened. Dash: `W` |
| `tspace window TASK --forget N` / `tspace window TASK --rename OLD NEW` | Forget a saved window; rename an extra window |
| `tspace shell TASK [REPO / --root]` | Interactive shell in a worktree or the task root |
| `tspace path TASK [REPO / --root]` | Print a worktree or task-root path, for `cd "$(...)"` |
| `tspace exec [TASK] -- CMD` | Run a command in every worktree |
| `tspace status [TASK] [--json / --watch]` | Runtime, git and signal state |
| `tspace dash` | Live full-screen view of every task; create, attach, start, restart, stop, clean, delete, remove a repository, open a window, open in a new tab |
| `tspace signal STATE [MESSAGE] [--task --repo / --root] [--quiet] [--clear] [--hook] [--if-blocked / --unless-blocked] [--keep-reported]` | Report an agent as `working`, `blocked`, `done` or `failed` |
| `tspace config hooks claude [--remove]` | Install the Claude Code hooks that call `tspace signal` |
| `tspace config hooks gemini [--remove]` | Install the Gemini CLI hooks that call `tspace signal` |
| `tspace clean TASK [REPO...] [--delete-branch] [--force] [--rm [--all-worktrees]]` | Remove worktrees, safely, of every repository or only those named; `--rm` deletes the task record too, and `--all-worktrees` also removes worktrees in the task's directory that it does not record |
| `tspace import PATH... [--task NAME] [--name REPO] [--with-root]` | Move worktrees made with `git worktree add` into a task, with any uncommitted changes |
| `tspace editor [TASK] [--print]` | Write the task's `.code-workspace` and open it in your editor |
| `tspace completion SHELL` | Generate a shell completion script |

`--no-title` (or `TSPACE_NO_TITLE=1`) suppresses terminal tab titling.
