package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wuyuz99/taskspace/internal/fspath"
	tsgit "github.com/wuyuz99/taskspace/internal/git"
	"github.com/wuyuz99/taskspace/internal/task"
)

// ForceAdvice is the part of a refusal that says how to override it.
const ForceAdvice = "re-run with --force"

// RefusedError is a refusal that --force overrides, with ForceAdvice between
// Before and After. dash runs no --force of its own, so it names the command
// there instead, with Instead.
type RefusedError struct {
	Before, After string
}

func (e *RefusedError) Error() string { return e.Before + ForceAdvice + e.After }

// Instead is the refusal with command in place of ForceAdvice.
func (e *RefusedError) Instead(command string) string {
	return e.Before + "run " + command + e.After
}

// CleanOptions shape Clean.
type CleanOptions struct {
	// Repos limits cleanup to these repositories and their saved windows.
	Repos []string
	// DeleteBranch also deletes task branches whose work is merged or pushed.
	DeleteBranch bool
	// Force discards uncommitted work and unmerged branches.
	Force bool
	// Remove deletes the record and notes too once the worktrees are gone,
	// as Delete does.
	Remove bool
	// AllWorktrees, with Remove, also removes the worktrees in the task's
	// directory that it does not record, under the same checks. Their
	// branches are kept.
	AllWorktrees bool
}

