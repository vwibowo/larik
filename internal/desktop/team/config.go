// Package team is the task board of a Desktop Workspace: tasks for an AI
// team, the roles that take them, and a dispatcher that runs each task as
// a CLI agent in a session of its own, on a git branch of its own.
//
// The package knows nothing of the window. Desktop gives the dispatcher a
// Runner that starts and watches sessions, and draws the board.
package team

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Role is a member of the team: what it is called, the CLI agent that
// plays it, and what it is told about its job.
type Role struct {
	// Name is how the role shows, as "Tech Lead"; Handle is how tasks and
	// mentions name it, as "techlead".
	Name   string `json:"name"`
	Handle string `json:"handle"`
	// Agent is the CLI agent that plays the role, one of Agents: claude,
	// codex, gemini, opencode, or custom for Command. Model is the model it
	// runs, or empty for the agent's default; Args are flags added to its
	// command line, as "--permission-mode acceptEdits".
	Agent string `json:"agent,omitempty"`
	Model string `json:"model,omitempty"`
	Args  string `json:"args,omitempty"`
	// Command is the shell command line of a custom agent. It runs in the
	// task's folder with the task's prompt in $LARIK_TASK_PROMPT, and the
	// model in $LARIK_TASK_MODEL, as `aider --model "$LARIK_TASK_MODEL"
	// --message "$LARIK_TASK_PROMPT"`.
	Command string `json:"command,omitempty"`
	// Prompt tells the agent its role, before the task.
	Prompt string `json:"prompt,omitempty"`
	// Branch makes the role work on a branch of its own for each task, in
	// a git repository: a role that changes code.
	Branch bool `json:"branch,omitempty"`
	// Reviews makes the role review what branch roles finish.
	Reviews bool `json:"reviews,omitempty"`
	// Max bounds how many of the role's tasks run at once; 0 leaves only
	// the team's bound.
	Max int `json:"max,omitempty"`
}

// Config is a team and how hard it may work.
type Config struct {
	Roles []Role `json:"roles"`
	// Workers is how many tasks run at once.
	Workers int `json:"workers,omitempty"`
	// Attempts is how many times a failing task runs before it fails for
	// good; Rounds how many times review may send it back.
	Attempts int `json:"attempts,omitempty"`
	Rounds   int `json:"rounds,omitempty"`
	// TimeoutMinutes ends a task that runs longer.
	TimeoutMinutes int `json:"timeoutMinutes,omitempty"`
	// Paused stops new tasks from starting; those running go on.
	Paused bool `json:"paused,omitempty"`
}

// Defaults of a Config, and its bounds.
const (
	DefaultWorkers  = 3
	DefaultAttempts = 2
	DefaultRounds   = 3
	DefaultTimeout  = 60
	MaxWorkers      = 16
	MaxRoles        = 20
	maxCommand      = 4 << 10
	maxPrompt       = 8 << 10
)

// ProjectFile is where a project keeps its own team, under its root.
const ProjectFile = ".larik/workspace.json"

var handleRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)

// DefaultConfig is the team Desktop starts with: a planner who splits work
// into tasks, an engineer who does them, and a tech lead who reviews them.
func DefaultConfig() Config {
	return Config{Roles: []Role{
		{Name: "Planner", Handle: "planner", Agent: "claude",
			Prompt: "Plan and design; do not change code yourself. Study what is asked and the code it touches, then split it into tasks small enough for one engineer session each, one repository per task, and add them to the board with --dir set to that repository.\n" +
				"Each engineer task starts on a new branch from the repository's default branch, and nothing is merged between tasks, so no task can build on another's work. Make every task stand on its own; work that depends on other work belongs in the same task. Tasks have no order: those in one repository run one at a time.\n" +
				"The engineer sees only what you write, so each task says what to change and why, the files or areas involved, and how to tell it is done: the behavior expected and the tests that must pass.\n" +
				"When you report done, list the tasks you added by number and title."},
		{Name: "Engineer", Handle: "engineer", Agent: "claude", Branch: true,
			Prompt: "Work as a senior software engineer. Do the task completely and change only what it needs. Run the project's build and tests, and commit your work with a clear message.\n" +
				"No one is there to answer questions: where the task leaves a choice open, make a reasonable one and say what you chose when you report done."},
		{Name: "Tech Lead", Handle: "techlead", Agent: "claude", Reviews: true,
			Prompt: "Review the change against what its task asked for: correctness, safety, tests and fit with the codebase. Run its build and tests.\n" +
				"Approve it when it does what the task asked and is safe to merge. Send it back only for real problems: a bug, a failing build or test, a missing requirement, a security issue. Do not ask for work beyond the task or send it back for style alone; mention small points when you approve. Each round sent back costs time, and after a few the task waits for the user.\n" +
				"Write each note as something to fix: the file, what is wrong, and what to do."},
	}}
}

