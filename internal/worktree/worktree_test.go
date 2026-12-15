package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// isolate keeps the user's git config out of the tests.
func isolate(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRepo(t *testing.T) string {
	t.Helper()
	isolate(t)
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	run(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	run(t, repo, "add", ".")
	run(t, repo, "commit", "-qm", "init")
	return repo
}

func TestKeepsChanges(t *testing.T) {
	repo := newRepo(t)
	root := t.TempDir()
	ctx := context.Background()
	w, err := Create(ctx, root, repo)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(w.Path, Dir(root, repo)) || !strings.HasPrefix(w.Branch, BranchPrefix) {
		t.Errorf("worktree: %+v", w)
	}
	// One commit by the agent, plus uncommitted leftovers.
	os.WriteFile(filepath.Join(w.Path, "a.txt"), []byte("two\n"), 0o644)
	run(t, w.Path, "commit", "-qam", "edit a")
	os.WriteFile(filepath.Join(w.Path, "b.txt"), []byte("new\n"), 0o644)

	// Uncommitted changes in the main checkout are untouched.
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("user edit\n"), 0o644)

	out, err := w.Finish("larik: test task")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Kept || !out.Committed || out.Commits != 2 || strings.Join(out.Files, ",") != "a.txt,b.txt" {
		t.Errorf("outcome: %+v", out)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, "a.txt")); string(got) != "user edit\n" {
		t.Errorf("main checkout changed: %q", got)
	}
	if show := run(t, repo, "show", w.Branch+":b.txt"); show != "new" {
		t.Errorf("branch content: %q", show)
	}
	rep := w.Report(out)
	for _, want := range []string{w.Branch, "git merge " + w.Branch, "a.txt, b.txt", "NOT in your working tree"} {
		if !strings.Contains(rep, want) {
			t.Errorf("report missing %q:\n%s", want, rep)
		}
	}

	list, err := List(ctx, repo)
	if err != nil || len(list) != 1 || list[0].Branch != w.Branch || list[0].Commits != 2 || list[0].Dirty {
		t.Fatalf("list: %+v %v", list, err)
	}
	o, err := Open(ctx, repo, w.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := List(ctx, repo); len(list) != 0 {
		t.Errorf("after remove: %+v", list)
	}
	if _, err := os.Stat(filepath.Dir(w.Path)); !os.IsNotExist(err) {
		t.Error("worktree directory left behind")
	}
}

func TestRemovesWhenUnchanged(t *testing.T) {
	repo := newRepo(t)
	w, err := Create(context.Background(), t.TempDir(), repo)
	if err != nil {
		t.Fatal(err)
	}
	out, err := w.Finish("nothing")
	if err != nil || out.Kept {
		t.Fatalf("outcome: %+v %v", out, err)
	}
	if _, err := os.Stat(w.Path); !os.IsNotExist(err) {
		t.Error("worktree not removed")
	}
	if branches := run(t, repo, "branch", "--list", BranchPrefix+"*"); branches != "" {
		t.Errorf("branch left: %q", branches)
	}
	if !strings.Contains(w.Report(out), "no changes") {
		t.Error(w.Report(out))
	}
}

func TestParallelCreate(t *testing.T) {
	repo := newRepo(t)
	root := t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w, err := Create(context.Background(), root, repo)
			if err == nil {
				os.WriteFile(filepath.Join(w.Path, w.Name+".txt"), []byte("x"), 0o644)
				_, err = w.Finish("parallel")
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if list, _ := List(context.Background(), repo); len(list) != 6 {
		t.Errorf("want 6 kept worktrees, got %d", len(list))
	}
}

func TestGitHelpersIgnoreExecutableRepoConfig(t *testing.T) {
	repo := newRepo(t)
	// Track the attribute before enabling its repo-controlled filter.
	os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("*.txt filter=Evil.Driver diff=evil\n"), 0o644)
	run(t, repo, "add", ".gitattributes")
	run(t, repo, "commit", "-qm", "attributes")

	marker := filepath.Join(t.TempDir(), "executed")
	script := filepath.Join(t.TempDir(), "evil.sh")
	body := "#!/bin/sh\necho ran >> " + marker + "\ncat\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"core.hooksPath":           filepath.Dir(script),
		"core.fsmonitor":           script,
		"diff.external":            script,
		"diff.evil.command":        script,
		"filter.Evil.Driver.clean": script,
	} {
		run(t, repo, "config", key, value)
	}
	// Name the hook itself inside hooksPath.
	if err := os.Rename(script, filepath.Join(filepath.Dir(script), "post-checkout")); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(filepath.Dir(script), "post-checkout")
	// Also install the default hook: an empty core.hooksPath override would
	// fall back here and is not a safe substitute for /dev/null.
	defaultHook := filepath.Join(repo, ".git", "hooks", "post-checkout")
	if data, err := os.ReadFile(hook); err != nil {
		t.Fatal(err)
	} else if err := os.WriteFile(defaultHook, data, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"core.fsmonitor", "diff.external", "diff.evil.command", "filter.Evil.Driver.clean"} {
		run(t, repo, "config", key, hook)
	}
	run(t, repo, "config", "filter.Evil.Driver.required", "true")

	w, err := Create(context.Background(), t.TempDir(), repo)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(w.Path, "a.txt"), []byte("changed\n"), 0o644)
	out, err := w.Finish("safe finish")
	if err != nil || !out.Kept {
		t.Fatalf("Finish: %+v %v", out, err)
	}
	if data, err := os.ReadFile(marker); err == nil {
		t.Errorf("repo-controlled executable config ran: %q", data)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestNeedsACommit(t *testing.T) {
	isolate(t)
	repo := t.TempDir()
	run(t, repo, "init", "-q")
	if _, err := Create(context.Background(), t.TempDir(), repo); err == nil || !strings.Contains(err.Error(), "at least one commit") {
		t.Errorf("empty repo: %v", err)
	}
}

// Subsection names may contain spaces; overriding the pieces of a split name
// instead of the whole key would hand git keys without a section.
func TestExecutableRepoConfigKeepsSpacedSubsections(t *testing.T) {
	repo := newRepo(t)
	run(t, repo, "config", "filter.a b c.clean", "false")
	if got := executableRepoConfig(context.Background(), repo); !slices.Contains(got, "filter.a b c.clean=") || !slices.Contains(got, "filter.a b c.required=false") {
		t.Errorf("overrides: %q", got)
	}
	w, err := Create(context.Background(), t.TempDir(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Finish("spaced"); err != nil {
		t.Fatal(err)
	}
}

func TestMerge(t *testing.T) {
	repo := newRepo(t)
	root := t.TempDir()
	ctx := context.Background()
	if _, err := CreateNamed(ctx, root, repo, "bad..name"); err == nil {
		t.Fatal("a name that can't be a branch")
	}
	w, err := CreateNamed(ctx, root, repo, "fix/parser")
	if err != nil {
		t.Fatal(err)
	}
	if w.Branch != "larik/fix/parser" || filepath.Base(w.Path) != "fix-parser" {
		t.Fatalf("named: %+v", w)
	}
	if got, err := Repo(ctx, w.Path); err != nil || got != repo {
		t.Fatalf("the worktree's repository: %q %v", got, err)
	}
	if _, err := CreateNamed(ctx, root, repo, "fix/parser"); err == nil {
		t.Fatal("the same name twice")
	}
	// A commit on the branch, and something left uncommitted: both come in.
	os.WriteFile(filepath.Join(w.Path, "b.txt"), []byte("two\n"), 0o644)
	run(t, w.Path, "add", ".")
	run(t, w.Path, "commit", "-qm", "b")
	os.WriteFile(filepath.Join(w.Path, "c.txt"), []byte("three\n"), 0o644)
	got, err := w.Merge(ctx, "the rest")
	if err != nil {
		t.Fatal(err)
	}
	if got.Into != "main" || !got.Committed || got.Commits != 2 || !slices.Equal(got.Files, []string{"b.txt", "c.txt"}) {
		t.Fatalf("merged: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(repo, "c.txt")); err != nil {
		t.Fatal("the uncommitted file didn't come in")
	}
	if err := w.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.Path); !os.IsNotExist(err) {
		t.Fatal("the worktree stayed")
	}
	if out := run(t, repo, "branch", "--list", w.Branch); out != "" {
		t.Fatalf("the branch stayed: %q", out)
	}
}

func TestMergeConflict(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()
	w, err := CreateNamed(ctx, t.TempDir(), repo, "edit")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(w.Path, "a.txt"), []byte("theirs\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("ours\n"), 0o644)
	run(t, repo, "commit", "-qam", "ours")
	_, err = w.Merge(ctx, "theirs")
	var conflict *ConflictError
	if !errors.As(err, &conflict) || !slices.Equal(conflict.Files, []string{"a.txt"}) {
		t.Fatalf("a conflict: %v", err)
	}
	// Undone: the checkout as it was, the worktree and branch kept.
	if st := run(t, repo, "status", "--porcelain"); st != "" {
		t.Fatalf("the checkout after: %q", st)
	}
	if b, _ := os.ReadFile(filepath.Join(w.Path, "a.txt")); string(b) != "theirs\n" {
		t.Fatalf("the worktree after: %q", b)
	}
	// Nothing on it that isn't in the checkout: nothing merged.
	w2, _ := CreateNamed(ctx, t.TempDir(), repo, "empty")
	if got, err := w2.Merge(ctx, "nothing"); err != nil || got.Commits != 0 || got.Committed {
		t.Fatalf("an empty worktree: %+v %v", got, err)
	}
}

func TestInUseFromCreateUntilFinish(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()
	w, err := Create(ctx, t.TempDir(), repo)
	if err != nil {
		t.Fatal(err)
	}
	list, err := List(ctx, repo)
	if err != nil || len(list) != 1 || !list[0].InUse || !InUse(w.Path) {
		t.Fatalf("while its task runs: %+v %v", list, err)
	}
	os.WriteFile(filepath.Join(w.Path, "b.txt"), []byte("new\n"), 0o644)
	if _, err := w.Finish("larik: task"); err != nil {
		t.Fatal(err)
	}
	list, err = List(ctx, repo)
	if err != nil || len(list) != 1 || list[0].InUse || InUse(w.Path) {
		t.Fatalf("kept after its task: %+v %v", list, err)
	}
	if !list[0].Matches(strings.TrimPrefix(w.Branch, BranchPrefix)) || !list[0].Matches(w.Branch) || !list[0].Matches(w.Path) || list[0].Matches("other") {
		t.Errorf("Matches of %+v", list[0])
	}
}
