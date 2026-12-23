package team

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Status is one program's OSC 7501 record in a session.
type Status struct {
	ID, App, State, Kind, Msg string
	Updated                   time.Time
}

// Session is what the dispatcher sees of a worker's session.
type Session struct {
	ID       string
	Exited   bool
	ExitCode int
	Status   []Status
}

// RunRecord is the ID of the record the worker's wrapper reports: working
// when the command starts, done or error when it ends.
const RunRecord = "run"

// WorkerSpec is a worker to start: a command line in a folder, with the
// task in its environment.
type WorkerSpec struct {
	TaskID int
	Dir    string
	Run    string
	Env    []string
}

// Runner starts and watches the sessions workers run in.
type Runner interface {
	Start(WorkerSpec) (sid string, err error)
	Sessions() ([]Session, error)
	Kill(sid string) error
}

// Options are what a Dispatcher works with.
type Options struct {
	Board *Board
	// Config is the team for a folder: a project's own, or the global one.
	// "" asks for the global one.
	Config func(dir string) Config
	// ConfigScope identifies directories sharing one project team. Empty means
	// the global team. It must agree with Config; nil uses the global scope.
	ConfigScope func(dir string) string
	// Control is the command line agents use for the board, as
	// `larik desktop control --agent team`.
	Control string
	// OnChange is called, on the dispatcher's goroutine, when the board
	// changed.
	OnChange func()
	Now      func() time.Time
}

// Dispatcher runs the board: it starts open tasks when workers are free,
// follows the sessions of those running, and ends them.
type Dispatcher struct {
	opts   Options
	runner atomic.Pointer[runnerBox]
	tickMu sync.Mutex
	poke   chan struct{}
	seen   uint64
	queue  atomic.Pointer[queueSnapshot]
	// finished are the sessions of tasks that ended, oldest first, still
	// open to be read until there are too many. listed tells that they
	// were checked against the server's sessions: those of a board from
	// before a restart may be gone.
	finMu    sync.Mutex
	finished []string
	listed   bool
}

type runnerBox struct{ Runner }

// NewDispatcher makes a dispatcher of a board.
func NewDispatcher(o Options) *Dispatcher {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Config == nil {
		o.Config = func(string) Config { return DefaultConfig() }
	}
	if o.OnChange == nil {
		o.OnChange = func() {}
	}
	if o.ConfigScope == nil {
		o.ConfigScope = func(string) string { return "" }
	}
	o.Board.now = o.Now
	d := &Dispatcher{opts: o, poke: make(chan struct{}, 1)}
	// The sessions of tasks that ended before a restart are still there.
	d.finMu.Lock()
	defer d.finMu.Unlock()
	for _, t := range o.Board.Snapshot() {
		if t.SID != "" && !t.State.Active() {
			d.finished = append(d.finished, t.SID)
		}
	}
	return d
}

// SetRunner gives the dispatcher the session server to start workers on,
// as when Desktop (re)connects to it.
func (d *Dispatcher) SetRunner(r Runner) {
	if r == nil {
		d.runner.Store(nil)
		d.Poke()
		return
	}
	d.runner.Store(&runnerBox{r})
	d.Poke()
}

func (d *Dispatcher) getRunner() Runner {
	if b := d.runner.Load(); b != nil {
		return b.Runner
	}
	return nil
}

// Board is the dispatcher's board.
func (d *Dispatcher) Board() *Board { return d.opts.Board }

// Config is the global team.
func (d *Dispatcher) Config() Config { return d.opts.Config("").Normalized() }

// Poke asks for a tick soon.
func (d *Dispatcher) Poke() {
	select {
	case d.poke <- struct{}{}:
	default:
	}
}

// Run ticks every interval, and when poked, until stop closes.
func (d *Dispatcher) Run(interval time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		d.Tick()
		select {
		case <-stop:
			return
		case <-t.C:
		case <-d.poke:
		}
	}
}