// Clean stops the task's session and removes its worktrees, refusing before
// it touches anything, the session included, if work could be lost. The
// record and notes survive unless opts.Remove.
func (s *Service) Clean(ctx context.Context, name string, opts CleanOptions) error {
	t, ctx, unlock, err := s.Lock(ctx, name, s.command("tspace clean"), true)
	if err != nil {
		return err
	}
	defer unlock()
	if opts.AllWorktrees && !opts.Remove {
		return fmt.Errorf("--all-worktrees finishes a task, so it needs --rm")
	}
	selected := t
	if len(opts.Repos) > 0 {
		if opts.Remove {
			return fmt.Errorf("--rm cannot be combined with individual repositories")
		}
		only := *t
		only.Repos = map[string]task.Repo{}
		for _, name := range opts.Repos {
			r, ok := t.Repo(name)
			if !ok {
				return t.NoRepo(name)
			}
			only.Repos[name] = r
		}
		selected = &only
	}
	if len(t.Repos) == 0 && !opts.AllWorktrees {
		s.report(NoRepositories{Task: t.Name})
		if !opts.Remove {
			return nil
		}
		if _, err := s.stopForClean(ctx, t); err != nil {
			return fmt.Errorf("%w; the record of %s is kept", err, t.Name)
		}
		return s.finish(ctx, t)
	}

	// The whole plan is made under the lock it is carried out under, so
	// nothing changes in between.
	plans, err := s.inspectForClean(ctx, selected, opts)
	if err != nil {
		return err
	}
	if blocked := blockers(plans); len(blocked) > 0 && !opts.Force {
		return &RefusedError{
			Before: fmt.Sprintf("refusing to clean %s; work would be lost:\n\n%s\n\ncommit, push or stash it, or ",
				t.Name, strings.Join(blocked, "\n")),
			After: " to discard it",
		}
	}

	// Stop the runtime only once the safety checks have passed, so a refused
	// clean does not disrupt running agents as a side effect.
	var stopped bool
	stoppedWhat := "stopped " + t.Name
	if len(opts.Repos) > 0 {
		stoppedWhat = "closed the windows of " + strings.Join(selected.RepoNames(), ", ")
		if stopped, err = s.stopSelectedForClean(ctx, t, selected); err != nil {
			return fmt.Errorf("%w; the worktrees are left alone", err)
		}
	} else if stopped, err = s.stopForClean(ctx, t); err != nil {
		return fmt.Errorf("%w; the worktrees are left alone", err)
	}
	// An agent may have committed, or left changes, as it shut down; what is
	// removed is decided by what the worktrees hold now, not before the stop.
	if stopped {
		if plans, err = s.inspectForClean(ctx, selected, opts); err != nil {
			return err
		}
		if blocked := blockers(plans); len(blocked) > 0 && !opts.Force {
			return &RefusedError{
				Before: fmt.Sprintf("%s, but kept the worktrees; work appeared as its agents stopped:\n\n%s\n\ncommit, push or stash it, or ",
					stoppedWhat, strings.Join(blocked, "\n")),
				After: " to discard it; tspace start " + t.Name + " brings the windows back",
			}
		}
	}

	for _, p := range plans {
		if p.Present {
			// git cannot delete a read-only file on Windows, and leaves the
			// directory behind if it fails part way.
			if p.Repo.Reference {
				if err := fspath.SetReadOnly(p.Repo.Worktree, false); err != nil {
					return fmt.Errorf("%s: make its files writable to remove them: %w", p.Name, err)
				}
			}
			if err := s.Git.RemoveWorktree(ctx, p.Repo.Path, p.Repo.Worktree, opts.Force); err != nil {
				if p.Repo.Reference {
					s.protect(p.Name, p.Repo.Worktree)
				}
				return fmt.Errorf("%s: %w", p.Name, err)
			}
			s.report(WorktreeRemoved{Repo: p.Name})
		} else {
			s.report(NoWorktree{Repo: p.Name})
		}

		if p.Unrecorded {
			if opts.DeleteBranch && p.Repo.Branch != "" && !recordsBranch(t, p.Repo) {
				s.report(BranchKept{Repo: p.Name, Branch: p.Repo.Branch, Reason: "the task does not record it", Path: p.Repo.Path, Orphaned: true})
			}
			continue
		}

		// Branch handling runs even when the worktree was already gone: a
		// repeated `clean --delete-branch` must still evaluate the branch
		// rather than silently skipping it.
		if !opts.DeleteBranch || p.Discard.Tip == "" {
			continue
		}
		if !p.Discard.Safe() && !opts.Force {
			s.report(BranchKept{Repo: p.Name, Branch: p.Repo.Branch, Reason: p.Discard.Reason(), Path: p.Repo.Path, Orphaned: opts.Remove})
			continue
		}
		// Only the commit found safe goes; a branch that moved since is kept.
		if err := s.Git.DeleteBranchAt(ctx, p.Repo.Path, p.Repo.Branch, p.Discard.Tip); err != nil {
			s.report(BranchNotDeleted{Repo: p.Name, Branch: p.Repo.Branch, Err: err})
			continue
		}
		s.report(BranchDeleted{Repo: p.Name, Branch: p.Repo.Branch, Reason: p.Discard.Reason()})
	}

	// The rest of the task keeps running, so only the cleaned windows'
	// signals go.
	if len(opts.Repos) > 0 {
		for _, name := range selected.RepoNames() {
			_ = s.Store.ClearSignal(t.Name, name)
		}
		for _, w := range t.Windows {
			if _, ok := selected.Repos[w.Repo]; ok {
				_ = s.Store.ClearSignal(t.Name, w.SessionName())
			}
		}
		s.report(Cleaned{Task: t.Name, Repos: selected.RepoNames()})
		return nil
	}

	// The editor workspace lists the worktrees just removed, and is written
	// again by tspace editor; it must not keep the directory alive.
	_ = os.Remove(s.Store.CodeWorkspacePath(t.Name))
	if err := s.Store.ClearSignals(t.Name); err != nil {
		s.warnf("tspace: %v", err)
	}

	// Tidy the now-empty workspace directory, but never recursively: this
	// fails, deliberately, while the task's .context notes are still there.
	// Worktrees are disposable; the brief that describes them is not, and only
	// task rm or an explicit Remove deletes it.
	_ = os.Remove(s.Store.TaskDir(t.Name))

	s.report(Cleaned{Task: t.Name, Removing: opts.Remove})
	if opts.Remove {
		return s.finish(ctx, t)
	}
	return nil
}