// Normalized fills the defaults of c and clamps its bounds.
func (c Config) Normalized() Config {
	if c.Workers <= 0 {
		c.Workers = DefaultWorkers
	}
	c.Workers = min(c.Workers, MaxWorkers)
	if c.Attempts <= 0 {
		c.Attempts = DefaultAttempts
	}
	c.Attempts = min(c.Attempts, 10)
	if c.Rounds <= 0 {
		c.Rounds = DefaultRounds
	}
	c.Rounds = min(c.Rounds, 10)
	if c.TimeoutMinutes <= 0 {
		c.TimeoutMinutes = DefaultTimeout
	}
	c.TimeoutMinutes = min(c.TimeoutMinutes, 24*60)
	roles := make([]Role, len(c.Roles))
	for i, r := range c.Roles {
		roles[i] = r.normalized()
	}
	c.Roles = roles
	return c
}

// Validate tells what is wrong with a role.
func (r Role) Validate() error {
	switch {
	case strings.TrimSpace(r.Name) == "":
		return errors.New("a role needs a name")
	case !handleRe.MatchString(r.Handle):
		return fmt.Errorf("handle %q: use 1–24 lowercase letters, digits or dashes, starting with a letter", r.Handle)
	case r.validateAgent() != nil:
		return r.validateAgent()
	case len(r.Command) > maxCommand:
		return fmt.Errorf("role %s: command exceeds 4 KiB", r.Handle)
	case strings.ContainsRune(r.Command, 0):
		return fmt.Errorf("role %s: command contains a NUL byte", r.Handle)
	case len(r.Prompt) > maxPrompt:
		return fmt.Errorf("role %s: prompt exceeds 8 KiB", r.Handle)
	case r.Max < 0:
		return fmt.Errorf("role %s: max must not be negative", r.Handle)
	}
	return nil
}

// Validate tells what is wrong with a team.
func (c Config) Validate() error {
	if len(c.Roles) == 0 {
		return errors.New("the team has no roles")
	}
	if len(c.Roles) > MaxRoles {
		return fmt.Errorf("the team has more than %d roles", MaxRoles)
	}
	seen := map[string]bool{}
	for _, r := range c.Roles {
		if err := r.Validate(); err != nil {
			return err
		}
		if seen[r.Handle] {
			return fmt.Errorf("two roles have the handle %q", r.Handle)
		}
		seen[r.Handle] = true
	}
	return nil
}

// Role finds a role by its handle.
func (c Config) Role(handle string) (Role, bool) {
	handle = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(handle)), "@")
	for _, r := range c.Roles {
		if r.Handle == handle {
			return r, true
		}
	}
	return Role{}, false
}

// Reviewer is the role that reviews finished work, if the team has one.
func (c Config) Reviewer() (Role, bool) {
	for _, r := range c.Roles {
		if r.Reviews {
			return r, true
		}
	}
	return Role{}, false
}

// FindProjectFile returns the ProjectFile of the nearest folder from dir
// up that has one, or "".
func FindProjectFile(dir string) string {
	for dir != "" {
		path := filepath.Join(dir, ProjectFile)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// ReadProjectFile reads a project's team. A file without roles keeps the
// roles of base and changes only the bounds it sets.
func ReadProjectFile(path string, base Config) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return base, err
	}
	defer f.Close()
	var c Config
	dec := json.NewDecoder(&limited{r: f, n: 256 << 10})
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return base, fmt.Errorf("%s: %w", path, err)
	}
	if len(c.Roles) == 0 {
		c.Roles = base.Roles
	}
	if c.Workers == 0 {
		c.Workers = base.Workers
	}
	if c.Attempts == 0 {
		c.Attempts = base.Attempts
	}
	if c.Rounds == 0 {
		c.Rounds = base.Rounds
	}
	if c.TimeoutMinutes == 0 {
		c.TimeoutMinutes = base.TimeoutMinutes
	}
	c.Paused = base.Paused
	if err := c.Validate(); err != nil {
		return base, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// limited reads at most n bytes, then fails, so a huge file can't be read
// whole.
type limited struct {
	r interface{ Read([]byte) (int, error) }
	n int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("file is too large")
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}