// Owns tells that sid is the session of a task, so the window leaves it to
// the board rather than giving it a tab of its own.
func (d *Dispatcher) Owns(sid string) bool {
	if sid == "" {
		return false
	}
	for _, t := range d.opts.Board.Snapshot() {
		if t.SID == sid {
			return true
		}
	}
	return false
}

// Busy tells that the board has work to do or doing: Desktop then keeps
// the computer awake.
func (d *Dispatcher) Busy() bool {
	paused := d.Config().Paused
	for _, t := range d.opts.Board.Snapshot() {
		switch t.State {
		case Starting, Running:
			return true
		case Open:
			if !paused {
				return true
			}
		}
	}
	return false
}

// Tick does one round: it follows running tasks, settles the repositories
// of those that ended, starts what it can, and closes old sessions.
func (d *Dispatcher) Tick() {
	d.tickMu.Lock()
	defer d.tickMu.Unlock()
	r := d.getRunner()
	if r != nil {
		if sessions, err := r.Sessions(); err == nil {
			d.follow(r, sessions)
			d.forgetGone(sessions)
		}
	}
	d.settle()
	d.opts.Board.prune()
	roots := map[string]string{}
	if r != nil {
		d.startOpen(r, roots)
		d.trim(r)
	}
	queueChanged := d.refreshQueue(roots)
	if v := d.opts.Board.Version(); v != d.seen || queueChanged {
		d.seen = v
		d.opts.OnChange()
	}
}

// follow looks at each running task's session and moves the task on.
func (d *Dispatcher) follow(r Runner, sessions []Session) {
	by := make(map[string]Session, len(sessions))
	for _, s := range sessions {
		by[s.ID] = s
	}
	now := d.opts.Now()
	for _, t := range d.opts.Board.Snapshot() {
		if t.State != Running && !(t.State == NeedsYou && t.Waiting) {
			continue
		}
		cfg := d.opts.Config(t.Dir).Normalized()
		timeout := time.Duration(cfg.TimeoutMinutes) * time.Minute
		if t.SID == "" {
			// A task an agent claimed: only its time is watched.
			if t.State == Running && t.Claimed != "" && now.Sub(t.Started) > timeout {
				d.ended(t, false, fmt.Sprintf("timed out after %d minutes", cfg.TimeoutMinutes), cfg)
			}
			continue
		}
		s, ok := by[t.SID]
		switch v := judge(t, s, ok); v.kind {
		case verdictEnded:
			d.ended(t, v.ok, v.msg, cfg)
		case verdictBlocked:
			if !t.Waiting || t.Note != v.msg {
				d.update(t, func(t *Task, now time.Time) {
					t.State, t.Waiting, t.Note = NeedsYou, true, v.msg
					t.logf(now, "waiting for you: %s", v.msg)
				})
			}
		case verdictRunning:
			if t.State == NeedsYou && t.Waiting || v.worked && !t.Worked {
				d.update(t, func(t *Task, now time.Time) {
					if t.Waiting {
						t.State, t.Waiting, t.Note = Running, false, ""
						t.logf(now, "working again")
					}
					t.Worked = t.Worked || v.worked
				})
				continue
			}
			if t.State == Running && now.Sub(t.Started) > timeout {
				_ = r.Kill(t.SID)
				d.ended(t, false, fmt.Sprintf("timed out after %d minutes", cfg.TimeoutMinutes), cfg)
			}
		}
	}
}

type verdictKind int

const (
	verdictRunning verdictKind = iota
	verdictBlocked
	verdictEnded
)

type verdict struct {
	kind   verdictKind
	ok     bool
	msg    string
	worked bool
}