// stopForClean ends the task's session if it is running. A session it cannot
// check might be running, and its worktrees must not go from under it, so
// that refuses. It reports whether it stopped one.
func (s *Service) stopForClean(ctx context.Context, t *task.Task) (stopped bool, err error) {
	running, err := s.SessionUp(ctx, t.Name)
	if err != nil {
		return false, err
	}
	if running {
		session := s.Runtime.SessionName(t.Name)
		if err := s.Runtime.Stop(ctx, session); err != nil {
			return false, fmt.Errorf("could not stop %s: %w", session, err)
		}
		s.report(SessionStopped{Session: session})
		stopped = true
	}
	s.markStopped(t.Name)
	return stopped, nil
}

// finish deletes a cleaned task's record and notes, but only if nothing else
// is left in its directory: a worktree repo rm left behind is work the record
// is the last pointer to.
func (s *Service) finish(ctx context.Context, t *task.Task) error {
	entries, err := os.ReadDir(s.Store.TaskDir(t.Name))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var left []string
	for _, e := range entries {
		if e.Name() != ".context" {
			left = append(left, e.Name())
		}
	}
	if len(left) > 0 {
		// Only a hint, so a directory that cannot be inspected goes without.
		hint := ""
		if found, err := s.unrecordedWorktrees(ctx, t); err == nil && len(found) > 0 {
			hint = fmt.Sprintf("; to remove its worktrees too, run: tspace clean %s --rm --all-worktrees", t.Name)
		}
		return fmt.Errorf("kept the record of %s: %s still holds %s, which clean did not create; remove it, then run: tspace task rm %s%s",
			t.Name, s.Store.TaskDir(t.Name), strings.Join(left, ", "), t.Name, hint)
	}
	return s.Delete(t)
}

// Delete removes a task whose worktrees are gone: its record and its notes.
// The caller holds the task's lock.
func (s *Service) Delete(t *task.Task) error {
	if err := s.DeleteRecord(t); err != nil {
		return err
	}
	held, err := s.Store.RemoveNotes(t.Name)
	if err != nil {
		return err
	}
	if len(held) > 0 {
		s.report(NotesRemoved{Task: t.Name, Files: held})
	}
	return nil
}

// DeleteRecord removes the task's record alone. The caller holds the task's
// lock.
func (s *Service) DeleteRecord(t *task.Task) error {
	if err := s.Store.Delete(t.Name); err != nil {
		return err
	}
	s.report(RecordRemoved{Task: t.Name})
	return nil
}

// cleanPlan is what Clean intends to do to one repository.
type cleanPlan struct {
	Name     string
	Repo     task.Repo
	Present  bool
	Blockers []string
	Discard  tsgit.Discardability
	// Unrecorded is a worktree the task does not record; its branch stays.
	Unrecorded bool
}

// inspectForClean gathers the full picture before anything is removed, so
// that a refusal can list every problem at once rather than failing halfway.
func (s *Service) inspectForClean(ctx context.Context, t *task.Task, opts CleanOptions) ([]cleanPlan, error) {
	var plans []cleanPlan

	for _, name := range t.RepoNames() {
		r := t.Repos[name]
		excludedBranch := ""
		if opts.DeleteBranch {
			excludedBranch = r.Branch
		}
		p, err := s.inspectWorktree(ctx, name, r, excludedBranch)
		if err != nil {
			return nil, err
		}

		// A reference has no branch, so nothing of the task's is in one.
		if opts.DeleteBranch && !r.Reference {
			d, err := s.Git.CanDiscardBranch(ctx, r.Path, r.Branch, r.Base)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			p.Discard = d
		}
		plans = append(plans, p)
	}
	if !opts.AllWorktrees {
		return plans, nil
	}

	found, err := s.unrecordedWorktrees(ctx, t)
	if err != nil || len(found) == 0 {
		return plans, err
	}
	tasks, err := s.Store.List()
	if err != nil {
		return nil, fmt.Errorf("check worktree ownership: %w", err)
	}
	// They go first, so that a branch of the task's that one has checked out
	// is free to be deleted.
	var extra []cleanPlan
	for _, u := range found {
		if owner, repo := worktreeOwner(tasks, u.Worktree); owner != "" {
			return nil, fmt.Errorf("%s is %s's %s; clean that task, or move the worktree out, first", u.Worktree, owner, repo)
		}
		// The branch being deleted in the same repository protects nothing.
		excludedBranch := ""
		if opts.DeleteBranch {
			for _, r := range t.Repos {
				if fspath.Same(r.Path, u.Path) {
					excludedBranch = r.Branch
				}
			}
		}
		p, err := s.inspectWorktree(ctx, filepath.Base(u.Worktree), u, excludedBranch)
		if err != nil {
			return nil, err
		}
		p.Unrecorded = true
		extra = append(extra, p)
	}
	return append(extra, plans...), nil
}

