package team

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRunner is a session server in memory.
type fakeRunner struct {
	mu       sync.Mutex
	n        int
	sessions map[string]*Session
	specs    map[string]WorkerSpec
	killed   []string
	fail     error
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{sessions: map[string]*Session{}, specs: map[string]WorkerSpec{}}
}

func (f *fakeRunner) Start(w WorkerSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", f.fail
	}
	f.n++
	sid := "s" + string(rune('0'+f.n))
	f.sessions[sid] = &Session{ID: sid, Status: []Status{{ID: RunRecord, State: "working"}}}
	f.specs[sid] = w
	return sid, nil
}

func (f *fakeRunner) Sessions() ([]Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Session
	for _, s := range f.sessions {
		c := *s
		c.Status = append([]Status(nil), s.Status...)
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeRunner) Kill(sid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.killed = append(f.killed, sid)
	delete(f.sessions, sid)
	return nil
}

func (f *fakeRunner) report(sid string, st Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[sid]
	for i, r := range s.Status {
		if r.ID == st.ID {
			s.Status[i] = st
			return
		}
	}
	s.Status = append(s.Status, st)
}

func (f *fakeRunner) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}

// clock is a time that moves only when told.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepo makes a git repository on main with one commit.
func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	dir, _ = filepath.EvalSymlinks(dir)
	run(t, dir, "git", "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "README"), []byte("hello\n"), 0o644)
	run(t, dir, "git", "add", ".")
	run(t, dir, "git", "commit", "-q", "-m", "first")
	return dir
}

type rig struct {
	d   *Dispatcher
	r   *fakeRunner
	b   *Board
	clk *clock
	cfg Config
}

