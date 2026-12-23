package team

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// State is where a task is on the board.
type State string

const (
	Open     State = "open"      // waiting for a free worker
	Starting State = "starting"  // its branch and session are being made
	Running  State = "running"   // an agent works on it
	NeedsYou State = "needs-you" // waiting on the user: a prompt, a dirty repo, a dead end
	Review   State = "review"    // finished, waiting for review
	Done     State = "done"      // approved
	Failed   State = "failed"    // gave up after its attempts
	Canceled State = "canceled"  // stopped by the user
)

// States lists the states in the order the board shows them.
var States = []State{NeedsYou, Running, Starting, Open, Review, Failed, Done, Canceled}

// Active tells a state that holds its repository: no other task may work
// in it meanwhile.
func (s State) Active() bool { return s == Starting || s == Running || s == NeedsYou }

// Finished tells a state the dispatcher leaves alone.
func (s State) Finished() bool { return s == Done || s == Failed || s == Canceled }

// Task is one piece of work for one role.
type Task struct {
	ID           int    `json:"id"`
	Title        string `json:"title"`
	Instructions string `json:"instructions,omitempty"`
	Role         string `json:"role"`
	Dir          string `json:"dir"`
	State        State  `json:"state"`
	// Queue is attached only to Dispatcher snapshots, never saved in the board.
	Queue *QueueReason `json:"-"`
	// Workspace is the workspace whose board shows the task.
	Workspace int `json:"workspace,omitempty"`
	// ReviewOf is the task a review task reviews.
	ReviewOf int `json:"reviewOf,omitempty"`
	// Repo is the root of the git repository the task works in; Branch
	// its branch, made from Base; Prev the branch the repository was on
	// before, to go back to.
	Repo   string `json:"repo,omitempty"`
	Branch string `json:"branch,omitempty"`
	Base   string `json:"base,omitempty"`
	Prev   string `json:"prev,omitempty"`
	// SID is the session of its agent. Claimed tells a task an agent took
	// by itself, with no session of Desktop's.
	SID     string `json:"sid,omitempty"`
	Claimed string `json:"claimed,omitempty"`
	// Attempts counts its runs that failed; Rounds the times review sent
	// it back.
	Attempts int `json:"attempts,omitempty"`
	Rounds   int `json:"rounds,omitempty"`
	// Note says why it waits or failed; Summary what it did, as its
	// commits and the size of its diff.
	Note    string `json:"note,omitempty"`
	Summary string `json:"summary,omitempty"`
	// Worked tells that an agent in its session reported working, so a
	// later done means the agent finished its turn. Waiting tells that it
	// needs the user because the agent waits on a prompt, which clears by
	// itself once answered. Reported is what the agent said of its end,
	// done or failed, for the dispatcher to act on.
	Worked   bool   `json:"worked,omitempty"`
	Waiting  bool   `json:"waiting,omitempty"`
	Reported string `json:"reported,omitempty"`
	// Settled tells that the repository went back to Prev after the task
	// and its summary was taken. Until then the task holds the repository.
	Settled bool      `json:"settled,omitempty"`
	Created time.Time `json:"created"`
	Started time.Time `json:"started,omitzero"`
	Updated time.Time `json:"updated"`
	// Log is what happened to it, a line each, the latest last.
	Log []string `json:"log,omitempty"`
}

// Bounds of what a task carries.
const (
	maxTitle        = 200
	maxInstructions = 16 << 10
	maxNote         = 4 << 10
	maxLog          = 40
	maxTasks        = 2000
)

// NewTask is what adding a task takes.
type NewTask struct {
	Title, Instructions, Role, Dir string
	ReviewOf, Workspace            int
	Branch, Base, Repo             string
}

// Workspace is a board of its own for a project folder: the user makes
// one, and it stays, tasks and all, until the user deletes it.
type Workspace struct {
	ID      int       `json:"id"`
	Name    string    `json:"name"`
	Dir     string    `json:"dir"`
	Created time.Time `json:"created"`
}

const (
	maxWorkspaceName = 80
	maxWorkspaces    = 200
)

