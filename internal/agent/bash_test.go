package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunBash(t *testing.T) {
	dir := t.TempDir()
	out, err := RunBash(context.Background(), "echo hi; exit 3", dir, filepath.Join(dir, "o.txt"), 5*time.Second, 1000)
	if err != nil || !strings.HasPrefix(out, "hi\n[exit 3, ") {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestRunBashTimeoutKillsGroup(t *testing.T) {
	dir := t.TempDir()
	out, _ := RunBash(context.Background(), "sleep 30 & sleep 30", dir, filepath.Join(dir, "o.txt"), time.Second, 1000)
	if !strings.Contains(out, "killed after 1s timeout") {
		t.Fatalf("got %q", out)
	}
}

func TestTruncateMiddle(t *testing.T) {
	s := TruncateMiddle(strings.Repeat("a", 100), 20, "/x")
	if !strings.Contains(s, "80 chars omitted") || !strings.Contains(s, "/x") {
		t.Fatal(s)
	}
}
