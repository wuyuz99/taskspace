// Package task holds the declarative model for a logical task and its
// persistence.
//
// The record holds only declarative metadata. Runtime state — whether a session
// is up, whether a worktree is dirty — is deliberately absent: it is queried
// live from the multiplexer and git on every command. What must outlive a
// session, such as what it was running, is session memory beside the record;
// see run.go.
package task

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Task is a logical unit of work spanning one or more repositories.
//
// The record holds identity and configuration. The task's prose — its brief and
// its handoff — lives in Markdown files under the task's .context directory,
// where a person and an agent in a worktree can both reach it. See notes.go.
type Task struct {
	// Version is the record's format; see CurrentVersion and formatVersion.
	Version int             `json:"version,omitempty"`
	Name    string          `json:"name"`
	Repos   map[string]Repo `json:"repos,omitempty"`
	Title   string          `json:"title,omitempty"`
	// Kind is what sort of work the task is, in the person's own words, such
	// as review or investigation. tspace only shows it and groups by it.
	Kind      string `json:"kind,omitempty"`
	Ticket    string `json:"ticket,omitempty"`
	TicketURL string `json:"ticket_url,omitempty"`
	// Agent is the command for the task's root window, as argv. That window
	// opens in the directory holding every worktree, where one agent can reach
	// every repository. Empty means the user's shell.
	Agent []string `json:"agent,omitempty"`
	// Resume is the command that brings Agent back with its conversation, for
	// restart --resume: `claude --continue`, say. Each agent has its own way,
	// so tspace knows none; empty means the agent cannot be resumed.
	Resume []string `json:"resume,omitempty"`
	// AgentRepo, when set, is the repository whose window runs Agent, in its
	// worktree, in place of a task-root window. task create sets it for a task
	// with one repository, so its agent works in the code rather than a
	// directory above it.
	AgentRepo string `json:"agent_repo,omitempty"`
	// RootWindow says the task has a task-root window although AgentRepo runs
	// its agent; that window runs a shell. It is set when a second repository
	// is added, or by task create --with-root, and never cleared on its own: a
	// running root window must not vanish because a repository went.
	RootWindow bool `json:"root_window,omitempty"`
	// Windows are the extra windows its session gets on every start, besides
	// the root and repository windows.
	Windows []Window `json:"windows,omitempty"`
}

// Repo is one repository enrolled in a task.
type Repo struct {
	// Path is the canonical absolute path of the source repository.
	Path string `json:"path"`
	// Branch is the branch checked out in the worktree, by default agent/<task>.
	// A reference has none.
	Branch string `json:"branch"`
	// Base is the ref the branch was created from, recorded at creation time so
	// that later safety checks compare against the same ref.
	Base string `json:"base,omitempty"`
	// BaseAssumed marks a guess for an existing branch, which must be
	// confirmed before it can be used to rewrite history.
	BaseAssumed bool `json:"base_assumed,omitempty"`
	// Worktree is the absolute path of this repo's worktree for the task.
	Worktree string `json:"worktree"`
	// PostCreate is an optional shell command run once in a freshly created
	// worktree, for the .env / node_modules / venv problem.
	PostCreate string `json:"post_create,omitempty"`
	// Agent is the command to launch, as argv. Empty means the user's shell.
	Agent []string `json:"agent,omitempty"`
	// Resume brings Agent back with its conversation; see Task.Resume.
	Resume []string `json:"resume,omitempty"`
	// Reference marks a repository the task only reads: its worktree is
	// checked out at Base, detached, with its files read-only, and it has no
	// branch, window, agent or post_create hook. The task-root window sees it.
	Reference bool `json:"reference,omitempty"`
}

// AgentLabel renders the agent for display.
func (r Repo) AgentLabel() string { return CommandLabel(r.Agent) }

// CommandLabel names what argv runs, for a table: its program's base name,
// past a leading env and its options and NAME=VALUE settings, which name
// nothing the window runs; an empty argv is the user's shell.
func CommandLabel(argv []string) string {
	if len(argv) > 0 && filepath.Base(argv[0]) == "env" {
		if rest, ok := pastEnv(argv[1:]); ok {
			argv = rest
		}
	}
	if len(argv) == 0 {
		return "shell"
	}
	return filepath.Base(argv[0])
}