// Board is the tasks of every Workspace, kept in a file. The workspaces
// share it, and so its workers and its hold on each repository.
type Board struct {
	mu            sync.Mutex
	persisted     []byte // last validated on-disk snapshot, for the backup
	path          string
	NextID        int          `json:"nextId"`
	Tasks         []*Task      `json:"tasks"`
	NextWorkspace int          `json:"nextWorkspace,omitempty"`
	Spaces        []*Workspace `json:"workspaces,omitempty"`
	now           func() time.Time
	// version counts changes, so a reader can tell the board changed.
	version uint64
}

// OpenBoard reads the board kept in path, or makes an empty one. Tasks
// caught half-started by a crash go back to the queue.
func OpenBoard(path string) (*Board, error) {
	b := &Board{path: path, now: time.Now}
	if path == "" {
		return b, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// A missing primary beside a backup is not a new installation.
		if _, backupErr := os.Stat(boardBackupPath(path)); !errors.Is(backupErr, os.ErrNotExist) {
			return nil, fmt.Errorf("task board %s is missing; inspect %s before restoring it and restarting Desktop", path, boardBackupPath(path))
		}
		return b, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read task board %s: %w", path, err)
	}
	if err := decodeBoard(data, b); err != nil {
		return nil, fmt.Errorf("read task board %s: %w; existing files were left unchanged; inspect %s for recovery before restarting Desktop", path, err, boardBackupPath(path))
	}
	b.persisted = slices.Clone(data)
	b.Tasks = slices.DeleteFunc(b.Tasks, func(t *Task) bool { return t == nil })
	b.Spaces = slices.DeleteFunc(b.Spaces, func(w *Workspace) bool { return w == nil })
	for _, w := range b.Spaces {
		b.NextWorkspace = max(b.NextWorkspace, w.ID)
	}
	var home *Workspace
	for _, t := range b.Tasks {
		b.NextID = max(b.NextID, t.ID)
		if t.State == Starting {
			t.State = Open
			t.logf(b.now(), "back in the queue: Desktop stopped while it started")
		}
		if t.Workspace == 0 {
			// A board from before workspaces: its tasks make the first.
			if home == nil {
				home = b.newWorkspace("", t.Dir)
			}
			t.Workspace = home.ID
		}
	}
	return b, nil
}

// newWorkspace adds a workspace; the caller holds the lock, or owns b.
func (b *Board) newWorkspace(name, dir string) *Workspace {
	dir = filepath.Clean(dir)
	if name = strings.TrimSpace(name); name == "" {
		name = filepath.Base(dir)
	}
	b.NextWorkspace++
	w := &Workspace{ID: b.NextWorkspace, Name: name, Dir: dir, Created: b.now()}
	b.Spaces = append(b.Spaces, w)
	return w
}

func checkWorkspaceName(name string) error {
	switch {
	case len(name) > maxWorkspaceName:
		return fmt.Errorf("a workspace name has at most %d bytes", maxWorkspaceName)
	case strings.ContainsAny(name, "\x00\n\r"):
		return errors.New("a workspace name is one line")
	}
	return nil
}

// Workspaces is a copy of every workspace, oldest first.
func (b *Board) Workspaces() []Workspace {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Workspace, len(b.Spaces))
	for i, w := range b.Spaces {
		out[i] = *w
	}
	return out
}

// Workspace is a copy of workspace id.
func (b *Board) Workspace(id int) (Workspace, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if w := b.workspace(id); w != nil {
		return *w, true
	}
	return Workspace{}, false
}

func (b *Board) workspace(id int) *Workspace {
	for _, w := range b.Spaces {
		if w.ID == id {
			return w
		}
	}
	return nil
}

