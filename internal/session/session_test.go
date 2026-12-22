package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"larik-rook/internal/provider"
)

func TestNewDirNeverReusesADirectory(t *testing.T) {
	home := t.TempDir()
	var mu sync.Mutex
	seen := map[string]bool{}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ { // all within the same second
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := NewDir(home)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			if seen[d] {
				t.Errorf("directory handed out twice: %s", d)
			}
			seen[d] = true
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(seen) != 50 {
		t.Fatalf("got %d distinct directories", len(seen))
	}
}

func TestSaveOpenRoundTripAndEditAdoption(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Items = []provider.Item{provider.Item(`{"a":1}`), provider.Item(`{"b":2}`)}
	s.Info.Title = "hello"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil || len(s2.Items) != 2 || s2.Info.Title != "hello" || s2.Meta.SessionID != s.Meta.SessionID {
		t.Fatalf("%+v %v", s2, err)
	}
	// The model edits the file through bash, dropping the first item; an item was appended after the save.
	s2.Items = append(s2.Items, provider.Item(`{"c":3}`))
	if err := os.WriteFile(filepath.Join(dir, "transcript.json"), []byte(`{"items":[{"b":2}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	adopted, note := s2.AdoptEdit()
	if !adopted || note == "" || len(s2.Items) != 2 || string(s2.Items[1]) != `{"c":3}` || !s2.EditPending {
		t.Fatalf("adopted=%v items=%q pending=%v", adopted, s2.Items, s2.EditPending)
	}
	if err := os.WriteFile(filepath.Join(dir, "transcript.json"), []byte(`not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if adopted, note := s2.AdoptEdit(); adopted || note == "" {
		t.Fatal("a broken edit must be reported and ignored")
	}
}

func TestForkCopiesAndLeavesTheOriginalAlone(t *testing.T) {
	home := t.TempDir()
	srcDir, _ := NewDir(home)
	s, _ := Open(srcDir)
	s.Items = []provider.Item{provider.Item(`{"a":1}`)}
	s.Info.Title = "fix the bug"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(srcDir, "outputs", "t001_c1.txt"), []byte("out"), 0o600)
	_ = os.WriteFile(filepath.Join(srcDir, "snapshots.json"), []byte(`[{"commit":"abc"}]`), 0o600)
	dst, err := Fork(home, srcDir)
	if err != nil || dst == srcDir {
		t.Fatal(dst, err)
	}
	f, err := Open(dst)
	if err != nil || len(f.Items) != 1 || f.Info.Title != "fork: fix the bug" || f.Meta.SessionID == s.Meta.SessionID {
		t.Fatalf("%+v %v", f.Info, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "outputs", "t001_c1.txt")); string(b) != "out" {
		t.Fatal("outputs should be copied")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "snapshots.json")); string(b) != `[{"commit":"abc"}]` {
		t.Fatal("the undo list should be copied")
	}
	// Changing the fork must not change the original.
	f.Items = append(f.Items, provider.Item(`{"b":2}`))
	_ = f.Save()
	if o, _ := Open(srcDir); len(o.Items) != 1 || o.Info.Title != "fix the bug" {
		t.Fatal("the original changed")
	}
}

func TestRenameKeepsTheTimeAndDeleteIsFenced(t *testing.T) {
	home := t.TempDir()
	dir, err := NewDir(home)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := Open(dir)
	s.Info.Title = "old"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	before := List(home)[0].Info.Updated
	if err := Rename(dir, "  new   title \n"); err != nil {
		t.Fatal(err)
	}
	got := List(home)[0]
	if got.Info.Title != "new title" || !got.Info.Updated.Equal(before) {
		t.Fatalf("%+v", got.Info)
	}
	if Rename(dir, "   ") == nil {
		t.Fatal("an empty title must be refused")
	}
	other := t.TempDir() // not under home/sessions
	os.WriteFile(filepath.Join(other, "info.json"), []byte("{}"), 0o644)
	for _, bad := range []string{other, home, filepath.Join(home, "sessions"), filepath.Join(dir, "outputs"), filepath.Join(dir, "..")} {
		if Delete(home, bad) == nil {
			t.Fatalf("Delete must refuse %s", bad)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("a refused delete removed something")
	}
	if err := Delete(home, dir); err != nil {
		t.Fatal(err)
	}
	if len(List(home)) != 0 {
		t.Fatal("still listed")
	}
}

func TestSetTitleWorksBeforeTheFirstSave(t *testing.T) {
	home := t.TempDir()
	dir, _ := NewDir(home)
	s, _ := Open(dir) // no info.json yet
	if err := s.SetTitle("  first   name "); err != nil {
		t.Fatal(err)
	}
	if l := List(home); len(l) != 1 || l[0].Info.Title != "first name" {
		t.Fatalf("%+v", l)
	}
	s.Info.Title = "" // as if a turn had set none; Submit only fills an empty title
	if err := s.SetTitle("second"); err != nil || s.Info.Title != "second" {
		t.Fatal(err)
	}
}

// An adopted edit must not become the recovery copy, and the pending state must survive a restart.
func TestPendingEditKeepsLastGoodAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	s.Items = []provider.Item{provider.Item(`{"a":1}`)}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkGood(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "transcript.json"), []byte(`{"items":[{"bad":true}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if adopted, _ := s.AdoptEdit(); !adopted {
		t.Fatal("edit not adopted")
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkGood(); err != nil { // must be a no-op while the edit is pending
		t.Fatal(err)
	}
	s2, err := Open(dir) // restart
	if err != nil || !s2.EditPending {
		t.Fatalf("pending lost across restart: %v %v", s2.EditPending, err)
	}
	if err := s2.RestoreGood(); err != nil || len(s2.Items) != 1 || strings.Contains(string(s2.Items[0]), "bad") || !strings.Contains(string(s2.Items[0]), `"a"`) || s2.EditPending {
		t.Fatalf("restore: items=%q pending=%v err=%v", s2.Items, s2.EditPending, err)
	}
}

func TestOutPathDoesNotWrapAtTurn1000(t *testing.T) {
	s := &Session{Dir: "d"}
	s.Meta.Turn = 0
	a := s.OutPath(1)
	s.Meta.Turn = 1000
	if b := s.OutPath(1); a == b {
		t.Fatalf("turn 1000 reuses %s", a)
	}
	s.Meta.Turn = 7
	if got := filepath.Base(s.OutPath(2)); got != "t007_c2.txt" {
		t.Fatalf("old names changed: %s", got)
	}
}

func TestOnlyOneWriterPerSession(t *testing.T) {
	home := t.TempDir()
	dir, _ := NewDir(home)
	a, _ := Open(dir)
	b, _ := Open(dir)
	if err := a.Lock(); err != nil {
		t.Fatal(err)
	}
	if err := a.Lock(); err != nil {
		t.Fatalf("locking twice must be harmless: %v", err)
	}
	if err := b.Lock(); !errors.Is(err, ErrInUse) {
		t.Fatalf("a second writer must be refused, got %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "acp_session.json"), []byte(`{"session_id":"x"}`), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "claude_session.json"), []byte(`{"session_id":"y"}`), 0o600)
	if err := a.Save(); err != nil { // the lock file does not get in the way of a session's files
		t.Fatal(err)
	}
	if err := Delete(home, dir); !errors.Is(err, ErrInUse) {
		t.Fatalf("a session in use must not be deleted, got %v", err)
	}
	dst, err := Fork(home, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, lockName)); err == nil {
		t.Fatal("a fork must not carry the lock file")
	}
	if _, err := os.Stat(filepath.Join(dst, "acp_session.json")); err == nil {
		t.Fatal("a fork must not share the original's agent conversation")
	}
	if _, err := os.Stat(filepath.Join(dst, "claude_session.json")); err == nil {
		t.Fatal("a fork must not share the original's Claude Code conversation")
	}
	a.Unlock()
	if err := b.Lock(); err != nil {
		t.Fatalf("after Unlock the session is free: %v", err)
	}
	b.Unlock()
	if err := Delete(home, dir); err != nil {
		t.Fatal(err)
	}
}

func TestMarkGoodReusesExactlyTheSavedBytes(t *testing.T) {
	s, e := Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	s.Items = []provider.Item{json.RawMessage(`{"role":"user","content":"accepted"}`)}
	if e = s.Save(); e != nil {
		t.Fatal(e)
	}
	saved, _ := os.ReadFile(s.transcriptPath())
	if e = os.WriteFile(s.transcriptPath(), []byte(`{"items":[]}`), 0o600); e != nil {
		t.Fatal(e)
	}
	if e = s.MarkGood(); e != nil {
		t.Fatal(e)
	}
	good, _ := os.ReadFile(filepath.Join(s.Dir, "transcript.last_good.json"))
	if string(good) != string(saved) {
		t.Fatal("adopted an unaccepted external edit as the recovery copy")
	}
	if s.savedBytes != nil {
		t.Fatal("retained an extra full transcript after MarkGood")
	}
}
