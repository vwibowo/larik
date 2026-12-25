package desktop

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"

	filespane "larik/internal/desktop/plugins/files"
)

func TestFilesDirsHintedReloadsLoadedFoldersUnderTheHint(t *testing.T) {
	root := "/r"
	dirs := map[string]*filespane.Directory{
		"/r":       {Loaded: true},
		"/r/a":     {Loaded: true},
		"/r/a/b":   {Loaded: true},
		"/r/c":     {Loaded: true},
		"/r/a/new": {}, // not loaded: nothing shows it yet
	}
	got := filesDirsHinted(root, dirs, []string{"a"})
	slices.Sort(got)
	if !slices.Equal(got, []string{"/r/a", "/r/a/b"}) {
		t.Fatalf("hint a reloads %v", got)
	}
	if got := filesDirsHinted(root, dirs, []string{"."}); len(got) != 4 {
		t.Fatalf("hint . reloads %v, want every loaded folder", got)
	}
	if !filesUnwatched("x/node_modules", true) || !filesUnwatched(".git", true) || filesUnwatched("src", true) {
		t.Fatal("wrong folders left out of the watch")
	}
}

// TestFilesTreeWatchHintsAtNewFile checks the watch the tree uses tells
// of a file made in a folder, off the main thread as Desktop starts it.
func TestFilesTreeWatchHintsAtNewFile(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "sub"), 0o755)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	w, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{Recursive: true, HintsOnly: true, Ignore: filesUnwatched})
	if err != nil {
		t.Skipf("no file events here: %v", err)
	}
	defer w.Close()
	os.WriteFile(filepath.Join(root, "sub", "new.txt"), []byte("x"), 0o644)
	events, err := w.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]*filespane.Directory{filepath.Join(root, "sub"): {Loaded: true}}
	var hints []string
	for _, ev := range events {
		hints = append(hints, ev.Path)
	}
	if got := filesDirsHinted(root, dirs, hints); len(got) != 1 {
		t.Fatalf("events %+v do not reach the folder", events)
	}
}

func TestOpenFileFromSystemUsesFilesPaneOrNewTab(t *testing.T) {
	sidebarTestPrefs(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	file := filepath.Join(root, "docs", "notes.md")
	os.WriteFile(file, []byte("# notes\n"), 0o644)
	a := &App{}
	a.newTab(t.TempDir())
	a.openFileFromSystem(file)
	if len(a.tabs) != 2 {
		t.Fatalf("%d tabs, want a new Files tab", len(a.tabs))
	}
	p := a.tab().Focus
	f := p.filesState()
	if f == nil || f.Root != filepath.Dir(file) || f.Selected != file {
		t.Fatalf("new Files tab: %+v", f)
	}
	// A second file in the same folder goes to that pane.
	other := filepath.Join(root, "docs", "b.txt")
	os.WriteFile(other, []byte("b\n"), 0o644)
	a.active = 0
	a.openFileFromSystem(other)
	if len(a.tabs) != 2 || a.tab().Focus != p || f.Selected != other {
		t.Fatalf("second file: %d tabs, selected %q", len(a.tabs), f.Selected)
	}
}