// judge tells what a task's session says of it: still at work, waiting on
// the user, or over, and how.
func judge(t Task, s Session, ok bool) verdict {
	switch t.Reported {
	case "done":
		return verdict{kind: verdictEnded, ok: true, msg: t.Note}
	case "failed":
		return verdict{kind: verdictEnded, msg: t.Note}
	}
	if !ok {
		return verdict{kind: verdictEnded, msg: "its session is gone"}
	}
	var agentDone, agentWorking, worked bool
	var blocked string
	for _, rec := range s.Status {
		if rec.ID == RunRecord {
			switch rec.State {
			case "done":
				return verdict{kind: verdictEnded, ok: true, msg: "the agent exited"}
			case "error":
				return verdict{kind: verdictEnded, msg: "the agent exited: " + strings.TrimSpace(rec.Msg)}
			}
			continue
		}
		if rec.Updated.Before(t.Started) {
			continue // left over from before the task
		}
		switch rec.State {
		case "blocked":
			what := rec.Kind
			if what == "" {
				what = "input"
			}
			blocked = rec.App + " needs " + what
			if msg := strings.TrimSpace(rec.Msg); msg != "" {
				blocked += ": " + clip(msg, 160)
			}
			blocked = strings.TrimSpace(blocked)
		case "working":
			agentWorking, worked = true, true
		case "done":
			agentDone = true
		}
	}
	switch {
	case s.Exited:
		return verdict{kind: verdictEnded, msg: "its session ended (exit code " + strconv.Itoa(s.ExitCode) + ")"}
	case blocked != "":
		return verdict{kind: verdictBlocked, msg: blocked}
	case agentWorking:
		return verdict{kind: verdictRunning, worked: true}
	case agentDone && t.Worked:
		// An agent that stays open after its turn, as an interactive one
		// does: its finished turn ends the task.
		return verdict{kind: verdictEnded, ok: true, msg: "the agent finished its turn"}
	}
	return verdict{kind: verdictRunning, worked: worked}
}

// update changes a task if it is still as t was: in the same state, with
// the same session, asking the same work of the same role in the same
// folder. A queued task edited after t was read is stale, so a plan made
// from t never starts it with an old title, role or folder.
func (d *Dispatcher) update(t Task, fn func(*Task, time.Time)) bool {
	_, err := d.opts.Board.update(t.ID, func(cur *Task, now time.Time) error {
		if cur.State != t.State || cur.SID != t.SID || !sameWork(cur, t) {
			return errStale
		}
		fn(cur, now)
		return nil
	})
	return err == nil
}

var errStale = errors.New("the task changed meanwhile")

// sameWork tells that cur still asks what t did: the fields an edit of a
// queued task changes.
func sameWork(cur *Task, t Task) bool {
	return cur.Title == t.Title && cur.Instructions == t.Instructions && cur.Role == t.Role && cur.Dir == t.Dir
}

// ended moves on a task whose run is over. A task on a branch waits for
// review, and the team's reviewer is given it; one without, as a plan,
// is done. A failed one runs again until it is out of attempts.
func (d *Dispatcher) ended(t Task, ok bool, msg string, cfg Config) {
	var review *NewTask
	changed := d.update(t, func(cur *Task, now time.Time) {
		cur.Waiting, cur.Reported, cur.Claimed = false, "", ""
		if !ok {
			cur.Attempts++
			if t.Reported != "failed" && cur.Attempts < cfg.Attempts {
				cur.State, cur.Note = Open, msg
				cur.logf(now, "failed (%s); running it again, attempt %d of %d", msg, cur.Attempts+1, cfg.Attempts)
			} else {
				cur.State, cur.Note = Failed, msg
				cur.logf(now, "failed: %s", msg)
			}
			return
		}
		if msg != "" && cur.Note == "" {
			cur.Note = msg
		}
		if cur.ReviewOf != 0 || cur.Branch == "" {
			cur.State = Done
			cur.logf(now, "finished: %s", msg)
			return
		}
		cur.State = Review
		cur.logf(now, "finished, waiting for review: %s", msg)
		if reviewer, has := cfg.Reviewer(); has && reviewer.Handle != cur.Role {
			review = &NewTask{Title: "Review #" + strconv.Itoa(cur.ID) + ": " + cur.Title, Role: reviewer.Handle,
				Dir: cur.Dir, ReviewOf: cur.ID, Workspace: cur.Workspace, Branch: cur.Branch, Base: cur.Base, Repo: cur.Repo,
				Instructions: "Review the work of task #" + strconv.Itoa(cur.ID) + " (@" + cur.Role + ").\n\nThe task was:\n" + cur.Instructions}
		}
	})
	if !changed {
		return
	}
	if t.SID != "" {
		d.finMu.Lock()
		d.finished = append(d.finished, t.SID)
		d.finMu.Unlock()
	}
	if review != nil && !d.reviewPending(review.ReviewOf) {
		_, _ = d.opts.Board.Add(cfg, *review)
	}
}

