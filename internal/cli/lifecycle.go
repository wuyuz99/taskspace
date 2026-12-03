package cli

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/wuyuz99/taskspace/internal/task"
	"github.com/wuyuz99/taskspace/internal/workspace"
)

func (a *App) newStartCmd() *cobra.Command {
	return a.newLaunchCmd(false)
}

func (a *App) newOpenCmd() *cobra.Command {
	return a.newLaunchCmd(true)
}

// Start and open share preparation so worktree and hook behavior stay identical.
func (a *App) newLaunchCmd(open bool) *cobra.Command {
	var noRuntime, root, fresh, interrupted, newTab bool

	cmd := &cobra.Command{
		Use:   "start TASK [REPO...] | --interrupted",
		Short: "Create the task's worktrees and launch its agents",
		Long: "start creates any missing worktrees and brings up the task's session.\n" +
			"It is safe to re-run: existing worktrees are reused and running agents\n" +
			"are left alone.\n\n" +
			"The session is a detached session in the configured multiplexer (tmux\n" +
			"unless `tspace config multiplexer` says otherwise), with the task-root\n" +
			"window first, then one window per repository, each running its agent or a\n" +
			"shell. start checks a second later that the session and its windows are\n" +
			"still there, reporting any that exited on launch; it does not wait for the\n" +
			"agents beyond that and needs no terminal. Naming REPOs starts only those, without the\n" +
			"root window.\n\n" +
			"A window brought back whose agent has a resume command (see restart\n" +
			"--help) is resumed with its conversation, if its worktree, or for the root\n" +
			"window the task directory, was there before: one just created holds no\n" +
			"conversation. A resume command that exits at once is followed by the\n" +
			"window's own command. --fresh always runs the own command.\n\n" +
			"Without the multiplexer, start still creates the worktrees and then fails;\n" +
			"--no-runtime creates them and stops there, successfully.\n\n" +
			"--interrupted starts every task whose session ended without `tspace\n" +
			"stop` or clean ending it, as after a computer restart; status shows them\n" +
			"as interrupted. Each starts what it was running, and one that fails\n" +
			"does not stop the rest.",
		Args: func(cmd *cobra.Command, args []string) error {
			if interrupted {
				if len(args) > 0 || root || noRuntime {
					return fmt.Errorf("--interrupted takes no TASK, --root or --no-runtime")
				}
				return nil
			}
			return cobra.MinimumNArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if interrupted {
				return a.startInterrupted(cmd, fresh)
			}
			name, err := a.resolveTask(args[0])
			if err != nil {
				return err
			}
			if open && newTab {
				// Before starting agents that nobody could then see.
				if _, err := a.newTabTerminal(); err != nil {
					return fmt.Errorf("%w\nto open it in a terminal instead, run: tspace open %s%s", err, name, a.rootNote())
				}
			}
			res, err := a.workspaceFor(cmd).Start(ctx, name, workspace.StartOptions{Root: root, Repos: args[1:], NoRuntime: noRuntime, Fresh: fresh})
			if err != nil || noRuntime {
				return err
			}
			if res.NoWindows {
				a.printf("\n%s: references have no window; the task's root window sees them\n", joinNames(args[1:]))
				return nil
			}
			if open {
				if newTab {
					// Start has just brought the session up: no need to check it again.
					a.printf("\n")
					return a.openNewTab(ctx, res.Task.Name)
				}
				// Start has let go of the task: nobody holds one while attached.
				a.printf("\nworkspace: %s\n", res.Task.Name)
				a.printTaskContext(res.Task)
				setTitle(a.Out, "tspace: "+res.Task.Label(), a.noTitle)
				return attachFailed(a.Runtime.Attach(ctx, res.Session), res.Task.Name)
			}
			a.printf("\n%s\n", startedText(res))
			return nil
		},
	}
	cmd.Flags().BoolVar(&fresh, "fresh", false, "start every agent with a new conversation, never resuming one")
	if open {
		cmd.Use = "open TASK"
		cmd.Short = "Prepare a workspace, show its context and enter its session"
		cmd.Long = "open creates missing worktrees and session windows, shows the task brief\n" +
			"and handoff, then attaches: `tspace start` and `tspace attach` in one step.\n" +
			"Existing windows are preserved, including dead agents; use restart\n" +
			"explicitly to relaunch them. Windows it brings back resume their agents'\n" +
			"conversations as start's do, unless --fresh.\n\n" +
			"open takes over the terminal until you detach, so it needs a TTY. From a\n" +
			"script, use `tspace start TASK` and read `tspace status TASK` instead.\n\n" +
			"--new-tab needs no TTY, so a script or an agent can run it: open starts\n" +
			"the task, then attaches in a new tab as `tspace attach TASK --new-tab`\n" +
			"does. With no terminal set, it starts nothing, and the error ends with\n" +
			"the `tspace open TASK` line to run in a terminal. If the tab cannot be\n" +
			"opened, the session is still up, and the error ends with the\n" +
			"`tspace attach TASK` line instead."
		cmd.Args = cobra.ExactArgs(1)
		cmd.Flags().BoolVar(&newTab, "new-tab", false, newTabUsage)
	} else {
		cmd.Flags().BoolVar(&root, "root", false, "start only the task-root window")
		cmd.Flags().BoolVar(&noRuntime, "no-runtime", false,
			"create worktrees but do not start the session")
		cmd.Flags().BoolVar(&interrupted, "interrupted", false,
			"start every task a computer restart, or anything but stop, interrupted")
	}
	return cmd
}

