package team

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func queueFor(t *testing.T, d *Dispatcher, id int) QueueReason {
	t.Helper()
	for _, task := range d.Snapshot() {
		if task.ID == id {
			if task.State != Open || task.Queue == nil {
				t.Fatalf("task %d has no queue reason: %+v", id, task)
			}
			return *task.Queue
		}
	}
	t.Fatalf("task %d not found", id)
	return QueueReason{}
}

func TestQueueExplainsAdmissionChecks(t *testing.T) {
	for _, code := range []string{"paused", "session-server", "worker-limit", "project-limit", "role-limit", "repository-busy"} {
		t.Run(code, func(t *testing.T) {
			rg := newRig(t, nil)
			var blocker Task
			dir := t.TempDir()
			switch code {
			case "paused":
				rg.cfg.Paused = true
			case "session-server":
				rg.d.SetRunner(nil)
			case "worker-limit":
				rg.cfg.Workers = 1
			case "project-limit":
				rg.d.opts.ConfigScope = func(string) string { return "project" }
				rg.d.opts.Config = func(dir string) Config {
					cfg := rg.cfg
					if dir != "" {
						cfg.Workers = 1
					}
					return cfg
				}
			case "role-limit":
				rg.cfg.Roles[0].Max = 1
			case "repository-busy":
				dir = newRepo(t)
			}
			if code != "paused" && code != "session-server" {
				blocker = rg.add(t, "planner", dir, "First")
				rg.d.Tick()
			}
			if code != "repository-busy" {
				dir = t.TempDir()
			}
			queued := rg.add(t, "planner", dir, "Next")
			rg.d.Tick()
			reason := queueFor(t, rg.d, queued.ID)
			if reason.Code != code || reason.Message == "" {
				t.Fatalf("reason = %+v, want %s", reason, code)
			}
			switch code {
			case "worker-limit", "project-limit", "role-limit":
				if reason.Used != 1 || reason.Limit != 1 {
					t.Fatalf("wrong occupancy: %+v", reason)
				}
			case "repository-busy":
				if reason.BlockingTask != blocker.ID || !strings.Contains(reason.Message, "task #1") {
					t.Fatalf("missing blocker: %+v", reason)
				}
			}
			// These are the same gates applied to external claims (except that an
			// external worker does not need Desktop's session server).
			if code != "session-server" {
				if claimed, ok := rg.d.Claim("planner", "external"); ok {
					t.Fatalf("claim bypassed %s: %+v", reason.Code, claimed)
				}
			} else {
				if _, ok := rg.d.Claim("planner", "external"); !ok {
					t.Fatal("external claim incorrectly needs session server")
				}
			}
		})
	}
}

func TestQueueReasonsAreTransientAndNotifyWithoutBoardChanges(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Paused = true })
	task := rg.add(t, "planner", t.TempDir(), "Plan")
	events := 0
	rg.d.opts.OnChange = func() { events++ }
	before, _ := os.ReadFile(rg.b.path)
	version := rg.b.Version()
	rg.d.Tick()
	if queueFor(t, rg.d, task.ID).Code != "paused" {
		t.Fatal("no paused reason")
	}
	firstEvents := events
	rg.d.Tick()
	if events != firstEvents {
		t.Fatal("unchanged reasons caused redraw churn")
	}
	rg.d.SetRunner(nil)
	rg.cfg.Paused = false
	rg.d.Tick()
	if queueFor(t, rg.d, task.ID).Code != "session-server" || events != firstEvents+1 {
		t.Fatal("reason-only change failed to notify")
	}
	after, _ := os.ReadFile(rg.b.path)
	if rg.b.Version() != version || string(before) != string(after) {
		t.Fatal("queue refresh saved derived state")
	}
	for _, task := range rg.b.Snapshot() {
		if task.Queue != nil {
			t.Fatal("derived queue leaked into board")
		}
	}
	encoded, err := json.Marshal(rg.d.Snapshot())
	if err != nil || strings.Contains(string(encoded), "session-server") {
		t.Fatal("queue reason leaked into task persistence JSON")
	}
}

func TestQueueSnapshotInvalidatesOnBoardAndRunnerChanges(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Workers = 1 })
	running := rg.add(t, "planner", t.TempDir(), "Running")
	rg.d.Tick()
	queued := rg.add(t, "planner", t.TempDir(), "Queued")
	rg.d.Tick()
	if queueFor(t, rg.d, queued.ID).Code != "worker-limit" {
		t.Fatal("missing worker blocker")
	}
	if _, err := rg.d.Cancel(running.ID); err != nil {
		t.Fatal(err)
	}
	if queueFor(t, rg.d, queued.ID).Code != "pending" {
		t.Fatal("stale blocker returned after board change")
	}
	rg.d.SetRunner(nil)
	rg.d.Tick()
	if queueFor(t, rg.d, queued.ID).Code != "session-server" {
		t.Fatal("missing server blocker")
	}
	rg.d.SetRunner(rg.r)
	if queueFor(t, rg.d, queued.ID).Code != "pending" {
		t.Fatal("stale disconnected-server reason returned")
	}
	rg.d.SetRunner(nil)
	rg.d.Tick()
	rg.d.SetRunner(nil)
	// Setting an already absent runner need not invalidate an identical view.
	if queueFor(t, rg.d, queued.ID).Code != "session-server" {
		t.Fatal("lost unchanged server reason")
	}
}