// recordsBranch reports whether u's branch is that of one of t's repositories.
func recordsBranch(t *task.Task, u task.Repo) bool {
	for _, r := range t.Repos {
		if r.Branch == u.Branch && fspath.Same(r.Path, u.Path) {
			return true
		}
	}
	return false
}

// inspectWorktree finds what removing r's worktree would lose. A detached
// HEAD is not protected by excludedBranch, which is about to be deleted.
func (s *Service) inspectWorktree(ctx context.Context, name string, r task.Repo, excludedBranch string) (cleanPlan, error) {
	p := cleanPlan{Name: name, Repo: r}
	st, err := s.Git.WorktreeStatus(ctx, r.Worktree)
	if err != nil {
		return p, fmt.Errorf("%s: %w", name, err)
	}
	p.Present = st.Exists
	if !st.Exists {
		return p, nil
	}
	// A reference is detached, and a commit made in it anyway is lost with it
	// unless something else points at it.
	if st.Branch == "" {
		safe, err := s.Git.HeadReferenced(ctx, r.Worktree, excludedBranch)
		if err != nil {
			return p, fmt.Errorf("%s: %w", name, err)
		}
		if !safe {
			p.Blockers = append(p.Blockers, fmt.Sprintf("  %s: detached HEAD has commits not protected by a surviving branch or tag; create a branch at HEAD before cleaning", name))
		}
	}
	if n := st.DirtyCount(); n > 0 {
		p.Blockers = append(p.Blockers,
			fmt.Sprintf("  %s: %d uncommitted change%s in %s", name, n, Plural(n), r.Worktree))
	}
	if st.Stashes > 0 {
		p.Blockers = append(p.Blockers,
			fmt.Sprintf("  %s: %d stash%s on %s", name, st.Stashes, StashPlural(st.Stashes), r.Branch))
	}
	// A locked worktree is git's way of saying "someone meant this to stay";
	// report it rather than surfacing a raw git failure later.
	if wt, err := s.Git.FindWorktree(ctx, r.Path, r.Worktree); err == nil && wt != nil && wt.Locked {
		reason := wt.LockReason
		if reason == "" {
			reason = "no reason given"
		}
		p.Blockers = append(p.Blockers,
			fmt.Sprintf("  %s: worktree is locked (%s)", name, reason))
	}
	return p, nil
}

// unrecordedWorktrees finds the linked worktrees directly in t's directory
// that t does not record: made by hand, or left by repo rm --keep-worktree.
// Anything else there, a clone of its own included, is not git's to remove
// and is left out.
func (s *Service) unrecordedWorktrees(ctx context.Context, t *task.Task) ([]task.Repo, error) {
	entries, err := os.ReadDir(s.Store.TaskDir(t.Name))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []task.Repo
	for _, e := range entries {
		dir := s.Store.WorktreePath(t.Name, e.Name())
		if !e.IsDir() { // a link is not followed
			continue
		}
		if owner, _ := worktreeOwner([]*task.Task{t}, dir); owner != "" {
			continue
		}
		main, wt, err := s.Git.LinkedWorktree(ctx, dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if wt != nil {
			found = append(found, task.Repo{Path: main, Branch: wt.Branch, Worktree: dir})
		}
	}
	return found, nil
}

func blockers(plans []cleanPlan) []string {
	var out []string
	for _, p := range plans {
		out = append(out, p.Blockers...)
	}
	return out
}

// Plural is the ending for n of a noun, such as "commit" + Plural(n).
func Plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// StashPlural is Plural for a noun ending in -sh, such as "stash".
func StashPlural(n int) string {
	if n == 1 {
		return ""
	}
	return "es"
}
