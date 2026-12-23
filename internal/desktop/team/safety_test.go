package team

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClaimsReserveRepositoriesAcrossSubdirectories(t *testing.T) {
	repo := newRepo(t)
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	rg := newRig(t, nil)
	first := rg.add(t, "engineer", repo, "First")
	second := rg.add(t, "engineer", sub, "Second")
	other := rg.add(t, "engineer", newRepo(t), "Other")
	got, ok := rg.d.Claim("@Engineer", "external")
	if !ok || got.ID != first.ID || got.Repo != repo || got.SID != "" || got.Branch != "" {
		t.Fatalf("claim = %+v, %v", got, ok)
	}
	if branch := currentBranch(repo); branch != "main" {
		t.Fatalf("claim switched branch: %s", branch)
	}
	got, ok = rg.d.Claim("engineer", "external-2")
	if !ok || got.ID != other.ID {
		t.Fatalf("claim did not skip held repo: %+v %v", got, ok)
	}
	rg.d.Tick()
	if got := rg.task(t, second.ID); got.State != Open {
		t.Fatalf("dispatcher ignored claim: %+v", got)
	}
}

func TestAutomaticWorkerBlocksAnExternalClaim(t *testing.T) {
	repo := newRepo(t)
	rg := newRig(t, nil)
	rg.add(t, "engineer", repo, "First")
	rg.add(t, "engineer", repo, "Second")
	rg.d.Tick()
	if got, ok := rg.d.Claim("engineer", "external"); ok {
		t.Fatalf("claimed held repo: %+v", got)
	}
}

func TestConcurrentClaimsAndDispatchDoNotShareRepository(t *testing.T) {
	rg := newRig(t, nil)
	repo := newRepo(t)
	for range 4 {
		rg.add(t, "engineer", repo, "Fix")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { rg.d.Claim("engineer", "external") })
		wg.Go(rg.d.Tick)
	}
	wg.Wait()
	active := 0
	for _, task := range rg.b.Snapshot() {
		if task.State.Active() {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("%d active tasks in one repository", active)
	}
}

func TestClaimsRespectPauseAndWorkerAndRoleLimits(t *testing.T) {
	for _, kind := range []string{"paused", "workers", "role"} {
		t.Run(kind, func(t *testing.T) {
			rg := newRig(t, func(c *Config) {
				switch kind {
				case "paused":
					c.Paused = true
				case "workers":
					c.Workers = 1
				case "role":
					c.Roles[0].Max = 1
				}
			})
			rg.add(t, "planner", t.TempDir(), "First")
			rg.add(t, "planner", t.TempDir(), "Second")
			if kind != "paused" {
				if _, ok := rg.d.Claim("planner", "external"); !ok {
					t.Fatal("first claim failed")
				}
			}
			if got, ok := rg.d.Claim("planner", "external-2"); ok {
				t.Fatalf("claim bypassed %s: %+v", kind, got)
			}
			rg.d.Tick()
			if rg.r.count() != 0 {
				t.Fatalf("dispatch bypassed %s", kind)
			}
		})
	}
}

func TestWaitingAgentsRetainWorkerAndRoleSlots(t *testing.T) {
	for _, limit := range []string{"workers", "role"} {
		t.Run(limit, func(t *testing.T) {
			rg := newRig(t, func(c *Config) {
				if limit == "workers" {
					c.Workers = 1
				} else {
					c.Roles[0].Max = 1
				}
			})
			first := rg.add(t, "planner", t.TempDir(), "First")
			rg.d.Tick()
			sid := rg.task(t, first.ID).SID
			next := rg.add(t, "planner", t.TempDir(), "Next")
			rg.clk.t = rg.clk.t.Add(time.Second)
			rg.r.report(sid, Status{ID: "agent", State: "blocked", Kind: "permission", Updated: rg.clk.t})
			rg.d.Tick()
			if got := rg.task(t, first.ID); got.State != NeedsYou || !got.Waiting {
				t.Fatalf("first = %+v", got)
			}
			if got := rg.task(t, next.ID); got.State != Open {
				t.Fatalf("waiting worker lost its %s slot: %+v", limit, got)
			}
			if _, ok := rg.d.Claim("planner", "external"); ok {
				t.Fatal("claim bypassed waiting worker")
			}
			rg.r.report(sid, Status{ID: "agent", State: "working", Updated: rg.clk.t})
			rg.d.Tick()
			if rg.r.count() != 1 || rg.task(t, next.ID).State != Open {
				t.Fatal("unblocking oversubscribed workers")
			}
		})
	}
}

