package team

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBoardLoadFailureNeverReturnsWritableFallback(t *testing.T) {
	for _, content := range []string{"", "null", "[]", "not JSON", `{"tasks":[{"id":1}],"nextId":"bad"}`} {
		t.Run(content, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "board.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			backup := []byte(`{"nextId":7}`)
			os.WriteFile(boardBackupPath(path), backup, 0o600)
			b, err := OpenBoard(path)
			if err == nil || b != nil {
				t.Fatalf("load returned writable fallback: %v %v", b, err)
			}
			after, _ := os.ReadFile(path)
			saved, _ := os.ReadFile(boardBackupPath(path))
			if string(after) != content || !bytes.Equal(saved, backup) {
				t.Fatal("failed load changed primary or backup")
			}
		})
	}
}

func TestBoardReadFailureLeavesFilesAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if b, err := OpenBoard(path); err == nil || b != nil {
		t.Fatalf("read error returned fallback: %v %v", b, err)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("unreadable board changed")
	}
}

func TestMissingBoardWithBackupRequiresExplicitRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	if b, err := OpenBoard(path); err != nil || b == nil {
		t.Fatalf("new board: %v", err)
	}
	os.WriteFile(boardBackupPath(path), []byte(`{"nextId":7}`), 0o600)
	if b, err := OpenBoard(path); err == nil || b != nil {
		t.Fatalf("missing primary silently reset: %v %v", b, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("load created primary")
	}
}

func TestBoardBackupIsPreviousValidatedSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	b, err := OpenBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	b.Add(DefaultConfig(), NewTask{Title: "First", Role: "planner", Dir: t.TempDir()})
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	backup, _ := os.ReadFile(boardBackupPath(path))
	if !bytes.Equal(first, backup) {
		t.Fatal("first save did not establish backup")
	}
	b.Add(DefaultConfig(), NewTask{Title: "Second", Role: "planner", Dir: t.TempDir()})
	backup, _ = os.ReadFile(boardBackupPath(path))
	if !bytes.Equal(first, backup) {
		t.Fatal("backup is not previous snapshot")
	}
	second, _ := os.ReadFile(path)
	b, err = OpenBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	b.Add(DefaultConfig(), NewTask{Title: "Third", Role: "planner", Dir: t.TempDir()})
	backup, _ = os.ReadFile(boardBackupPath(path))
	if !bytes.Equal(second, backup) {
		t.Fatal("restart lost validated snapshot")
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".board-*"))
	if len(files) != 0 {
		t.Fatalf("temporary files leaked: %v", files)
	}
}

func TestBackupFailurePreventsPrimaryReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "board.json")
	b, _ := OpenBoard(path)
	b.Add(DefaultConfig(), NewTask{Title: "First", Role: "planner", Dir: t.TempDir()})
	original, _ := os.ReadFile(path)
	if err := os.Remove(boardBackupPath(path)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(boardBackupPath(path), 0o700); err != nil {
		t.Fatal(err)
	}
	b.NextID++
	if err := b.saveLocked(); err == nil {
		t.Fatal("backup rename failure ignored")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(original, after) {
		t.Fatal("primary replaced without safe backup")
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".board-*"))
	if len(files) != 0 {
		t.Fatalf("temporary files leaked: %v", files)
	}
}

func TestBoardSmokeManualBackupRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "board.json")
	b, err := OpenBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	w, err := b.AddWorkspace("Recover me", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task, err := b.Add(DefaultConfig(), NewTask{Title: "Keep this task", Role: "planner", Dir: w.Dir, Workspace: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	// One more save puts the task and workspace into the previous snapshot.
	if _, err := b.RenameWorkspace(w.ID, "New name"); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(boardBackupPath(path))
	if err != nil {
		t.Fatal(err)
	}
	const broken = `{"tasks":`
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := OpenBoard(path); err == nil || got != nil {
		t.Fatal("corrupt primary silently loaded")
	}
	// Follow the documented manual procedure: preserve the broken primary,
	// copy the chosen backup to the primary, and reopen explicitly.
	preserved := filepath.Join(dir, "board.corrupt.json")
	if err := os.Rename(path, preserved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenBoard(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := restored.Get(task.ID)
	if !ok || got.Title != task.Title || got.Workspace != w.ID {
		t.Fatalf("task not recovered: %+v", got)
	}
	workspace, ok := restored.Workspace(w.ID)
	if !ok || workspace.Name != "Recover me" {
		t.Fatalf("backup generation wrong: %+v", workspace)
	}
	next, err := restored.Add(DefaultConfig(), NewTask{Title: "After recovery", Role: "planner", Dir: w.Dir, Workspace: w.ID})
	if err != nil || next.ID != task.ID+1 {
		t.Fatalf("recovered IDs not continuous: %+v %v", next, err)
	}
	original, err := os.ReadFile(preserved)
	if err != nil || string(original) != broken {
		t.Fatal("preserved corrupt file changed")
	}
	t.Log("manual backup recovery restored tasks, workspace, and ID continuity; corrupt original preserved")
}

func TestFailedReservationSaveDoesNotLaunchOrClaimWorker(t *testing.T) {
	for _, claim := range []bool{false, true} {
		t.Run(map[bool]string{false: "dispatch", true: "claim"}[claim], func(t *testing.T) {
			rg := newRig(t, nil)
			task := rg.add(t, "planner", t.TempDir(), "Plan")
			original, _ := os.ReadFile(rg.b.path)
			version := rg.b.Version()
			backup := boardBackupPath(rg.b.path)
			if err := os.Remove(backup); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(backup, 0o700); err != nil {
				t.Fatal(err)
			}
			if claim {
				if got, ok := rg.d.Claim("planner", "external"); ok {
					t.Fatalf("unpersisted claim acknowledged: %+v", got)
				}
			} else {
				rg.d.Tick()
			}
			got := rg.task(t, task.ID)
			if got.State != Open || got.SID != "" || got.Claimed != "" || rg.r.n != 0 || rg.b.Version() != version {
				t.Fatalf("failed save authorized work: %+v", got)
			}
			after, _ := os.ReadFile(rg.b.path)
			if !bytes.Equal(original, after) {
				t.Fatal("failed save changed primary")
			}
			if err := os.Remove(backup); err != nil {
				t.Fatal(err)
			}
			rg.d.Tick()
			if rg.task(t, task.ID).State != Running {
				t.Fatal("task did not start after storage repair")
			}
		})
	}
}

type startupSaveFailureRunner struct {
	*fakeRunner
	path string
}

func (r startupSaveFailureRunner) Start(w WorkerSpec) (string, error) {
	sid, err := r.fakeRunner.Start(w)
	if err != nil {
		return sid, err
	}
	backup := boardBackupPath(r.path)
	if err := os.Remove(backup); err != nil {
		return sid, err
	}
	if err := os.Mkdir(backup, 0o700); err != nil {
		return sid, err
	}
	return sid, nil
}

func TestFailedRunningSaveKillsUntrackedWorker(t *testing.T) {
	rg := newRig(t, nil)
	repo := newRepo(t)
	task := rg.add(t, "engineer", repo, "Fix")
	rg.d.SetRunner(startupSaveFailureRunner{fakeRunner: rg.r, path: rg.b.path})
	rg.d.Tick()
	if rg.r.count() != 0 || len(rg.r.killed) != 1 {
		t.Fatalf("untracked worker remained alive: sessions=%d killed=%v", rg.r.count(), rg.r.killed)
	}
	got := rg.task(t, task.ID)
	if got.State != Starting || got.SID != "" {
		t.Fatalf("lost durable reservation: %+v", got)
	}
	if currentBranch(repo) != "main" {
		t.Fatal("failed startup did not restore original branch")
	}
	if err := os.Remove(boardBackupPath(rg.b.path)); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenBoard(rg.b.path)
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewDispatcher(Options{Board: restored, Config: func(string) Config { return rg.cfg }})
	restarted.SetRunner(rg.r)
	restarted.Tick()
	recovered, _ := restored.Get(task.ID)
	if recovered.State != Running {
		t.Fatalf("repaired restart did not recover reservation: %+v", recovered)
	}
}
