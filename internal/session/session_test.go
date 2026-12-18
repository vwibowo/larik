package session

import (
	"os"
	"path/filepath"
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
