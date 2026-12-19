package team

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWorkspacesAreKeptUntilDeleted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	b, _ := OpenBoard(path)
	w, err := b.AddWorkspace("", "/work/api")
	if err != nil {
		t.Fatal(err)
	}
	if w.Name != "api" || w.Dir != "/work/api" {
		t.Fatalf("workspace = %+v, want named after its folder", w)
	}
	if _, err := b.RenameWorkspace(w.ID, "  API service "); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AddWorkspace("x", "relative"); err == nil {
		t.Fatal("a relative folder made a workspace")
	}
	if _, err := b.RenameWorkspace(w.ID, "two\nlines"); err == nil {
		t.Fatal("a name of two lines was taken")
	}
	if _, err := b.Add(DefaultConfig(), NewTask{Title: "a", Role: "engineer", Dir: "/tmp", Workspace: w.ID + 1}); err == nil {
		t.Fatal("a task went to a workspace that is not there")
	}

	b2, err := OpenBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	got := b2.Workspaces()
	if len(got) != 1 || got[0].Name != "API service" {
		t.Fatalf("after a restart: %+v", got)
	}
	if w2, _ := b2.AddWorkspace("web", "/work/web"); w2.ID != w.ID+1 {
		t.Fatalf("ids restart: %d after %d", w2.ID, w.ID)
	}
}

func TestOldBoardMovesIntoAWorkspace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	os.WriteFile(path, []byte(`{"nextId":2,"tasks":[{"id":1,"title":"a","role":"engineer","dir":"/work/api","state":"done"},{"id":2,"title":"b","role":"engineer","dir":"/work/web","state":"open"}]}`), 0o600)
	b, err := OpenBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	ws := b.Workspaces()
	if len(ws) != 1 || ws[0].Dir != "/work/api" {
		t.Fatalf("workspaces = %+v, want one for the old board", ws)
	}
	for _, task := range b.Snapshot() {
		if task.Workspace != ws[0].ID {
			t.Fatalf("task %d is in workspace %d", task.ID, task.Workspace)
		}
	}
}

func TestDeletingAWorkspaceStopsAndRemovesItsTasks(t *testing.T) {
	repo := newRepo(t)
	other := newRepo(t)
	rg := newRig(t, nil)
	keep, _ := rg.b.AddWorkspace("keep", other)
	gone, _ := rg.b.AddWorkspace("gone", repo)
	add := func(ws int, dir, title string) Task {
		task, err := rg.d.Add(NewTask{Title: title, Role: "engineer", Dir: dir, Instructions: "do it", Workspace: ws})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	running := add(gone.ID, repo, "Fix")
	queued := add(gone.ID, repo, "Next")
	kept := add(keep.ID, other, "Other")
	rg.d.Tick()
	sid := rg.task(t, running.ID).SID
	if rg.task(t, running.ID).State != Running || sid == "" {
		t.Fatalf("task = %+v", rg.task(t, running.ID))
	}
	if !slices.ContainsFunc(rg.r.specs[sid].Env, func(e string) bool { return e == "LARIK_TASK_WORKSPACE="+strconv.Itoa(gone.ID) }) {
		t.Errorf("worker env lacks its workspace: %v", rg.r.specs[sid].Env)
	}

	if err := rg.d.DeleteWorkspace(gone.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rg.r.killed, sid) {
		t.Fatalf("the running agent was not ended: killed %v", rg.r.killed)
	}
	if _, ok := rg.b.Get(queued.ID); ok {
		t.Fatal("the queued task stayed on the board")
	}
	// The running one holds its repository until it is put back.
	if got, ok := rg.b.Get(running.ID); !ok || got.State != Canceled {
		t.Fatalf("running task after delete = %+v %v", got, ok)
	}
	rg.d.Tick()
	if _, ok := rg.b.Get(running.ID); ok {
		t.Fatal("the canceled task stayed after its repository settled")
	}
	if cur := run(t, repo, "git", "branch", "--show-current"); cur != "main" {
		t.Fatalf("repo is on %q, want main again", cur)
	}
	if got := rg.task(t, kept.ID); got.State != Running {
		t.Fatalf("the other workspace's task = %s", got.State)
	}
	if ws := rg.b.Workspaces(); len(ws) != 1 || ws[0].ID != keep.ID {
		t.Fatalf("workspaces = %+v", ws)
	}
	if err := rg.d.DeleteWorkspace(gone.ID); err == nil || !strings.Contains(err.Error(), "no workspace") {
		t.Fatalf("deleting twice: %v", err)
	}
}

func TestReviewStaysInTheWorkspaceOfItsTask(t *testing.T) {
	repo := newRepo(t)
	rg := newRig(t, nil)
	w, _ := rg.b.AddWorkspace("", repo)
	task, err := rg.d.Add(NewTask{Title: "Fix", Role: "engineer", Dir: repo, Instructions: "do it", Workspace: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	rg.d.Tick()
	os.WriteFile(filepath.Join(repo, "f"), []byte("x"), 0o644)
	run(t, repo, "git", "add", ".")
	run(t, repo, "git", "commit", "-q", "-m", "fix")
	rg.r.report(rg.task(t, task.ID).SID, Status{ID: RunRecord, State: "done"})
	rg.d.Tick()
	for _, o := range rg.b.Snapshot() {
		if o.ReviewOf == task.ID {
			if o.Workspace != w.ID {
				t.Fatalf("review is in workspace %d, want %d", o.Workspace, w.ID)
			}
			return
		}
	}
	t.Fatal("no review task")
}

// After a restart, a finished task whose session the server no longer has
// offers no terminal to show; one whose session is still there does.
func TestFinishedSessionsGoneAfterARestartAreNotLive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	b, _ := OpenBoard(path)
	cfg := DefaultConfig()
	for _, sid := range []string{"gone", "kept"} {
		task, _ := b.Add(cfg, NewTask{Title: sid, Role: "planner", Dir: "/tmp"})
		b.update(task.ID, func(t *Task, _ time.Time) error { t.State, t.SID = Done, sid; return nil })
	}
	b, _ = OpenBoard(path)
	r := newFakeRunner()
	r.sessions["kept"] = &Session{ID: "kept", Exited: true}
	d := NewDispatcher(Options{Board: b})
	tasks := b.Snapshot()
	if d.Live(tasks[0]) || d.Live(tasks[1]) {
		t.Fatal("sessions counted live before the server was asked")
	}
	d.SetRunner(r)
	d.Tick()
	if d.Live(tasks[0]) {
		t.Error("a session the server no longer has is live")
	}
	if !d.Live(tasks[1]) {
		t.Error("a session the server still has is not live")
	}
}