func TestQueueReadersDoNotWaitForConfigOrDispatcher(t *testing.T) {
	rg := newRig(t, nil)
	task := rg.add(t, "planner", t.TempDir(), "Plan")
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	rg.d.opts.Config = func(dir string) Config {
		if dir != "" {
			once.Do(func() { close(entered) })
			<-release
		}
		return rg.cfg
	}
	go func() { defer close(done); rg.d.Tick() }()
	defer func() { close(release); <-done }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("dispatcher did not enter config lookup")
	}
	result := make(chan QueueReason, 1)
	go func() {
		for _, got := range rg.d.Snapshot() {
			if got.ID == task.ID && got.Queue != nil {
				result <- *got.Queue
				return
			}
		}
		result <- QueueReason{}
	}()
	select {
	case reason := <-result:
		if reason.Code != "pending" {
			t.Fatalf("unexpected pending reason: %+v", reason)
		}
	case <-time.After(time.Second):
		t.Fatal("snapshot waited for dispatcher/config I/O")
	}
}

func TestQueueReadySnapshotIsIndependentAndClearsWhenTaskStarts(t *testing.T) {
	rg := newRig(t, nil)
	task := rg.add(t, "planner", t.TempDir(), "Plan")
	// Publish before starting, to exercise the admitted-but-not-started reason.
	rg.d.refreshQueue(map[string]string{})
	if reason := queueFor(t, rg.d, task.ID); reason.Code != "ready" {
		t.Fatalf("ready reason=%+v", reason)
	}
	snapshot := rg.d.Snapshot()
	snapshot[0].Queue.Message = "mutated by caller"
	if queueFor(t, rg.d, task.ID).Message == "mutated by caller" {
		t.Fatal("snapshot exposed mutable published reason")
	}
	rg.d.Tick()
	for _, got := range rg.d.Snapshot() {
		if got.ID == task.ID && (got.State != Running || got.Queue != nil) {
			t.Fatalf("queue reason not cleared: %+v", got)
		}
	}
}

func TestQueueReportsUnsettledRepositoryHolder(t *testing.T) {
	rg := newRig(t, nil)
	repo := newRepo(t)
	holder := rg.add(t, "engineer", repo, "First")
	rg.d.Tick()
	os.WriteFile(repo+"/leftovers", []byte("keep"), 0o600)
	first := rg.task(t, holder.ID)
	rg.r.report(first.SID, Status{ID: RunRecord, State: "done"})
	queued := rg.add(t, "planner", repo, "Next")
	rg.d.Tick()
	reason := queueFor(t, rg.d, queued.ID)
	if reason.Code != "repository-busy" || reason.BlockingTask != holder.ID {
		t.Fatalf("unsettled holder not explained: %+v", reason)
	}
	if rg.task(t, holder.ID).Settled {
		t.Fatal("fixture did not retain dirty repository")
	}
}

func TestQueueReasonAdvancesToNextBlocker(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Workers = 1 })
	repo := newRepo(t)
	holder := rg.add(t, "planner", repo, "First")
	rg.d.Tick()
	next := rg.add(t, "planner", repo, "Next")
	rg.d.Tick()
	if reason := queueFor(t, rg.d, next.ID); reason.Code != "worker-limit" {
		t.Fatalf("first blocker=%+v", reason)
	}
	version := rg.b.Version()
	events := 0
	rg.d.opts.OnChange = func() { events++ }
	rg.cfg.Workers = 2
	rg.d.Tick()
	if reason := queueFor(t, rg.d, next.ID); reason.Code != "repository-busy" || reason.BlockingTask != holder.ID {
		t.Fatalf("next blocker=%+v", reason)
	}
	if rg.b.Version() != version || events != 1 {
		t.Fatal("reason-only transition was persisted or not notified")
	}
	if _, err := rg.d.Cancel(holder.ID); err != nil {
		t.Fatal(err)
	}
	rg.d.Tick()
	for _, task := range rg.d.Snapshot() {
		if task.ID == next.ID && (task.State != Running || task.Queue != nil) {
			t.Fatalf("cleared reason did not start: %+v", task)
		}
	}
}

func TestQueueMissingRoleTransitionsToNeedsYouWhenCapacityFrees(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Workers = 1 })
	holder := rg.add(t, "planner", t.TempDir(), "First")
	rg.d.Tick()
	next := rg.add(t, "engineer", t.TempDir(), "Next")
	rg.cfg.Roles = []Role{rg.cfg.Roles[0]}
	rg.d.Tick()
	if queueFor(t, rg.d, next.ID).Code != "worker-limit" {
		t.Fatal("global-capacity precedence changed")
	}
	if _, err := rg.d.Cancel(holder.ID); err != nil {
		t.Fatal(err)
	}
	rg.d.Tick()
	got := rg.task(t, next.ID)
	if got.State != NeedsYou || got.Note != "the team has no role @engineer" {
		t.Fatalf("missing-role transition changed: %+v", got)
	}
	for _, task := range rg.d.Snapshot() {
		if task.ID == next.ID && task.Queue != nil {
			t.Fatal("NeedsYou retained queue explanation")
		}
	}
}

func TestQueueSnapshotCanBeReadDuringDispatchAndBoardMutation(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Paused = true })
	rg.b.path = "" // Exercise publication and mutation without disk timing noise.
	dir := t.TempDir()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				for _, task := range rg.d.Snapshot() {
					if task.State == Open && (task.Queue == nil || (task.Queue.Code != "pending" && task.Queue.Code != "paused")) {
						t.Errorf("inconsistent queue snapshot: %+v", task)
					}
				}
			}
		})
	}
	for range 25 {
		if _, err := rg.d.Add(NewTask{Title: "Queued", Role: "planner", Dir: dir}); err != nil {
			t.Fatal(err)
		}
		rg.d.Tick()
	}
	wg.Wait()
}