// AddWorkspace makes a workspace for a folder. With no name it takes the
// folder's.
func (b *Board) AddWorkspace(name, dir string) (Workspace, error) {
	name = strings.TrimSpace(name)
	if dir == "" || !filepath.IsAbs(dir) {
		return Workspace{}, errors.New("a workspace needs an absolute folder")
	}
	if err := checkWorkspaceName(name); err != nil {
		return Workspace{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.Spaces) >= maxWorkspaces {
		return Workspace{}, fmt.Errorf("there are at most %d workspaces; delete one first", maxWorkspaces)
	}
	w := b.newWorkspace(name, dir)
	b.dirty()
	return *w, nil
}

// RenameWorkspace names workspace id anew; an empty name is its folder's.
func (b *Board) RenameWorkspace(id int, name string) (Workspace, error) {
	name = strings.TrimSpace(name)
	if err := checkWorkspaceName(name); err != nil {
		return Workspace{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.workspace(id)
	if w == nil {
		return Workspace{}, fmt.Errorf("no workspace %d", id)
	}
	if name == "" {
		name = filepath.Base(w.Dir)
	}
	if w.Name != name {
		w.Name = name
		b.dirty()
	}
	return *w, nil
}

// deleteWorkspace takes workspace id away with its tasks: those not over
// are canceled, and those that leave no repository on their branch go at
// once. The rest stay, unseen, until the dispatcher settles their
// repositories and prunes them. It returns the sessions to end.
func (b *Board) deleteWorkspace(id int) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.workspace(id) == nil {
		return nil, fmt.Errorf("no workspace %d", id)
	}
	b.Spaces = slices.DeleteFunc(b.Spaces, func(w *Workspace) bool { return w.ID == id })
	var sids []string
	now := b.now()
	for _, t := range b.Tasks {
		if t.Workspace != id {
			continue
		}
		if t.SID != "" {
			sids = append(sids, t.SID)
		}
		if !t.State.Finished() {
			t.State, t.Waiting, t.Reported, t.Claimed = Canceled, false, "", ""
			t.Updated = now
			t.logf(now, "canceled: its workspace was deleted")
		}
	}
	b.pruneLocked(false)
	b.dirty()
	return sids, nil
}

// prune takes the tasks of deleted workspaces off the board, after the
// dispatcher had one go at putting their repositories back on the branch
// they were on. A repository it could not put back stays as the task left
// it, on the task's branch, which no task then holds.
func (b *Board) prune() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pruneLocked(true) {
		b.dirty()
	}
}

func (b *Board) pruneLocked(holding bool) bool {
	n := len(b.Tasks)
	b.Tasks = slices.DeleteFunc(b.Tasks, func(t *Task) bool {
		return t.Workspace != 0 && b.workspace(t.Workspace) == nil && !t.State.Active() && (holding || !t.holds())
	})
	return len(b.Tasks) != n
}

// Version changes whenever the board does.
func (b *Board) Version() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.version
}

// Snapshot is a copy of every task, safe to read without the lock.
func (b *Board) Snapshot() []Task {
	tasks, _ := b.snapshot()
	return tasks
}

// snapshot reads tasks and their version under one lock for derived views.
func (b *Board) snapshot() ([]Task, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Task, len(b.Tasks))
	for i, t := range b.Tasks {
		out[i] = *t
		out[i].Log = slices.Clone(t.Log)
	}
	return out, b.version
}

// Get is a copy of a task.
func (b *Board) Get(id int) (Task, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.find(id)
	if t == nil {
		return Task{}, false
	}
	c := *t
	c.Log = slices.Clone(t.Log)
	return c, true
}