func TestProjectWorkerLimitsAndRoleScopes(t *testing.T) {
	for _, claim := range []bool{false, true} {
		t.Run(map[bool]string{false: "dispatch", true: "claim"}[claim], func(t *testing.T) {
			rg := newRig(t, func(c *Config) { c.Workers = 3; c.Roles[0].Max = 1 })
			project := t.TempDir()
			dirs := []string{filepath.Join(project, "a"), filepath.Join(project, "b"), t.TempDir()}
			for _, dir := range dirs[:2] {
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			scope := func(dir string) string {
				if strings.HasPrefix(dir, project+string(filepath.Separator)) {
					return project
				}
				return ""
			}
			rg.d.opts.ConfigScope = scope
			rg.d.opts.Config = func(dir string) Config {
				c := rg.cfg
				if scope(dir) != "" {
					c.Workers = 1
				}
				return c
			}
			ids := make([]int, 0, 3)
			for _, dir := range dirs {
				ids = append(ids, rg.add(t, "planner", dir, "Plan").ID)
			}
			if claim {
				rg.d.Claim("planner", "one")
				rg.d.Claim("planner", "two")
			} else {
				rg.d.Tick()
			}
			for i, want := range []State{Running, Open, Running} {
				if got := rg.task(t, ids[i]).State; got != want {
					t.Errorf("task %d state %s, want %s", i, got, want)
				}
			}
		})
	}
}

func TestProjectWorkersEnforcedWithoutRoleLimit(t *testing.T) {
	rg := newRig(t, nil)
	rg.d.opts.ConfigScope = func(string) string { return "project" }
	rg.d.opts.Config = func(dir string) Config {
		c := rg.cfg
		if dir != "" {
			c.Workers = 1
		}
		return c
	}
	a := rg.add(t, "planner", t.TempDir(), "First")
	b := rg.add(t, "planner", t.TempDir(), "Second")
	rg.d.Tick()
	if rg.task(t, a.ID).State != Running || rg.task(t, b.ID).State != Open {
		t.Fatal("project worker limit ignored")
	}
	if _, ok := rg.d.Claim("planner", "external"); ok {
		t.Fatal("claim ignored project worker limit")
	}
}

func TestReportedFailureIsTerminalUntilManualRetry(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "blocked"}[blocked], func(t *testing.T) {
			rg := newRig(t, nil)
			task := rg.add(t, "planner", t.TempDir(), "Plan")
			rg.d.Tick()
			sid := rg.task(t, task.ID).SID
			if blocked {
				rg.clk.t = rg.clk.t.Add(time.Second)
				rg.r.report(sid, Status{ID: "agent", State: "blocked", Updated: rg.clk.t})
				rg.d.Tick()
			}
			if _, err := rg.d.Do(task.ID, "fail", "needs a newer Node"); err != nil {
				t.Fatal(err)
			}
			rg.d.Tick()
			rg.d.Tick()
			got := rg.task(t, task.ID)
			if got.State != Failed || got.Note != "needs a newer Node" || got.Attempts != 1 || rg.r.n != 1 || !rg.d.Live(got) {
				t.Fatalf("reported failure retried or lost: %+v", got)
			}
			if _, err := rg.d.Do(task.ID, "retry", ""); err != nil {
				t.Fatal(err)
			}
			rg.d.Tick()
			if got := rg.task(t, task.ID); got.State != Running || got.SID == sid {
				t.Fatalf("manual retry failed: %+v", got)
			}
		})
	}
}

