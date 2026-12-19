package snapshots

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type env struct {
	t    *testing.T
	work string
	s    *Snapshots
}

func newEnv(t *testing.T) *env {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	work, _ := filepath.EvalSymlinks(t.TempDir())
	return &env{t, work, New(t.TempDir(), t.TempDir(), work)}
}

func (e *env) write(name, text string) {
	e.t.Helper()
	p := filepath.Join(e.work, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) read(name string) string {
	b, err := os.ReadFile(filepath.Join(e.work, name))
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

// turn runs fn between a checkpoint and its finish.
func (e *env) turn(label string, fn func()) {
	e.t.Helper()
	c, err := e.s.Checkpoint(label)
	if err != nil || c == "" {
		e.t.Fatalf("checkpoint: %q %v", c, err)
	}
	fn()
	if err := e.s.Finish(c); err != nil {
		e.t.Fatal(err)
	}
}

func TestUndoRestoresModifiedAddedAndDeleted(t *testing.T) {
	e := newEnv(t)
	e.write("a.txt", "one\n")
	e.write("c.txt", "keep me\n")
	e.turn("t1", func() {
		e.write("a.txt", "two\n")
		e.write("sub/b.txt", "new\n")
		_ = os.Remove(filepath.Join(e.work, "c.txt"))
	})
	res, err := e.s.Undo()
	if err != nil {
		t.Fatal(err)
	}
	if e.read("a.txt") != "one\n" || e.read("c.txt") != "keep me\n" || e.read("sub/b.txt") != "<missing>" {
		t.Fatalf("a=%q c=%q b=%q res=%+v", e.read("a.txt"), e.read("c.txt"), e.read("sub/b.txt"), res)
	}
	if _, err := os.Stat(filepath.Join(e.work, "sub")); err == nil {
		t.Fatal("the empty folder the turn made should be removed")
	}
	if len(res.Restored) != 3 || len(res.Conflicts) != 0 {
		t.Fatalf("%+v", res)
	}
	if _, err := e.s.Undo(); err == nil || !strings.Contains(err.Error(), "nothing to undo") {
		t.Fatalf("second undo: %v", err)
	}
}

func TestUndoKeepsLaterEditsInOtherLines(t *testing.T) {
	e := newEnv(t)
	e.write("f.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n")
	e.turn("t", func() { e.write("f.txt", "l1\nCHANGED\nl3\nl4\nl5\nl6\nl7\nl8\n") })
	e.write("f.txt", "l1\nCHANGED\nl3\nl4\nl5\nl6\nl7\nMINE\n") // the person edits another line afterwards
	res, err := e.s.Undo()
	if err != nil {
		t.Fatal(err)
	}
	if want := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nMINE\n"; e.read("f.txt") != want || len(res.Kept) != 1 {
		t.Fatalf("%q %+v", e.read("f.txt"), res)
	}
}

func TestUndoLeavesConflictingEditsAlone(t *testing.T) {
	e := newEnv(t)
	e.write("f.txt", "x\n")
	e.turn("t", func() { e.write("f.txt", "agent\n") })
	e.write("f.txt", "person\n") // same line, after the turn
	res, err := e.s.Undo()
	if err != nil || e.read("f.txt") != "person\n" || len(res.Conflicts) != 1 {
		t.Fatalf("%q %+v %v", e.read("f.txt"), res, err)
	}
}

func TestUndoTakesBackOnlyTheLastTurn(t *testing.T) {
	e := newEnv(t)
	e.write("a.txt", "0\n")
	e.turn("t1", func() { e.write("a.txt", "1\n") })
	e.turn("t2", func() { e.write("a.txt", "2\n") })
	if _, err := e.s.Undo(); err != nil || e.read("a.txt") != "1\n" {
		t.Fatalf("%q %v", e.read("a.txt"), err)
	}
	if _, err := e.s.Undo(); err != nil || e.read("a.txt") != "0\n" {
		t.Fatalf("%q %v", e.read("a.txt"), err)
	}
}

func TestIgnoredAndLargeFilesAreLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.write(".gitignore", "secret.txt\n")
	e.write("secret.txt", "s1")
	e.turn("t", func() {
		e.write("secret.txt", "s2")
		e.write("big.bin", strings.Repeat("x", maxFile+10))
	})
	if _, err := e.s.Undo(); err != nil {
		t.Fatal(err)
	}
	if e.read("secret.txt") != "s2" || e.read("big.bin") == "<missing>" {
		t.Fatal("ignored and large files must not be restored or deleted")
	}
}

func TestNeverTouchesProjectRepo(t *testing.T) {
	e := newEnv(t)
	if out, err := exec.Command("git", "-C", e.work, "init", "-q").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	e.write("a.txt", "x")
	e.turn("t", func() { e.write("a.txt", "y") })
	out, _ := exec.Command("git", "-C", e.work, "status", "--porcelain").Output()
	if !strings.Contains(string(out), "a.txt") {
		t.Fatalf("project repo should see a.txt as untracked, got %q", out)
	}
	if b, _ := exec.Command("git", "-C", e.work, "log", "--oneline").CombinedOutput(); strings.Contains(string(b), "before") {
		t.Fatal("snapshot commits leaked into the project repo")
	}
}

func TestSafePathRefusesEscapes(t *testing.T) {
	e := newEnv(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(e.work, "link")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../x", "/etc/passwd", "link/x"} {
		if _, err := e.s.safePath(p); err == nil {
			t.Fatalf("%q should be refused", p)
		}
	}
}

func TestDisabledInHome(t *testing.T) {
	h, _ := os.UserHomeDir()
	s := New(t.TempDir(), t.TempDir(), h)
	if s.Disabled == "" {
		t.Fatal("undo must be off in the home directory")
	}
	if c, err := s.Checkpoint("x"); c != "" || err != nil {
		t.Fatal(c, err)
	}
}

// A second turn in the same workspace is refused an undo record while the first is running.
func TestOverlappingTurnsAreNotRecordedTogether(t *testing.T) {
	e := newEnv(t)
	other := New(e.s.gitDir[:strings.LastIndex(e.s.gitDir, "/snapshots/")], t.TempDir(), e.s.workdir)
	c1, err := e.s.Checkpoint("first")
	if err != nil || c1 == "" {
		t.Fatalf("first checkpoint: %q %v", c1, err)
	}
	if c2, err := other.Checkpoint("second"); err == nil || c2 != "" || other.Disabled == "" {
		t.Fatalf("overlapping checkpoint must be refused: %q %v", c2, err)
	}
	if err := e.s.Finish(c1); err != nil {
		t.Fatal(err)
	}
	if c3, err := other.Checkpoint("third"); err != nil || c3 == "" {
		t.Fatalf("after Finish the workspace is free: %q %v", c3, err)
	}
}