// pastEnv is what env runs given args, its options and settings skipped, and
// whether it runs anything. -u, -C, -P and -S take a value, attached or the
// next word, also last in a group such as -iu; -S's value is split into
// words that env reads as more of its arguments.
func pastEnv(args []string) ([]string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		var opt byte
		var val string
		attached := false
		switch {
		case a == "--":
			return args[i+1:], i+1 < len(args)
		case strings.HasPrefix(a, "--"):
			name, v, has := strings.Cut(a[2:], "=")
			switch name {
			case "unset":
				opt = 'u'
			case "chdir":
				opt = 'C'
			case "split-string":
				opt = 'S'
			}
			val, attached = v, has
		case strings.HasPrefix(a, "-") && len(a) > 1:
			if k := strings.IndexAny(a[1:], "uCPS"); k >= 0 {
				opt = a[1+k]
				val = a[2+k:]
				attached = val != ""
			}
		case a == "-" || strings.Contains(a, "="):
		default:
			return args[i:], true
		}
		if opt == 0 {
			continue
		}
		if !attached {
			if i+1 >= len(args) {
				return nil, false
			}
			i++
			val = args[i]
		}
		if opt == 'S' {
			return pastEnv(append(strings.Fields(val), args[i+1:]...))
		}
	}
	return nil, false
}

// Window is an extra window saved with a task or a project.
type Window struct {
	// Name is the window's name without ExtraWindowPrefix.
	Name string `json:"name"`
	// Repo is the repository whose worktree it opens in; empty, the task root.
	Repo string `json:"repo,omitempty"`
	// Command is what it runs, as argv; empty, the user's shell.
	Command []string `json:"command,omitempty"`
}

// ExtraWindowPrefix starts the name of every extra window. Repository names
// must start with a letter or digit, so an extra window can never take a
// repository's window name, and RootWindowName is already reserved.
const ExtraWindowPrefix = "_"

// IsExtraWindow says name is an extra window's, with its leading prefix:
// never a repository's or the root window's.
func IsExtraWindow(name string) bool {
	rest, ok := strings.CutPrefix(name, ExtraWindowPrefix)
	return ok && name != RootWindowName && ValidateName("window", rest) == nil
}

// SessionName is the window's name in the session.
func (w Window) SessionName() string { return ExtraWindowPrefix + w.Name }

// SavedWindow is the saved window named name, with or without its prefix.
func (t *Task) SavedWindow(name string) (int, bool) {
	name = strings.TrimPrefix(name, ExtraWindowPrefix)
	for i, w := range t.Windows {
		if w.Name == name {
			return i, true
		}
	}
	return -1, false
}

// WindowKind is what sort of window a name is.
type WindowKind int

const (
	// RepoWindow is a repository's window.
	RepoWindow WindowKind = iota
	// RootWindow is the window at the task root.
	RootWindow
	// ExtraWindow is one opened with `tspace window`.
	ExtraWindow
)

// KindOf says what sort of window name is. Names alone tell them apart, so a
// window is identified everywhere by its name: RootWindowName, a repository's,
// or an extra window's with its prefix.
func KindOf(name string) WindowKind {
	switch {
	case name == RootWindowName:
		return RootWindow
	case strings.HasPrefix(name, ExtraWindowPrefix):
		return ExtraWindow
	}
	return RepoWindow
}

// RootWindowName names the task's root window. Repository names must start with
// a letter or digit, so no repository window can ever be called this.
const RootWindowName = "_root"

// AgentLabel renders the root window's agent for display.
func (t *Task) AgentLabel() string { return CommandLabel(t.RootAgent()) }

// HasRootWindow reports whether the task's session has a task-root window.
func (t *Task) HasRootWindow() bool { return t.AgentRepo == "" || t.RootWindow }

// RootAgent is the command of the task-root window: the task's agent, unless
// that runs in AgentRepo's window, which leaves the root window a shell.
func (t *Task) RootAgent() []string {
	if t.AgentRepo != "" {
		return nil
	}
	return t.Agent
}

// RepoAgent is the command a repository's window runs: its own agent, or
// for AgentRepo without one, the task's.
func (t *Task) RepoAgent(name string) []string {
	r := t.Repos[name]
	if name == t.AgentRepo && len(r.Agent) == 0 {
		return t.Agent
	}
	return r.Agent
}

// ResumeFor is the command that resumes the agent in a window, or nil if
// there is none: the task's for the window running the task's agent, else the
// repository's own.
//
// It follows RepoAgent and RootAgent, so a resume command always belongs to
// the program the window runs.
func (t *Task) ResumeFor(window string) []string {
	if window == RootWindowName {
		if t.AgentRepo != "" {
			return nil // a shell, beside an agent that runs in AgentRepo
		}
		return t.Resume
	}
	r := t.Repos[window]
	if window == t.AgentRepo && len(r.Agent) == 0 {
		return t.Resume
	}
	return r.Resume
}