// reviewPending tells that task id already has a review not yet over.
func (d *Dispatcher) reviewPending(id int) bool {
	for _, t := range d.opts.Board.Snapshot() {
		if t.ReviewOf == id && !t.State.Finished() && t.State != Review {
			return true
		}
	}
	return false
}

// settle returns each repository a task left to the branch it was on, and
// keeps the task's summary. A repository the task left changes in stays
// as it is, and held, until the user commits or discards them.
func (d *Dispatcher) settle() {
	for _, t := range d.opts.Board.Snapshot() {
		if t.State.Active() || t.State == Open || t.Prev == "" || t.Settled || t.Repo == "" {
			continue
		}
		var summary, note string
		settled := false
		if t.ReviewOf == 0 {
			summary = branchSummary(t.Repo, t.Base, t.Branch)
		}
		switch cur := currentBranch(t.Repo); {
		case cur != t.Branch:
			settled = true // the user moved on from it
		default:
			back, err := restoreBranch(t.Repo, t.Prev)
			switch {
			case back:
				settled = true
			case err != nil:
				note = "could not switch back to " + t.Prev + ": " + err.Error()
			default:
				note = "left changes that are not committed on " + t.Branch + "; commit or discard them to free the repository"
			}
		}
		_, _ = d.opts.Board.update(t.ID, func(cur *Task, now time.Time) error {
			if cur.State.Active() || cur.State == Open || cur.Settled || cur.Prev != t.Prev {
				return errStale
			}
			if summary != "" {
				cur.Summary = summary
			}
			if settled {
				cur.Settled = true
				if strings.HasPrefix(cur.Note, "left changes") || strings.HasPrefix(cur.Note, "could not switch back") {
					cur.Note = ""
				}
				cur.logf(now, "repository back on %s", cur.Prev)
				return nil
			}
			if cur.Note == note {
				return errStale // nothing new to save
			}
			cur.Note = note
			cur.logf(now, "%s", note)
			return nil
		})
	}
}

// startOpen starts open tasks while workers are free, oldest first, one at
// a time in each repository.
func (d *Dispatcher) startOpen(r Runner, roots map[string]string) {
	global := d.Config()
	tasks := d.opts.Board.Snapshot()
	counts := d.workerCounts(tasks)
	for _, t := range tasks {
		if t.State != Open {
			continue
		}
		plan := d.admission(t, counts, global, roots, true)
		if plan.reason.Code == "missing-role" {
			d.update(t, func(cur *Task, now time.Time) {
				cur.State, cur.Note = NeedsYou, plan.reason.Message
				cur.logf(now, "%s", cur.Note)
			})
			continue
		}
		if plan.reason.Code != "ready" {
			continue
		}
		if !d.update(t, func(cur *Task, now time.Time) {
			cur.State, cur.Repo, cur.SID = Starting, plan.repo, ""
			cur.Worked, cur.Waiting, cur.Reported, cur.Claimed = false, false, "", ""
		}) {
			continue
		}
		t.State, t.Repo, t.SID = Starting, plan.repo, ""
		counts.add(plan.scope, plan.role.Handle)
		d.start(r, plan.cfg, plan.role, t)
	}
}