func (a *App) newStopCmd() *cobra.Command {
	var root bool
	cmd := &cobra.Command{
		Use:   "stop TASK [REPO | _WINDOW | --root]",
		Short: "Stop the task's agents, leaving worktrees untouched",
		Long: "stop interrupts the agents, gives them a moment, then ends the session.\n" +
			"Worktrees and branches are not touched. Name REPO or --root to stop only\n" +
			"that primary window, or an extra window by its name, such as _mon, to\n" +
			"close only that one; the other windows stay open. A saved window that is\n" +
			"closed stays saved, and start opens it again; forget it with\n" +
			"`tspace window TASK --forget NAME`. TASK must be explicit.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := explicitTask(args[0]); err != nil {
				return err
			}
			if root || len(args) == 2 {
				window, err := windowArg(args, root, "stop")
				if err != nil {
					return err
				}
				label := "the root window"
				if !root {
					label = window
				}
				if err := a.workspaceFor(cmd).StopWindow(cmd.Context(), args[0], window); err != nil {
					return err
				}
				a.printf("stopped %s of %s; the rest of the task keeps running\n", label, args[0])
				return nil
			}
			running, err := a.workspaceFor(cmd).Stop(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			a.printf("%s\n", stoppedText(args[0], running))
			return nil
		},
	}
	cmd.Flags().BoolVar(&root, "root", false, "stop only the task-root window")
	return cmd
}

// startInterrupted starts every interrupted task in turn, carrying on past
// one that fails.
func (a *App) startInterrupted(cmd *cobra.Command, fresh bool) error {
	started, failed, err := a.workspaceFor(cmd).StartInterrupted(cmd.Context(), workspace.StartOptions{Fresh: fresh})
	if err != nil {
		return err
	}
	return interruptedResult(started, failed, func(text string) { a.printf("%s\n", text) })
}

// interruptedResult says how starting the interrupted tasks went, in the
// words start --interrupted and dash both use: by done when all started,
// as the error otherwise.
func interruptedResult(started, failed []string, done func(string)) error {
	n := len(started) + len(failed)
	switch {
	case n == 0:
		done("no task was interrupted")
	case len(failed) > 0:
		return fmt.Errorf("started %d of %d interrupted tasks; %s did not start", len(started), n, joinNames(failed))
	default:
		done(fmt.Sprintf("started %d interrupted task%s: %s", n, workspace.Plural(n), joinNames(started)))
	}
	return nil
}