// WindowAgent is the command a window runs, root or repository.
func (t *Task) WindowAgent(window string) []string {
	if window == RootWindowName {
		return t.RootAgent()
	}
	return t.RepoAgent(window)
}

// AgentWindow names the window running the task's agent.
func (t *Task) AgentWindow() string {
	if t.AgentRepo != "" {
		return t.AgentRepo
	}
	return RootWindowName
}

// RemoveRepo forgets a repository. Removing AgentRepo moves the task's agent
// back to the task-root window. Either way the task keeps a root window from
// then on: one may have run an agent whose history is in the task directory,
// so a later first repository must not move the agent into a worktree.
//
// The saved windows that open in it go too, and are returned.
func (t *Task) RemoveRepo(name string) (dropped []Window) {
	delete(t.Repos, name)
	kept := t.Windows[:0]
	for _, w := range t.Windows {
		if w.Repo == name {
			dropped = append(dropped, w)
		} else {
			kept = append(kept, w)
		}
	}
	t.Windows = kept
	if len(t.Windows) == 0 {
		t.Windows = nil
	}
	if name == t.AgentRepo {
		t.AgentRepo = ""
	}
	if t.AgentRepo == "" {
		t.RootWindow = true
	}
	return dropped
}

// CanRunAgentIn reports whether repository name can be AgentRepo: one with
// an agent of its own would leave the task's agent nowhere to run.
func (t *Task) CanRunAgentIn(name string) bool {
	r, ok := t.Repos[name]
	return ok && len(r.Agent) == 0 && !r.Reference
}

// WindowRepos returns the repositories with a window of their own, which is
// every one but a reference, in RepoNames' order.
func (t *Task) WindowRepos(names []string) []string {
	var out []string
	for _, n := range names {
		if r, ok := t.Repos[n]; ok && !r.Reference {
			out = append(out, n)
		}
	}
	return out
}

// New returns an empty task with the given name.
func New(name string) *Task {
	t := &Task{Name: name, Repos: map[string]Repo{}}
	t.Version = t.formatVersion()
	return t
}

// RepoNames returns the repo names in stable sorted order, so that output and
// tmux window ordering are deterministic.
func (t *Task) RepoNames() []string {
	names := make([]string, 0, len(t.Repos))
	for n := range t.Repos {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Repo looks up a repo by name.
func (t *Task) Repo(name string) (Repo, bool) {
	r, ok := t.Repos[name]
	return r, ok
}

// NoRepo is the error for a repository name the task doesn't have.
func (t *Task) NoRepo(name string) error {
	return fmt.Errorf("task %q has no repo named %q (has: %s)", t.Name, name, strings.Join(t.RepoNames(), ", "))
}

// NoWindowError is the error for a reference named where a repository's
// window is wanted.
func NoWindowError(name string) error {
	return fmt.Errorf("%s is a reference, which has no window; the task's root window sees it", name)
}

// SetRepo adds or replaces a repo entry.
func (t *Task) SetRepo(name string, r Repo) {
	if t.Repos == nil {
		t.Repos = map[string]Repo{}
	}
	t.Repos[name] = r
}

// DefaultBranch is the branch convention for a task when the config sets no
// prefix of its own.
func DefaultBranch(taskName string) string { return DefaultBranchPrefix + taskName }

// nameRe restricts names to characters that are safe in a path segment and a
// git branch name.
//
// '.' is permitted because repositories legitimately have dots in their names.
// tmux reads '.' and ':' as target syntax (session:window.pane), so the runtime
// layer sanitizes names when building a session name; ':' is rejected outright
// here because it is also awkward in paths and offers nothing.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateName rejects names that would be unsafe as a filename, a branch
// component, or a tmux session name.
func ValidateName(kind, name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%s name is empty", kind)
	case name == "." || name == "..":
		return fmt.Errorf("%s name %q is not allowed", kind, name)
	case strings.ContainsAny(name, `/\`):
		return fmt.Errorf("%s name %q must not contain a path separator", kind, name)
	case !nameRe.MatchString(name):
		return fmt.Errorf("%s name %q must start with a letter or digit and contain only letters, digits, '.', '_' or '-'", kind, name)
	}
	return nil
}