func (b *Board) find(id int) *Task {
	for _, t := range b.Tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// Add puts a task on the board, open. The role must be one of team's.
func (b *Board) Add(team Config, n NewTask) (Task, error) {
	n.Title, n.Role = strings.TrimSpace(n.Title), normalizeRole(n.Role)
	if err := checkTaskText(n.Title, n.Instructions); err != nil {
		return Task{}, err
	}
	if n.Dir == "" || !filepath.IsAbs(n.Dir) {
		return Task{}, errors.New("a task needs an absolute folder")
	}
	if _, ok := team.Role(n.Role); !ok {
		return Task{}, fmt.Errorf("the team has no role %q", n.Role)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n.Workspace != 0 && b.workspace(n.Workspace) == nil {
		return Task{}, fmt.Errorf("there is no workspace %d", n.Workspace)
	}
	if len(b.Tasks) >= maxTasks {
		return Task{}, fmt.Errorf("the board holds at most %d tasks; remove finished ones", maxTasks)
	}
	b.NextID++
	now := b.now()
	t := &Task{ID: b.NextID, Title: n.Title, Instructions: n.Instructions, Role: n.Role, Dir: filepath.Clean(n.Dir),
		State: Open, ReviewOf: n.ReviewOf, Workspace: n.Workspace, Branch: n.Branch, Base: n.Base, Repo: n.Repo, Created: now, Updated: now}
	t.logf(now, "added for @%s", n.Role)
	b.Tasks = append(b.Tasks, t)
	b.dirty()
	return *t, nil
}

// normalizeRole is a role handle as the board keeps it: lowercase, with no
// leading "@".
func normalizeRole(role string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(role)), "@")
}

// checkTaskText checks what a task says: a title, already trimmed, and its
// instructions.
func checkTaskText(title, instructions string) error {
	switch {
	case title == "":
		return errors.New("a task needs a title")
	case len(title) > maxTitle:
		return errors.New("the title exceeds 200 bytes")
	case len(instructions) > maxInstructions:
		return errors.New("the instructions exceed 16 KiB")
	case strings.ContainsRune(title+instructions, 0):
		return errors.New("the task contains a NUL byte")
	}
	return nil
}

// TaskEdit is what editing a queued task may change.
type TaskEdit struct{ Title, Instructions, Role, Dir string }

// neverStarted tells a task that never ran and holds nothing: no run, no
// branch, no repository, no review round. A review task carries the branch
// of the task it reviews, so it counts as started.
func (t *Task) neverStarted() bool {
	return t.Started.IsZero() && t.SID == "" && t.Claimed == "" && t.Repo == "" && t.Branch == "" && t.Base == "" &&
		t.Prev == "" && t.Attempts == 0 && t.Rounds == 0 && t.ReviewOf == 0
}

// errUnchanged tells update that fn changed nothing, so nothing is saved.
var errUnchanged = errors.New("unchanged")

