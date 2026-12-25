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