func TestNonBranchRolesWaitForCleanRepositoryWithoutTakingWorker(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Workers = 1 })
	repo := newRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "user-work"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirty := rg.add(t, "planner", repo, "Plan")
	next := rg.add(t, "planner", t.TempDir(), "Other")
	rg.d.Tick()
	got := rg.task(t, dirty.ID)
	if got.State != NeedsYou || got.SID != "" || got.Waiting {
		t.Fatalf("dirty task = %+v", got)
	}
	// A startup failure may conservatively use the slot for this tick only.
	rg.d.Tick()
	if rg.task(t, next.ID).State != Running {
		t.Fatal("unstarted task retained worker slot")
	}
	if currentBranch(repo) != "main" {
		t.Fatal("dirty repository branch changed")
	}
	data, _ := os.ReadFile(filepath.Join(repo, "user-work"))
	if string(data) != "keep" {
		t.Fatal("user work changed")
	}
}

func TestClaimSkipsDirtyRepository(t *testing.T) {
	rg := newRig(t, nil)
	repo := newRepo(t)
	os.WriteFile(filepath.Join(repo, "user-work"), []byte("keep"), 0o600)
	dirty := rg.add(t, "planner", repo, "Dirty")
	next := rg.add(t, "planner", t.TempDir(), "Other")
	got, ok := rg.d.Claim("planner", "external")
	if !ok || got.ID != next.ID || rg.task(t, dirty.ID).State != NeedsYou {
		t.Fatalf("claim = %+v %v", got, ok)
	}
}

func TestRetryBlockedBeforeStartupDoesNotFollowOldSession(t *testing.T) {
	rg := newRig(t, nil)
	repo := newRepo(t)
	task := rg.add(t, "planner", repo, "Plan")
	rg.d.Tick()
	sid := rg.task(t, task.ID).SID
	os.WriteFile(filepath.Join(repo, "leftovers"), []byte("x"), 0o600)
	rg.r.report(sid, Status{ID: RunRecord, State: "error"})
	rg.d.Tick()
	rg.d.Tick()
	got := rg.task(t, task.ID)
	if got.State != NeedsYou || got.SID != "" || got.Attempts != 1 {
		t.Fatalf("stale session followed: %+v", got)
	}
}

func TestReopenRejectsOversizedFeedbackWithoutMutation(t *testing.T) {
	rg := newRig(t, nil)
	task, err := rg.d.Add(NewTask{Title: "Fix", Role: "engineer", Dir: t.TempDir(), Instructions: strings.Repeat("x", maxInstructions)})
	if err != nil {
		t.Fatal(err)
	}
	rg.b.update(task.ID, func(cur *Task, _ time.Time) error { cur.State = Review; return nil })
	before := rg.task(t, task.ID)
	if _, err := rg.b.Reopen(task.ID, "important review feedback", 3); err == nil {
		t.Fatal("oversized feedback accepted")
	}
	got := rg.task(t, task.ID)
	if got.State != Review || got.Rounds != 0 || got.Instructions != before.Instructions || len(got.Log) != len(before.Log) {
		t.Fatalf("failed reopen mutated task: %+v", got)
	}
	// Include the heading in the bound, and permit exactly the limit.
	heading := "\n\nReview notes, round 1:\n"
	rg.b.update(task.ID, func(cur *Task, _ time.Time) error {
		cur.Instructions = strings.Repeat("x", maxInstructions-len(heading)-4)
		return nil
	})
	got, err = rg.b.Reopen(task.ID, "test", 3)
	if err != nil || len(got.Instructions) != maxInstructions || !strings.HasSuffix(got.Instructions, heading+"test") {
		t.Fatalf("boundary reopen: %v, length %d", err, len(got.Instructions))
	}
	role, _ := rg.cfg.Role("engineer")
	if !strings.Contains(Prompt(rg.cfg, role, got, "control"), heading+"test") {
		t.Fatal("feedback absent from next prompt")
	}
}