// Edit changes the title, instructions, role or folder of a queued task.
// The role and folder change only for a task that never started, and the
// role must be one of team, the team of the (new) folder. The check, the
// change and the save happen under one lock, so a task the dispatcher
// starts meanwhile is refused rather than half edited.
func (b *Board) Edit(team Config, id int, e TaskEdit) (Task, error) {
	e.Title, e.Role = strings.TrimSpace(e.Title), normalizeRole(e.Role)
	if err := checkTaskText(e.Title, e.Instructions); err != nil {
		return Task{}, err
	}
	if e.Dir == "" || !filepath.IsAbs(e.Dir) {
		return Task{}, errors.New("a task needs an absolute folder")
	}
	e.Dir = filepath.Clean(e.Dir)
	t, err := b.update(id, func(cur *Task, now time.Time) error {
		if cur.State != Open {
			return fmt.Errorf("task #%d is %s; it can no longer be edited", id, cur.State)
		}
		moved := e.Role != cur.Role || e.Dir != cur.Dir
		if moved && !cur.neverStarted() {
			return fmt.Errorf("task #%d already has a branch or a run; its role and folder can no longer change", id)
		}
		if moved {
			if _, ok := team.Role(e.Role); !ok {
				return fmt.Errorf("the team has no role @%s", e.Role)
			}
		}
		var changed []string
		if e.Title != cur.Title {
			changed = append(changed, "title")
		}
		if e.Instructions != cur.Instructions {
			changed = append(changed, "instructions")
		}
		if e.Role != cur.Role {
			changed = append(changed, fmt.Sprintf("role @%s → @%s", cur.Role, e.Role))
		}
		if e.Dir != cur.Dir {
			changed = append(changed, fmt.Sprintf("folder %s → %s", cur.Dir, e.Dir))
		}
		if len(changed) == 0 {
			return errUnchanged
		}
		cur.Title, cur.Instructions, cur.Role, cur.Dir = e.Title, e.Instructions, e.Role, e.Dir
		cur.logf(now, "edited: %s", strings.Join(changed, ", "))
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return t, nil
	}
	return t, err
}

// update changes a task under the lock, saving the board when fn reports a
// change.
func (b *Board) update(id int, fn func(t *Task, now time.Time) error) (Task, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.find(id)
	if t == nil {
		return Task{}, fmt.Errorf("no task %d", id)
	}
	before := *t
	before.Log = slices.Clone(t.Log)
	if err := fn(t, b.now()); err != nil {
		*t = before
		return before, err
	}
	t.Updated = b.now()
	if err := b.saveLocked(); err != nil {
		// Reservations and session IDs must be durable before a worker is
		// acknowledged. Keep the old state so a failed save cannot authorize work.
		*t = before
		fmt.Fprintf(os.Stderr, "larik desktop: save task board: %v\n", err)
		return before, fmt.Errorf("save task board: %w", err)
	}
	b.version++
	c := *t
	c.Log = slices.Clone(t.Log)
	return c, nil
}

func (b *Board) dirty() {
	b.version++
	if err := b.saveLocked(); err != nil {
		// The board in memory is still right; the next change tries again.
		fmt.Fprintf(os.Stderr, "larik desktop: save task board: %v\n", err)
	}
}

// boardBackupPath is the previous validated snapshot. Recovery is explicit:
// a stale snapshot may refer to agents or branches that have since moved on.
func boardBackupPath(path string) string {
	return strings.TrimSuffix(path, ".json") + ".last_good.json"
}

func decodeBoard(data []byte, b *Board) error {
	if trimmed := strings.TrimSpace(string(data)); !strings.HasPrefix(trimmed, "{") {
		return errors.New("expected a task board JSON object")
	}
	return json.Unmarshal(data, b)
}

// saveLocked retains the last validated snapshot before atomically installing
// the new one. On failed loads no writable board is returned at all.
func (b *Board) saveLocked() error {
	if b.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o700); err != nil {
		return err
	}
	backup := b.persisted
	if len(backup) == 0 {
		backup = data
	}
	if err := writeBoardFile(boardBackupPath(b.path), backup); err != nil {
		return fmt.Errorf("save task board backup: %w", err)
	}
	if err := writeBoardFile(b.path, data); err != nil {
		return err
	}
	b.persisted = slices.Clone(data)
	return nil
}

func writeBoardFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".board-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (t *Task) logf(now time.Time, format string, args ...any) {
	line := now.Format("Jan 2 15:04") + "  " + fmt.Sprintf(format, args...)
	t.Log = append(t.Log, line)
	if len(t.Log) > maxLog {
		t.Log = t.Log[len(t.Log)-maxLog:]
	}
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Done marks a task finished by its agent: it waits for review.
func (b *Board) Done(id int, summary string) (Task, error) {
	return b.update(id, func(t *Task, now time.Time) error {
		if t.State != Running && t.State != NeedsYou {
			return fmt.Errorf("task %d is %s, not running", id, t.State)
		}
		t.Note = clip(summary, maxNote)
		t.logf(now, "reported done")
		if t.SID != "" {
			// The dispatcher ends it, as it ends a task whose agent exits.
			t.Reported = "done"
			return nil
		}
		t.State, t.Claimed = Review, ""
		return nil
	})
}

// Fail marks a task its agent gave up on. It does not run again by itself.
func (b *Board) Fail(id int, reason string) (Task, error) {
	return b.update(id, func(t *Task, now time.Time) error {
		if t.State != Running && t.State != NeedsYou {
			return fmt.Errorf("task %d is %s, not running", id, t.State)
		}
		t.Note = clip(reason, maxNote)
		t.logf(now, "reported failed: %s", clip(reason, 120))
		if t.SID != "" {
			t.Reported = "failed"
			return nil
		}
		t.State, t.Claimed = Failed, ""
		return nil
	})
}