func newRig(t *testing.T, mutate func(*Config)) *rig {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Workers = 3
	if mutate != nil {
		mutate(&cfg)
	}
	b, err := OpenBoard(filepath.Join(t.TempDir(), "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)}
	rg := &rig{r: newFakeRunner(), b: b, clk: clk, cfg: cfg}
	rg.d = NewDispatcher(Options{Board: b, Config: func(string) Config { return rg.cfg }, Control: "larik desktop control --agent team", Now: clk.now})
	rg.d.SetRunner(rg.r)
	return rg
}

func (rg *rig) add(t *testing.T, role, dir, title string) Task {
	t.Helper()
	task, err := rg.d.Add(NewTask{Title: title, Role: role, Dir: dir, Instructions: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func (rg *rig) task(t *testing.T, id int) Task {
	t.Helper()
	task, ok := rg.b.Get(id)
	if !ok {
		t.Fatalf("no task %d", id)
	}
	return task
}

func TestEngineerTaskRunsOnItsBranchThenGoesToReview(t *testing.T) {
	repo := newRepo(t)
	rg := newRig(t, nil)
	task := rg.add(t, "engineer", repo, "Upgrade Go to 1.27")
	rg.d.Tick()

	got := rg.task(t, task.ID)
	if got.State != Running || got.SID == "" {
		t.Fatalf("task = %s %q, want running with a session", got.State, got.SID)
	}
	if want := "larik/task-1-upgrade-go-to-1-27"; got.Branch != want || got.Base != "main" || got.Prev != "main" {
		t.Fatalf("branch %q base %q prev %q", got.Branch, got.Base, got.Prev)
	}
	if cur := run(t, repo, "git", "branch", "--show-current"); cur != got.Branch {
		t.Fatalf("repo is on %q, want the task branch", cur)
	}
	spec := rg.r.specs[got.SID]
	var prompt string
	for _, e := range spec.Env {
		if v, ok := strings.CutPrefix(e, "LARIK_TASK_PROMPT="); ok {
			prompt = v
		}
	}
	for _, want := range []string{"Task #1: Upgrade Go to 1.27", got.Branch, "task 1 done", "@techlead"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompt)
		}
	}

	// The agent commits and exits.
	os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module x\n\ngo 1.27\n"), 0o644)
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-q", "-m", "Upgrade Go")
	rg.r.report(got.SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()

	got = rg.task(t, task.ID)
	if got.State != Review || !got.Settled {
		t.Fatalf("task = %s settled=%v, want review and settled", got.State, got.Settled)
	}
	if !strings.Contains(got.Summary, "Upgrade Go") || !strings.Contains(got.Summary, "1 file changed") {
		t.Errorf("summary = %q", got.Summary)
	}
	// The tech lead got a review task, which runs on the same branch.
	var review Task
	for _, o := range rg.b.Snapshot() {
		if o.ReviewOf == task.ID {
			review = o
		}
	}
	if review.ID == 0 || review.Role != "techlead" {
		t.Fatalf("no review task: %+v", rg.b.Snapshot())
	}
	if review.State != Running || review.Branch != got.Branch {
		t.Fatalf("review = %s on %q", review.State, review.Branch)
	}
	if cur := run(t, repo, "git", "branch", "--show-current"); cur != got.Branch {
		t.Fatalf("review runs with the repo on %q", cur)
	}
	if _, err := rg.d.Do(task.ID, "approve", "looks good"); err != nil {
		t.Fatal(err)
	}
	rg.r.report(review.SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()
	if got := rg.task(t, task.ID); got.State != Done {
		t.Fatalf("approved task = %s", got.State)
	}
	if got := rg.task(t, review.ID); got.State != Done || !got.Settled {
		t.Fatalf("review task = %s settled=%v", got.State, got.Settled)
	}
	if cur := run(t, repo, "git", "branch", "--show-current"); cur != "main" {
		t.Fatalf("repo is on %q after review, want main", cur)
	}
}

func TestDirtyRepositoryWaitsForTheUser(t *testing.T) {
	repo := newRepo(t)
	os.WriteFile(filepath.Join(repo, "README"), []byte("my own work\n"), 0o644)
	rg := newRig(t, nil)
	task := rg.add(t, "engineer", repo, "Fix it")
	rg.d.Tick()
	got := rg.task(t, task.ID)
	if got.State != NeedsYou || !strings.Contains(got.Note, "not committed") {
		t.Fatalf("task = %s %q", got.State, got.Note)
	}
	if rg.r.count() != 0 {
		t.Fatal("an agent started in a dirty repository")
	}
	if cur := run(t, repo, "git", "branch", "--show-current"); cur != "main" {
		t.Fatalf("repo moved to %q", cur)
	}
}

func TestOneTaskAtATimeInARepositoryAndWorkersBound(t *testing.T) {
	a, b2, c := newRepo(t), newRepo(t), newRepo(t)
	rg := newRig(t, func(c *Config) { c.Workers = 2 })
	t1 := rg.add(t, "engineer", a, "one")
	t2 := rg.add(t, "engineer", a, "two")
	t3 := rg.add(t, "engineer", b2, "three")
	t4 := rg.add(t, "engineer", c, "four")
	rg.d.Tick()
	states := []State{rg.task(t, t1.ID).State, rg.task(t, t2.ID).State, rg.task(t, t3.ID).State, rg.task(t, t4.ID).State}
	want := []State{Running, Open, Running, Open}
	for i := range want {
		if states[i] != want[i] {
			t.Fatalf("states = %v, want %v", states, want)
		}
	}
	// When the first ends, its repository's next task starts.
	rg.r.report(rg.task(t, t1.ID).SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()
	if s := rg.task(t, t2.ID).State; s != Running {
		t.Fatalf("second task in the repository = %s", s)
	}
}

func TestFailedRunRetriesThenFails(t *testing.T) {
	dir := t.TempDir() // no repository: the task runs without a branch
	rg := newRig(t, func(c *Config) { c.Attempts = 2 })
	task := rg.add(t, "planner", dir, "Plan the upgrade")
	rg.d.Tick()
	first := rg.task(t, task.ID)
	rg.r.report(first.SID, Status{ID: RunRecord, State: "error", Msg: "exit status 1"})
	rg.d.Tick() // fails, then starts again in the same tick
	second := rg.task(t, task.ID)
	if second.State != Running || second.Attempts != 1 || second.SID == first.SID {
		t.Fatalf("after one failure: %s attempts=%d sid=%q", second.State, second.Attempts, second.SID)
	}
	rg.r.report(second.SID, Status{ID: RunRecord, State: "error", Msg: "exit status 2"})
	rg.d.Tick()
	got := rg.task(t, task.ID)
	if got.State != Failed || !strings.Contains(got.Note, "exit status 2") {
		t.Fatalf("after two failures: %s %q", got.State, got.Note)
	}
}

func TestBlockedAgentNeedsYouUntilItWorksAgain(t *testing.T) {
	rg := newRig(t, nil)
	task := rg.add(t, "planner", t.TempDir(), "Plan")
	rg.d.Tick()
	sid := rg.task(t, task.ID).SID
	rg.clk.t = rg.clk.t.Add(time.Second)
	rg.r.report(sid, Status{ID: "claude", App: "Claude Code", State: "blocked", Kind: "permission", Msg: "run npm install?", Updated: rg.clk.t})
	rg.d.Tick()
	got := rg.task(t, task.ID)
	if got.State != NeedsYou || !got.Waiting || !strings.Contains(got.Note, "Claude Code needs permission: run npm install?") {
		t.Fatalf("task = %s waiting=%v %q", got.State, got.Waiting, got.Note)
	}
	rg.r.report(sid, Status{ID: "claude", App: "Claude Code", State: "working", Updated: rg.clk.t})
	rg.d.Tick()
	if got := rg.task(t, task.ID); got.State != Running || got.Waiting || !got.Worked {
		t.Fatalf("task = %s waiting=%v worked=%v", got.State, got.Waiting, got.Worked)
	}
	// An interactive agent that finishes its turn ends the task.
	rg.r.report(sid, Status{ID: "claude", App: "Claude Code", State: "done", Updated: rg.clk.t})
	rg.d.Tick()
	if got := rg.task(t, task.ID); got.State != Done {
		t.Fatalf("planner task after its turn = %s", got.State)
	}
}

func TestReportedDoneEndsTheTask(t *testing.T) {
	rg := newRig(t, nil)
	task := rg.add(t, "planner", t.TempDir(), "Plan")
	rg.d.Tick()
	if _, err := rg.d.Do(task.ID, "done", "added 4 tasks"); err != nil {
		t.Fatal(err)
	}
	rg.d.Tick()
	got := rg.task(t, task.ID)
	if got.State != Done || got.Note != "added 4 tasks" {
		t.Fatalf("task = %s %q", got.State, got.Note)
	}
}

func TestTimeoutEndsTheAgent(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.TimeoutMinutes = 10; c.Attempts = 1 })
	task := rg.add(t, "planner", t.TempDir(), "Plan")
	rg.d.Tick()
	sid := rg.task(t, task.ID).SID
	rg.clk.t = rg.clk.t.Add(11 * time.Minute)
	rg.d.Tick()
	got := rg.task(t, task.ID)
	if got.State != Failed || !strings.Contains(got.Note, "timed out") {
		t.Fatalf("task = %s %q", got.State, got.Note)
	}
	if len(rg.r.killed) == 0 || rg.r.killed[0] != sid {
		t.Fatalf("killed = %v, want %s", rg.r.killed, sid)
	}
}

func TestReviewRoundsAreBounded(t *testing.T) {
	repo := newRepo(t)
	rg := newRig(t, func(c *Config) { c.Rounds = 1 })
	task := rg.add(t, "engineer", repo, "Fix")
	rg.d.Tick()
	rg.r.report(rg.task(t, task.ID).SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()
	if _, err := rg.d.Do(task.ID, "reopen", "add a test"); err != nil {
		t.Fatal(err)
	}
	got := rg.task(t, task.ID)
	if got.State != Open || !strings.Contains(got.Instructions, "add a test") {
		t.Fatalf("after one round: %s", got.State)
	}
	// Let the reviewer's own task finish so the engineer can run again.
	for _, o := range rg.b.Snapshot() {
		if o.ReviewOf == task.ID && o.SID != "" {
			rg.r.report(o.SID, Status{ID: RunRecord, State: "done"})
		}
	}
	rg.d.Tick()
	rg.d.Tick()
	rerun := rg.task(t, task.ID)
	if rerun.State != Running {
		t.Fatalf("reopened task did not run again: %s %q", rerun.State, rerun.Note)
	}
	rg.r.report(rerun.SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()
	if _, err := rg.d.Do(task.ID, "reopen", "still wrong"); err != nil {
		t.Fatal(err)
	}
	if got := rg.task(t, task.ID); got.State != NeedsYou {
		t.Fatalf("after too many rounds: %s", got.State)
	}
}

func TestStartFailureRestoresTheBranch(t *testing.T) {
	repo := newRepo(t)
	rg := newRig(t, func(c *Config) { c.Attempts = 1 })
	rg.r.fail = errors.New("no server")
	task := rg.add(t, "engineer", repo, "Fix")
	rg.d.Tick()
	if got := rg.task(t, task.ID); got.State != Failed {
		t.Fatalf("task = %s", got.State)
	}
	if cur := run(t, repo, "git", "branch", "--show-current"); cur != "main" {
		t.Fatalf("repo left on %q", cur)
	}
}

func TestUncommittedLeftoversHoldTheRepository(t *testing.T) {
	repo := newRepo(t)
	rg := newRig(t, nil)
	task := rg.add(t, "engineer", repo, "Fix")
	next := rg.add(t, "engineer", repo, "Next")
	rg.d.Tick()
	os.WriteFile(filepath.Join(repo, "half"), []byte("x"), 0o644)
	rg.r.report(rg.task(t, task.ID).SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()
	got := rg.task(t, task.ID)
	if got.Settled || !strings.Contains(got.Note, "not committed") {
		t.Fatalf("task settled=%v note=%q", got.Settled, got.Note)
	}
	if s := rg.task(t, next.ID).State; s != Open {
		t.Fatalf("next task in the held repository = %s", s)
	}
	// The user commits the leftovers; the repository is freed.
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-q", "-m", "finish")
	rg.d.Tick()
	if got := rg.task(t, task.ID); !got.Settled {
		t.Fatalf("task not settled after the commit: %q", got.Note)
	}
}

func TestBoardSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	b, _ := OpenBoard(path)
	cfg := DefaultConfig()
	t1, _ := b.Add(cfg, NewTask{Title: "a", Role: "engineer", Dir: "/tmp"})
	b.update(t1.ID, func(t *Task, _ time.Time) error { t.State = Starting; return nil })
	b2, err := OpenBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := b2.Get(t1.ID)
	if got.State != Open {
		t.Fatalf("half-started task after restart = %s", got.State)
	}
	t2, _ := b2.Add(cfg, NewTask{Title: "b", Role: "engineer", Dir: "/tmp"})
	if t2.ID != t1.ID+1 {
		t.Fatalf("ids restart: %d after %d", t2.ID, t1.ID)
	}
}

func TestAddValidates(t *testing.T) {
	b, _ := OpenBoard("")
	cfg := DefaultConfig()
	for _, n := range []NewTask{
		{Title: "", Role: "engineer", Dir: "/tmp"},
		{Title: "x", Role: "nobody", Dir: "/tmp"},
		{Title: "x", Role: "engineer", Dir: "relative"},
	} {
		if _, err := b.Add(cfg, n); err == nil {
			t.Errorf("Add(%+v) succeeded", n)
		}
	}
	if task, err := b.Add(cfg, NewTask{Title: "x", Role: "@Engineer", Dir: "/tmp"}); err != nil || task.Role != "engineer" {
		t.Fatalf("Add with @Engineer: %v %q", err, task.Role)
	}
}

func TestConfigValidationAndProjectFile(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := DefaultConfig()
	bad.Roles = append(bad.Roles, bad.Roles[0])
	if bad.Validate() == nil {
		t.Fatal("duplicate handles passed")
	}
	bad.Roles = []Role{{Name: "X", Handle: "Bad Handle", Command: "x"}}
	if bad.Validate() == nil {
		t.Fatal("bad handle passed")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".larik"), 0o755)
	os.WriteFile(filepath.Join(dir, ProjectFile), []byte(`{"workers": 5, "roles": [{"name": "QA", "handle": "qa", "command": "codex \"$LARIK_TASK_PROMPT\""}]}`), 0o644)
	sub := filepath.Join(dir, "a", "b")
	os.MkdirAll(sub, 0o755)
	path := FindProjectFile(sub)
	if path == "" {
		t.Fatal("project file not found from a subfolder")
	}
	c, err := ReadProjectFile(path, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if c.Workers != 5 || len(c.Roles) != 1 || c.Roles[0].Handle != "qa" {
		t.Fatalf("project team = %+v", c)
	}
}

func TestBranchName(t *testing.T) {
	for title, want := range map[string]string{
		"Upgrade React to v19!":  "larik/task-7-upgrade-react-to-v19",
		"***":                    "larik/task-7",
		"Ünïcode   and  spaces ": "larik/task-7-n-code-and-spaces",
	} {
		if got := BranchName(7, title); got != want {
			t.Errorf("BranchName(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestRetryReplacesAWaitingAgent(t *testing.T) {
	rg := newRig(t, nil)
	task := rg.add(t, "planner", t.TempDir(), "Plan")
	rg.d.Tick()
	sid := rg.task(t, task.ID).SID
	rg.clk.t = rg.clk.t.Add(time.Second)
	rg.r.report(sid, Status{ID: "claude", App: "Claude Code", State: "blocked", Kind: "question", Updated: rg.clk.t})
	rg.d.Tick()
	if s := rg.task(t, task.ID).State; s != NeedsYou {
		t.Fatalf("task = %s", s)
	}
	if _, err := rg.d.Do(task.ID, "retry", ""); err != nil {
		t.Fatal(err)
	}
	if len(rg.r.killed) != 1 || rg.r.killed[0] != sid {
		t.Fatalf("killed = %v, want the waiting agent %s", rg.r.killed, sid)
	}
	rg.d.Tick()
	if got := rg.task(t, task.ID); got.State != Running || got.SID == sid {
		t.Fatalf("retried task = %s on %q", got.State, got.SID)
	}
}

func TestDecidingATaskDropsItsQueuedReview(t *testing.T) {
	repo := newRepo(t)
	rg := newRig(t, func(c *Config) { c.Workers = 1 })
	task := rg.add(t, "engineer", repo, "Fix")
	rg.d.Tick()
	rg.r.report(rg.task(t, task.ID).SID, Status{ID: RunRecord, State: "done"})
	// Another task takes the only worker, so the review stays queued.
	other := rg.add(t, "planner", t.TempDir(), "Busy")
	rg.d.Tick()
	var review Task
	for _, o := range rg.b.Snapshot() {
		if o.ReviewOf == task.ID {
			review = o
		}
	}
	if review.ID == 0 || review.State != Open || rg.task(t, other.ID).State != Running {
		t.Fatalf("review %+v, other %s", review.State, rg.task(t, other.ID).State)
	}
	if !rg.d.Live(rg.task(t, task.ID)) {
		t.Fatal("the finished task's terminal is not live")
	}
	if _, err := rg.d.Do(task.ID, "approve", "fine by me"); err != nil {
		t.Fatal(err)
	}
	if got := rg.task(t, review.ID); got.State != Canceled {
		t.Fatalf("queued review after approval = %s", got.State)
	}
}