func (a *App) newRestartCmd() *cobra.Command {
	var root, resume, fresh bool
	cmd := &cobra.Command{Use: "restart TASK [REPO | _WINDOW | --root]", Short: "Relaunch a dead agent or shell",
		Long: "restart relaunches a dead repository window, or with --root the task-root\n" +
			"window, using its configured command. A window is dead when `tspace status`\n" +
			"shows it as such: its command has exited. An extra window, named with its\n" +
			"leading '_', is relaunched with the command it was saved or opened with.\n\n" +
			"It refuses live panes. It replaces the old pane's output, so inspect that\n" +
			"first. It never reruns setup hooks.\n\n" +
			"--resume runs the window's resume command instead, which brings the agent\n" +
			"back with its conversation. Each agent has its own way of doing that, so\n" +
			"tspace knows none; it is set with the agent, one flag per word:\n\n" +
			"  tspace config resume claude --continue          default for new tasks\n" +
			"  tspace task update PAY-142 --resume codex --resume resume --resume=--last\n" +
			"  tspace repo update PAY-142 backend --resume aider --resume=--restore-chat-history\n\n" +
			"An agent resumed in the directory it ran in finds its conversation there.\n" +
			"Without --resume, a window with a resume command is resumed too, and\n" +
			"started fresh if that exits at once; --fresh never resumes.",
		Args: cobra.RangeArgs(1, 2), RunE: func(cmd *cobra.Command, args []string) error {
			if !root && len(args) == 1 {
				return fmt.Errorf("name a repository, or use --root for the task-root window")
			}
			window, err := windowArg(args, root, "restart")
			if err != nil {
				return err
			}
			opts := workspace.RestartOptions{Window: window, Resume: resume, Fresh: fresh}
			name, err := a.resolveTask(args[0])
			if err != nil {
				return err
			}
			label, resumed, err := a.workspaceFor(cmd).Restart(cmd.Context(), name, opts)
			if err != nil {
				return err
			}
			a.printf("%s\n", restartedText(label, name, resumed))
			return nil
		}}
	cmd.Flags().BoolVar(&root, "root", false, "restart the task-root window")
	cmd.Flags().BoolVar(&resume, "resume", false, "run the window's resume command, bringing the agent back with its conversation")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "run the window's own command, never its resume command")
	cmd.MarkFlagsMutuallyExclusive("resume", "fresh")
	return cmd
}

func (a *App) newAttachCmd() *cobra.Command {
	var newTab bool
	cmd := &cobra.Command{
		Use:   "attach [TASK]",
		Short: "Attach to the task's session",
		Long: "attach prints the task's brief and handoff, then hands the terminal to the\n" +
			"task's session; inside the same multiplexer it switches the current\n" +
			"client instead. Detach with the multiplexer's detach key (tmux: the\n" +
			"prefix, then d; zellij: Ctrl-o, then d), which leaves everything running.\n\n" +
			"The session must already be up (`tspace start TASK`), and attach needs a TTY.\n" +
			"To look at a task without one, use `tspace status TASK`.\n\n" +
			"--new-tab attaches in a new tab of the terminal set with `tspace config\n" +
			"terminal` instead, and needs no TTY, so a script or an agent can run it.\n" +
			"It does not wait for the tab: it returns once the terminal command has\n" +
			"started (after at most 2 seconds for one that keeps running), and fails\n" +
			"for one that fails at once. The tab gets its own client, so run inside a\n" +
			"task's session it does not switch the current client. When no terminal\n" +
			"is set or it fails, the error ends with the `tspace attach TASK` line\n" +
			"to run in a terminal instead.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := a.loadTask(taskArg(args))
			if err != nil {
				return err
			}
			if newTab {
				return a.attachInNewTab(cmd.Context(), t.Name)
			}
			// Label the hosting tab before handing the terminal over, so the tab
			// is identifiable even after detaching.
			setTitle(a.Out, "tspace: "+t.Label(), a.noTitle)
			a.printTaskContext(t)
			return attachFailed(a.Runtime.Attach(cmd.Context(), a.Runtime.SessionName(t.Name)), t.Name)
		},
	}
	cmd.Flags().BoolVar(&newTab, "new-tab", false, newTabUsage)
	return cmd
}

// windowArg is the window TASK [WINDOW | --root] names, for verb. The root
// window is spelled --root, which keeps a typed name from reaching it.
func windowArg(args []string, root bool, verb string) (string, error) {
	switch {
	case root && len(args) == 2:
		return "", fmt.Errorf("--root cannot be combined with a repository")
	case root:
		return task.RootWindowName, nil
	case args[1] == task.RootWindowName:
		return "", fmt.Errorf("%s is the root window; %s it with: tspace %s %s --root", args[1], verb, verb, args[0])
	}
	return args[1], nil
}

// worktreeDir resolves TASK [REPO] to a single worktree path.
func (a *App) worktreeDir(t *task.Task, repoArg string) (task.Repo, string, error) {
	return workspace.WorktreeDir(t, repoArg)
}
