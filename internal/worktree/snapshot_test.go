package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotPreservesDirtyParentAndReportsOnlyChildDelta(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()
	head := run(t, repo, "rev-parse", "HEAD")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("dirty parent\n"), 0644)
	os.WriteFile(filepath.Join(repo, "new.txt"), []byte("untracked parent\n"), 0644)
	w, err := Create(ctx, t.TempDir(), repo)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Remove(ctx)
	base, err := w.Snapshot(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(w.Path, "a.txt")); string(b) != "dirty parent\n" {
		t.Fatal("dirty content lost")
	}
	if b, _ := os.ReadFile(filepath.Join(w.Path, "new.txt")); string(b) != "untracked parent\n" {
		t.Fatal("untracked content lost")
	}
	os.WriteFile(filepath.Join(w.Path, "a.txt"), []byte("child change\n"), 0644)
	patch, err := w.Patch(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(patch, "-dirty parent") || strings.Contains(patch, "new.txt") {
		t.Fatalf("wrong baseline: %s", patch)
	}
	if got := run(t, repo, "rev-parse", "HEAD"); got != head {
		t.Fatal("created a commit")
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "a.txt")); string(b) != "dirty parent\n" {
		t.Fatal("modified parent")
	}
}