// start makes a task's branch and starts its agent. A task in a repository
// with work not committed waits for the user instead.
func (d *Dispatcher) start(r Runner, cfg Config, role Role, t Task) {
	branch, base, prev := t.Branch, t.Base, ""
	onBranch := t.Repo != "" && (role.Branch && t.ReviewOf == 0 || t.ReviewOf != 0 && t.Branch != "")
	if t.Repo != "" && !onBranch {
		dirty, err := repoDirty(t.Repo)
		if err != nil {
			d.startFailed(t, cfg, "could not check repository: "+err.Error())
			return
		}
		if dirty {
			d.waitForClean(t)
			return
		}
	}
	if onBranch {
		if branch == "" {
			branch = BranchName(t.ID, t.Title)
		}
		if base == "" {
			base = defaultBranch(t.Repo)
		}
		var err error
		if t.Prev != "" && !t.Settled && currentBranch(t.Repo) == branch {
			// A run again of a task whose branch is still out, with what
			// the last run left: go on from there.
			prev = t.Prev
		} else {
			prev, err = prepareBranch(t.Repo, branch, base)
		}
		if errors.Is(err, errDirty) {
			d.waitForClean(t)
			return
		}
		if err != nil {
			d.startFailed(t, cfg, "could not check out "+branch+": "+err.Error())
			return
		}
	}
	t.Branch, t.Base = branch, base
	prompt := Prompt(cfg, role, t, d.opts.Control)
	run, agentEnv := role.Launch()
	env := []string{
		"LARIK_TASK_ID=" + strconv.Itoa(t.ID),
		"LARIK_TASK_ROLE=" + role.Handle,
		"LARIK_TASK_TITLE=" + t.Title,
		"LARIK_TASK_BRANCH=" + branch,
		"LARIK_TASK_WORKSPACE=" + strconv.Itoa(t.Workspace),
		"LARIK_TASK_PROMPT=" + prompt,
	}
	env = append(env, agentEnv...)
	sid, err := r.Start(WorkerSpec{TaskID: t.ID, Dir: t.Dir, Run: run, Env: env})
	if err != nil {
		if prev != "" {
			_, _ = restoreBranch(t.Repo, prev)
		}
		d.startFailed(t, cfg, "could not start the agent: "+err.Error())
		return
	}
	started := d.update(t, func(cur *Task, now time.Time) {
		cur.State, cur.SID, cur.Started = Running, sid, now
		cur.Branch, cur.Base, cur.Prev, cur.Settled = branch, base, prev, prev == ""
		cur.Worked, cur.Waiting, cur.Reported, cur.Note = false, false, "", ""
		if branch != "" && onBranch {
			cur.logf(now, "started by @%s on %s", role.Handle, branch)
		} else {
			cur.logf(now, "started by @%s", role.Handle)
		}
	})
	if !started {
		// Canceled or unable to persist the worker's session. Never leave
		// an untracked agent running; the durable Starting reservation keeps
		// the repository held until storage is repaired and Desktop restarts.
		_ = r.Kill(sid)
		if prev != "" && currentBranch(t.Repo) == branch {
			_, _ = restoreBranch(t.Repo, prev)
		}
	}
}

func (d *Dispatcher) startFailed(t Task, cfg Config, msg string) {
	d.update(t, func(cur *Task, now time.Time) {
		cur.Attempts++
		cur.Note = msg
		if cur.Attempts < cfg.Attempts {
			cur.State = Open
		} else {
			cur.State = Failed
		}
		cur.logf(now, "%s", msg)
	})
}