// Approve accepts a task in review.
func (b *Board) Approve(id int, note string) (Task, error) {
	return b.update(id, func(t *Task, now time.Time) error {
		if t.State != Review {
			return fmt.Errorf("task %d is %s, not in review", id, t.State)
		}
		t.State = Done
		if note = clip(note, maxNote); note != "" {
			t.Note = note
		}
		t.logf(now, "approved")
		return nil
	})
}

// Reopen sends a task in review back to its role with notes. After rounds
// times it waits for the user instead, so two agents can't pass it back and
// forth all night.
func (b *Board) Reopen(id int, notes string, rounds int) (Task, error) {
	return b.update(id, func(t *Task, now time.Time) error {
		if t.State != Review && t.State != Done {
			return fmt.Errorf("task %d is %s, not in review", id, t.State)
		}
		notes = clip(notes, maxNote)
		if notes == "" {
			return errors.New("say what to change")
		}
		feedback := fmt.Sprintf("\n\nReview notes, round %d:\n%s", t.Rounds+1, notes)
		if len(t.Instructions)+len(feedback) > maxInstructions {
			return errors.New("review notes would exceed the task's 16 KiB instruction limit; use shorter notes or create a follow-up task")
		}
		t.Rounds++
		t.Instructions += feedback
		t.logf(now, "sent back: %s", clip(notes, 120))
		if rounds > 0 && t.Rounds > rounds {
			t.reset()
			t.State, t.Note = NeedsYou, fmt.Sprintf("review sent it back %d times; retry it to go on", t.Rounds)
			return nil
		}
		t.reset()
		return nil
	})
}

// reset readies a task to run again.
func (t *Task) reset() {
	t.State, t.Note, t.SID, t.Claimed = Open, "", "", ""
	t.Worked, t.Waiting, t.Reported = false, false, ""
}

// Retry puts a task back in the queue with its attempts reset.
func (b *Board) Retry(id int) (Task, error) {
	return b.update(id, func(t *Task, now time.Time) error {
		if t.State == Running || t.State == Starting || t.State == Open {
			return fmt.Errorf("task %d is %s", id, t.State)
		}
		t.reset()
		t.Attempts = 0
		t.logf(now, "queued again")
		return nil
	})
}

// Cancel stops a task. It returns the session to end, if any.
func (b *Board) Cancel(id int) (Task, error) {
	return b.update(id, func(t *Task, now time.Time) error {
		if t.State.Finished() {
			return fmt.Errorf("task %d is already %s", id, t.State)
		}
		if t.State == Starting {
			return fmt.Errorf("task %d is starting; try again in a moment", id)
		}
		t.State = Canceled
		t.logf(now, "canceled")
		return nil
	})
}

// holder is the task other than except that holds repo: one at work in
// it, or one whose branch is still checked out there.
func (b *Board) holder(repo string, except int) *Task {
	for _, o := range b.Tasks {
		if o.ID != except && o.Repo == repo && o.holds() {
			return o
		}
	}
	return nil
}

// holds tells that a task holds its repository.
func (t *Task) holds() bool {
	return t.Repo != "" && (t.State.Active() || t.Prev != "" && !t.Settled)
}

// Remove takes finished tasks off the board: those given, or with none,
// every done and canceled one.
func (b *Board) Remove(ids ...int) []Task {
	b.mu.Lock()
	defer b.mu.Unlock()
	var removed []Task
	b.Tasks = slices.DeleteFunc(b.Tasks, func(t *Task) bool {
		var hit bool
		if len(ids) == 0 {
			hit = (t.State == Done || t.State == Canceled) && !t.holds()
		} else {
			hit = slices.Contains(ids, t.ID) && !t.State.Active() && t.State != Open && !t.holds()
		}
		if hit {
			removed = append(removed, *t)
		}
		return hit
	})
	if len(removed) > 0 {
		b.dirty()
	}
	return removed
}

// Counts is how many tasks are in each state.
func (b *Board) Counts() map[State]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[State]int{}
	for _, t := range b.Tasks {
		out[t.State]++
	}
	return out
}
