package team

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func editOf(t Task) TaskEdit {
	return TaskEdit{Title: t.Title, Instructions: t.Instructions, Role: t.Role, Dir: t.Dir}
}

// sameExceptEdit checks that an edit left what it must never change.
func sameExceptEdit(t *testing.T, before, after Task) {
	t.Helper()
	if after.ID != before.ID || after.Workspace != before.Workspace || !after.Created.Equal(before.Created) ||
		after.Attempts != before.Attempts || after.Rounds != before.Rounds || after.Note != before.Note ||
		after.Summary != before.Summary || after.ReviewOf != before.ReviewOf {
		t.Fatalf("edit changed fixed fields:\nbefore %+v\nafter  %+v", before, after)
	}
	if len(after.Log) != len(before.Log)+1 || !reflect.DeepEqual(after.Log[:len(before.Log)], before.Log) {
		t.Fatalf("log not appended once:\nbefore %q\nafter  %q", before.Log, after.Log)
	}
	if !strings.Contains(after.Log[len(after.Log)-1], "edited: ") {
		t.Fatalf("last log line = %q", after.Log[len(after.Log)-1])
	}
}

func TestEditChangesTitleAndInstructions(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Paused = true })
	ws, _ := rg.b.AddWorkspace("", t.TempDir())
	added, err := rg.d.Add(NewTask{Title: "Fix typo", Instructions: "in teh docs", Role: "planner", Dir: t.TempDir(), Workspace: ws.ID})
	if err != nil {
		t.Fatal(err)
	}
	before := rg.task(t, added.ID)
	e := editOf(before)
	e.Title, e.Instructions = "  Fix the typo  ", "in the docs"
	got, err := rg.d.Edit(added.ID, e)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Fix the typo" || got.Instructions != "in the docs" || got.State != Open {
		t.Fatalf("edited = %+v", got)
	}
	sameExceptEdit(t, before, rg.task(t, added.ID))
	if line := got.Log[len(got.Log)-1]; !strings.Contains(line, "edited: title, instructions") {
		t.Fatalf("log = %q", line)
	}
	// Nothing changed: no save, no log line.
	version := rg.b.Version()
	if _, err := rg.d.Edit(added.ID, editOf(got)); err != nil {
		t.Fatal(err)
	}
	if rg.b.Version() != version || len(rg.task(t, added.ID).Log) != len(got.Log) {
		t.Fatal("an empty edit was saved")
	}
}

func TestEditMovesANeverStartedTask(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Paused = true })
	added := rg.add(t, "planner", t.TempDir(), "Plan")
	before := rg.task(t, added.ID)
	dir := t.TempDir()
	got, err := rg.d.Edit(added.ID, TaskEdit{Title: "Plan", Instructions: "do it", Role: "@Engineer", Dir: dir + "/./"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != "engineer" || got.Dir != filepath.Clean(dir) {
		t.Fatalf("edited = %+v", got)
	}
	sameExceptEdit(t, before, got)
	line := got.Log[len(got.Log)-1]
	if !strings.Contains(line, "role @planner → @engineer") || !strings.Contains(line, "folder "+before.Dir+" → "+dir) {
		t.Fatalf("log = %q", line)
	}
}

func TestEditRejectsBadInput(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Paused = true })
	added := rg.add(t, "planner", t.TempDir(), "Plan")
	before := rg.task(t, added.ID)
	for name, mutate := range map[string]func(*TaskEdit){
		"empty title":        func(e *TaskEdit) { e.Title = "   " },
		"long title":         func(e *TaskEdit) { e.Title = strings.Repeat("x", 201) },
		"long instructions":  func(e *TaskEdit) { e.Instructions = strings.Repeat("x", 16<<10+1) },
		"NUL in title":       func(e *TaskEdit) { e.Title = "a\x00b" },
		"NUL in instruction": func(e *TaskEdit) { e.Instructions = "a\x00b" },
		"unknown role":       func(e *TaskEdit) { e.Role = "ghost" },
		"relative folder":    func(e *TaskEdit) { e.Dir = "sub/dir" },
		"no folder":          func(e *TaskEdit) { e.Dir = "" },
	} {
		e := editOf(before)
		mutate(&e)
		if _, err := rg.d.Edit(added.ID, e); err == nil {
			t.Errorf("%s: edit accepted", name)
		}
		if after := rg.task(t, added.ID); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: task changed:\n%+v\n%+v", name, before, after)
		}
	}
	if _, err := rg.d.Edit(99, editOf(before)); err == nil {
		t.Error("edit of a missing task accepted")
	}
	e := editOf(before)
	e.Role = "ghost"
	if _, err := rg.d.Edit(added.ID, e); err == nil || !strings.Contains(err.Error(), "the team has no role @ghost") {
		t.Errorf("unknown role error = %v", err)
	}
}