// trim closes the sessions of ended tasks beyond the newest few, so a long
// night of work doesn't leave hundreds of shells open.
func (d *Dispatcher) trim(r Runner) {
	keep := max(d.Config().Workers*2, 6)
	live := map[string]bool{}
	for _, t := range d.opts.Board.Snapshot() {
		if t.SID != "" && t.State.Active() {
			live[t.SID] = true
		}
	}
	d.finMu.Lock()
	d.finished = slices.DeleteFunc(d.finished, func(sid string) bool { return live[sid] })
	var old []string
	for len(d.finished) > keep {
		old = append(old, d.finished[0])
		d.finished = d.finished[1:]
	}
	d.finMu.Unlock()
	for _, sid := range old {
		_ = r.Kill(sid)
	}
}

// forgetGone drops the finished sessions the server no longer has, as
// after a restart of the computer or of the server, so the board doesn't
// offer to show a terminal that is not there.
func (d *Dispatcher) forgetGone(sessions []Session) {
	have := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		have[s.ID] = true
	}
	d.finMu.Lock()
	defer d.finMu.Unlock()
	d.finished = slices.DeleteFunc(d.finished, func(sid string) bool { return !have[sid] })
	d.listed = true
}

// Live tells that a task's session is still open to show: the task is at
// work, or ended recently enough that its terminal was kept, and the
// server still has it.
func (d *Dispatcher) Live(t Task) bool {
	if t.SID == "" {
		return false
	}
	if t.State.Active() {
		return true
	}
	d.finMu.Lock()
	defer d.finMu.Unlock()
	return d.listed && slices.Contains(d.finished, t.SID)
}

// dropQueuedReviews cancels the reviews of task id not yet started: the
// task was decided, or sent back, without them.
func (d *Dispatcher) dropQueuedReviews(id int) {
	for _, t := range d.opts.Board.Snapshot() {
		if t.ReviewOf == id && t.State == Open {
			_, _ = d.opts.Board.Cancel(t.ID)
		}
	}
}

// Cancel stops a task and ends its agent.
func (d *Dispatcher) Cancel(id int) (Task, error) {
	t, err := d.opts.Board.Cancel(id)
	if err == nil && t.SID != "" {
		if r := d.getRunner(); r != nil {
			_ = r.Kill(t.SID)
		}
	}
	d.Poke()
	return t, err
}

// Remove takes tasks off the board and ends their sessions.
func (d *Dispatcher) Remove(ids ...int) []Task {
	removed := d.opts.Board.Remove(ids...)
	if r := d.getRunner(); r != nil {
		for _, t := range removed {
			if t.SID != "" {
				_ = r.Kill(t.SID)
			}
		}
	}
	d.Poke()
	return removed
}

// DeleteWorkspace deletes a workspace and ends the agents of its tasks. It
// waits for a tick to finish, so no task of it is caught starting.
func (d *Dispatcher) DeleteWorkspace(id int) error {
	d.tickMu.Lock()
	sids, err := d.opts.Board.deleteWorkspace(id)
	d.tickMu.Unlock()
	if r := d.getRunner(); r != nil {
		for _, sid := range sids {
			_ = r.Kill(sid)
		}
	}
	d.Poke()
	return err
}

// Add puts a task on the board for a role of the team of its folder.
func (d *Dispatcher) Add(n NewTask) (Task, error) {
	t, err := d.opts.Board.Add(d.opts.Config(n.Dir), n)
	d.Poke()
	return t, err
}

// Edit changes a queued task's title, instructions, role or folder; the
// role must be one of the team of its (new) folder. The next tick plans
// it afresh.
func (d *Dispatcher) Edit(id int, e TaskEdit) (Task, error) {
	t, err := d.opts.Board.Edit(d.opts.Config(e.Dir), id, e)
	d.Poke()
	return t, err
}