// reopenedTask runs an engineer task on its branch, has it reviewed, and
// sends it back: open again, with a branch and a run behind it.
func reopenedTask(t *testing.T, rg *rig) (Task, Task) {
	t.Helper()
	repo := newRepo(t)
	task := rg.add(t, "engineer", repo, "Change it")
	rg.d.Tick()
	got := rg.task(t, task.ID)
	os.WriteFile(filepath.Join(repo, "x"), []byte("x"), 0o644)
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-q", "-m", "x")
	rg.r.report(got.SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()
	var review Task
	for _, o := range rg.b.Snapshot() {
		if o.ReviewOf == task.ID {
			review = o
		}
	}
	if review.ID == 0 {
		t.Fatal("no review task")
	}
	rg.cfg.Paused = true
	if _, err := rg.d.Do(task.ID, "reopen", "rename it"); err != nil {
		t.Fatal(err)
	}
	reopened := rg.task(t, task.ID)
	if reopened.State != Open || reopened.Branch == "" || reopened.Repo == "" {
		t.Fatalf("reopened = %+v", reopened)
	}
	return reopened, review
}

func TestEditLocksRoleAndFolderOnceStarted(t *testing.T) {
	rg := newRig(t, nil)
	reopened, _ := reopenedTask(t, rg)
	// A queued review task carries the branch of the task it reviews.
	queuedReview, err := rg.b.Add(rg.cfg, NewTask{Title: "Review #1", Role: "techlead", Dir: reopened.Dir, ReviewOf: reopened.ID,
		Branch: reopened.Branch, Base: reopened.Base, Repo: reopened.Repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, before := range []Task{reopened, queuedReview} {
		for name, mutate := range map[string]func(*TaskEdit){
			"role":   func(e *TaskEdit) { e.Role = "planner" },
			"folder": func(e *TaskEdit) { e.Dir = t.TempDir() },
		} {
			e := editOf(before)
			mutate(&e)
			if _, err := rg.d.Edit(before.ID, e); err == nil || !strings.Contains(err.Error(), "can no longer change") {
				t.Errorf("task %d %s change: err = %v", before.ID, name, err)
			}
			if after := rg.task(t, before.ID); !reflect.DeepEqual(after, before) {
				t.Errorf("task %d changed by a refused %s edit", before.ID, name)
			}
		}
		e := editOf(before)
		e.Title, e.Instructions = before.Title+" (edited)", before.Instructions+"\nmore"
		got, err := rg.d.Edit(before.ID, e)
		if err != nil {
			t.Fatalf("task %d text edit: %v", before.ID, err)
		}
		if got.Title != e.Title || got.Instructions != e.Instructions || got.Repo != before.Repo || got.Branch != before.Branch ||
			got.Base != before.Base || got.Prev != before.Prev || got.Settled != before.Settled {
			t.Fatalf("task %d text edit touched its branch: %+v", before.ID, got)
		}
		sameExceptEdit(t, before, got)
	}
}

func TestEditRefusedOnceStarting(t *testing.T) {
	rg := newRig(t, nil)
	added := rg.add(t, "planner", t.TempDir(), "Plan")
	rg.d.Tick()
	for _, state := range []State{Running, Starting, NeedsYou, Review, Done, Canceled} {
		if _, err := rg.b.update(added.ID, func(cur *Task, _ time.Time) error { cur.State = state; return nil }); err != nil {
			t.Fatal(err)
		}
		before := rg.task(t, added.ID)
		e := editOf(before)
		e.Title = "Changed"
		_, err := rg.d.Edit(added.ID, e)
		if err == nil || !strings.Contains(err.Error(), "is "+string(state)+"; it can no longer be edited") {
			t.Errorf("%s: err = %v", state, err)
		}
		if after := rg.task(t, added.ID); !reflect.DeepEqual(after, before) {
			t.Errorf("%s: task changed", state)
		}
	}
}

func TestEditBetweenPlanAndStartIsNotStartedStale(t *testing.T) {
	rg := newRig(t, nil)
	added := rg.add(t, "planner", t.TempDir(), "Old title")
	newDir := t.TempDir()
	var once sync.Once
	cfg := rg.cfg
	// The dispatcher reads the team of the task's folder after it took its
	// snapshot and before it reserves the task: edit it right there.
	rg.d.opts.Config = func(dir string) Config {
		if dir != "" {
			once.Do(func() {
				e := TaskEdit{Title: "New title", Instructions: "new", Role: "engineer", Dir: newDir}
				if _, err := rg.b.Edit(cfg, added.ID, e); err != nil {
					t.Errorf("edit: %v", err)
				}
			})
		}
		return cfg
	}
	rg.d.Tick()
	if rg.r.count() != 0 {
		t.Fatal("dispatch started a task from a stale plan")
	}
	got := rg.task(t, added.ID)
	if got.State != Open || got.Title != "New title" || got.Role != "engineer" || got.Dir != newDir {
		t.Fatalf("after the race: %+v", got)
	}
	// The next round plans from the edited task.
	rg.d.Tick()
	got = rg.task(t, added.ID)
	if got.State != Running {
		t.Fatalf("edited task did not start: %+v", got)
	}
	spec := rg.r.specs[got.SID]
	if spec.Dir != newDir || !strings.Contains(strings.Join(spec.Env, "\n"), "LARIK_TASK_ROLE=engineer") ||
		!strings.Contains(strings.Join(spec.Env, "\n"), "LARIK_TASK_TITLE=New title") {
		t.Fatalf("started with stale fields: %+v", spec)
	}
	// And a direct stale reservation is refused too.
	other := rg.add(t, "planner", t.TempDir(), "Other")
	snap := rg.task(t, other.ID)
	e := editOf(snap)
	e.Instructions = "changed"
	if _, err := rg.d.Edit(other.ID, e); err != nil {
		t.Fatal(err)
	}
	if rg.d.update(snap, func(cur *Task, _ time.Time) { cur.State = Starting }) {
		t.Fatal("stale reservation accepted")
	}
	if rg.task(t, other.ID).State != Open {
		t.Fatal("stale reservation changed the task")
	}
}

func TestEditClearsStaleQueueReason(t *testing.T) {
	rg := newRig(t, nil)
	repoA, repoB := newRepo(t), newRepo(t)
	holder := rg.add(t, "planner", repoA, "Hold A")
	rg.d.Tick()
	queued := rg.add(t, "planner", repoA, "Next")
	rg.d.Tick()
	if reason := queueFor(t, rg.d, queued.ID); reason.Code != "repository-busy" || reason.BlockingTask != holder.ID {
		t.Fatalf("fixture reason = %+v", reason)
	}
	e := editOf(rg.task(t, queued.ID))
	e.Dir = repoB
	if _, err := rg.d.Edit(queued.ID, e); err != nil {
		t.Fatal(err)
	}
	if reason := queueFor(t, rg.d, queued.ID); reason.Code != "pending" {
		t.Fatalf("right after the edit: %+v", reason)
	}
	// Publish without starting, as a dispatch round does before it starts.
	rg.d.refreshQueue(map[string]string{})
	if reason := queueFor(t, rg.d, queued.ID); reason.Code != "ready" || reason.BlockingTask != 0 {
		t.Fatalf("reason for repo B: %+v", reason)
	}
	rg.d.Tick()
	if got := rg.task(t, queued.ID); got.State != Running || got.Repo != repoB {
		t.Fatalf("not started in repo B: %+v", got)
	}
	if got := rg.task(t, holder.ID); got.State != Running || got.Repo != repoA {
		t.Fatalf("holder = %+v", got)
	}
}

func TestEditSurvivesReload(t *testing.T) {
	rg := newRig(t, func(c *Config) { c.Paused = true })
	added := rg.add(t, "planner", t.TempDir(), "Plan")
	dir := t.TempDir()
	if _, err := rg.d.Edit(added.ID, TaskEdit{Title: "Reloaded", Instructions: "kept", Role: "engineer", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBoard(rg.b.path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := b.Get(added.ID)
	if !ok || got.Title != "Reloaded" || got.Instructions != "kept" || got.Role != "engineer" || got.Dir != dir || got.State != Open {
		t.Fatalf("reloaded = %+v", got)
	}
}