// Do applies one of the board's actions to a task: done, fail, approve,
// reopen, retry or cancel.
func (d *Dispatcher) Do(id int, action, text string) (Task, error) {
	var t Task
	var err error
	switch action {
	case "done":
		t, err = d.opts.Board.Done(id, text)
	case "fail":
		t, err = d.opts.Board.Fail(id, text)
	case "approve":
		if t, err = d.opts.Board.Approve(id, text); err == nil {
			d.dropQueuedReviews(id)
		}
	case "reopen":
		cur, ok := d.opts.Board.Get(id)
		if !ok {
			return Task{}, fmt.Errorf("no task %d", id)
		}
		if t, err = d.opts.Board.Reopen(id, text, d.opts.Config(cur.Dir).Normalized().Rounds); err == nil {
			d.dropQueuedReviews(id)
		}
	case "retry":
		cur, ok := d.opts.Board.Get(id)
		if !ok {
			return Task{}, fmt.Errorf("no task %d", id)
		}
		// An agent still waiting on a prompt is replaced, not left behind.
		if t, err = d.opts.Board.Retry(id); err == nil && cur.SID != "" && cur.State.Active() {
			if r := d.getRunner(); r != nil {
				_ = r.Kill(cur.SID)
			}
		}
	case "cancel":
		return d.Cancel(id)
	default:
		return Task{}, fmt.Errorf("unknown task action %q", action)
	}
	d.Poke()
	return t, err
}

// occupiesWorker differs from Active: a repository blocked before startup holds
// the repository but no worker; an agent waiting for input still holds both.
func (t Task) occupiesWorker() bool {
	return t.State == Starting || t.State == Running || (t.State == NeedsYou && t.Waiting && t.SID != "")
}

type roleScope struct{ scope, role string }
type workerCounts struct {
	total    int
	projects map[string]int
	roles    map[roleScope]int
}

func (d *Dispatcher) workerCounts(tasks []Task) *workerCounts {
	c := &workerCounts{projects: map[string]int{}, roles: map[roleScope]int{}}
	for _, t := range tasks {
		if t.occupiesWorker() {
			c.add(d.opts.ConfigScope(t.Dir), t.Role)
		}
	}
	return c
}

func (c *workerCounts) add(scope, role string) {
	c.total++
	c.projects[scope]++
	c.roles[roleScope{scope, role}]++
}

func (d *Dispatcher) waitForClean(t Task) {
	d.update(t, func(cur *Task, now time.Time) {
		cur.State, cur.Note = NeedsYou, errDirty.Error()
		cur.logf(now, "not started: %s", cur.Note)
	})
}

// Claim admits an external worker through the same repository and capacity
// checks as automatic dispatch. It does not switch branches or start a session.
func (d *Dispatcher) Claim(handle, agent string) (Task, bool) {
	d.tickMu.Lock()
	defer d.tickMu.Unlock()
	handle = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(handle)), "@")
	if strings.TrimSpace(agent) == "" {
		return Task{}, false
	}
	global := d.Config()
	tasks := d.opts.Board.Snapshot()
	counts := d.workerCounts(tasks)
	roots := map[string]string{}
	for _, t := range tasks {
		if t.State != Open || t.Role != handle {
			continue
		}
		plan := d.admission(t, counts, global, roots, false)
		if plan.reason.Code != "ready" {
			continue
		}
		repo := plan.repo
		if repo != "" {
			dirty, err := repoDirty(repo)
			if err != nil {
				continue
			}
			if dirty {
				d.waitForClean(t)
				continue
			}
		}
		claimed, err := d.opts.Board.update(t.ID, func(cur *Task, now time.Time) error {
			if cur.State != Open || cur.SID != t.SID || !sameWork(cur, t) {
				return errStale
			}
			if repo != "" && d.opts.Board.holder(repo, t.ID) != nil {
				return errStale
			}
			cur.Repo, cur.State, cur.Claimed, cur.SID = repo, Running, agent, ""
			cur.Started = now
			cur.Waiting, cur.Worked, cur.Reported, cur.Note = false, false, "", ""
			cur.logf(now, "claimed by %s", agent)
			return nil
		})
		if err == nil {
			d.Poke()
			return claimed, true
		}
	}
	return Task{}, false
}
