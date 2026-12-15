package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"larik/internal/worktree"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// worktreeRepo makes a repository with Larik worktrees left behind by
// subagents: merged (clean, nothing new), unmerged (a commit HEAD lacks)
// and dirty (an uncommitted file), plus one a task of this process is
// still working in.
func worktreeRepo(t *testing.T) (repo string, paths map[string]string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo, _ = filepath.EvalSymlinks(t.TempDir())
	gitIn(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-qm", "init")
	root, _ := filepath.EvalSymlinks(t.TempDir())
	paths = map[string]string{}
	for _, name := range []string{"merged", "unmerged", "dirty"} {
		paths[name] = filepath.Join(root, name)
		gitIn(t, repo, "worktree", "add", "-q", "-b", worktree.BranchPrefix+name, paths[name])
	}
	os.WriteFile(filepath.Join(paths["unmerged"], "a.txt"), []byte("two\n"), 0o644)
	gitIn(t, paths["unmerged"], "commit", "-qam", "edit")
	os.WriteFile(filepath.Join(paths["dirty"], "b.txt"), []byte("new\n"), 0o644)
	w, err := worktree.CreateNamed(context.Background(), root, repo, "busy")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Remove(context.Background()) })
	paths["busy"] = w.Path
	return repo, paths
}

// worktrees runs /worktrees with args, returning what it said and
// whether it failed.
func worktrees(m *model, args ...string) (string, bool) {
	var out string
	failed := false
	info := func(s string) tea.Cmd { out = s; return nil }
	fail := func(s string) tea.Cmd { out, failed = s, true; return nil }
	m.worktreesCommand(args, info, fail)
	return plain(out), failed
}

func branches(t *testing.T, repo string) []string {
	t.Helper()
	list, err := worktree.List(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, in := range list {
		names = append(names, strings.TrimPrefix(in.Branch, worktree.BranchPrefix))
	}
	slices.Sort(names)
	return names
}

func TestWorktreesRemoveKeepsWorkUnlessForced(t *testing.T) {
	repo, _ := worktreeRepo(t)
	m := testModelAt(t, repo, t.TempDir())

	out, _ := worktrees(m)
	if !strings.Contains(out, "a task is working here") || !strings.Contains(out, "uncommitted changes") {
		t.Errorf("list:\n%s", out)
	}

	// A refusal of one name removes none of the others.
	if out, failed := worktrees(m, "remove", "merged", "unmerged"); !failed || !strings.Contains(out, "1 commit(s) not in HEAD") || !strings.Contains(out, "--force") {
		t.Errorf("remove unmerged: failed=%v %q", failed, out)
	}
	if out, failed := worktrees(m, "remove", "dirty"); !failed || !strings.Contains(out, "uncommitted changes") {
		t.Errorf("remove dirty: failed=%v %q", failed, out)
	}
	if got := branches(t, repo); !slices.Equal(got, []string{"busy", "dirty", "merged", "unmerged"}) {
		t.Fatalf("after refusals: %v", got)
	}

	if out, failed := worktrees(m, "remove", "all", "--force"); !failed {
		t.Errorf("remove all --force ran: %q", out)
	}
	out, failed := worktrees(m, "remove", "all")
	if failed || !strings.Contains(out, "removed larik/merged") || !strings.Contains(out, "larik/unmerged: it has 1 commit(s)") ||
		!strings.Contains(out, "larik/dirty: it has uncommitted changes") || !strings.Contains(out, "larik/busy: a task is still working in it") {
		t.Errorf("remove all: failed=%v\n%s", failed, out)
	}
	if got := branches(t, repo); !slices.Equal(got, []string{"busy", "dirty", "unmerged"}) {
		t.Fatalf("after remove all: %v", got)
	}

	if out, failed := worktrees(m, "remove", "--force", "busy"); !failed || !strings.Contains(out, "a task is still working in it") {
		t.Errorf("force-remove busy: failed=%v %q", failed, out)
	}
	if out, failed := worktrees(m, "remove", "--force", "unmerged", "dirty"); failed {
		t.Errorf("force-remove: %q", out)
	}
	if got := branches(t, repo); !slices.Equal(got, []string{"busy"}) {
		t.Errorf("after force: %v", got)
	}
}

func TestWorktreesNeverRemovesTheSessionsOwn(t *testing.T) {
	repo, paths := worktreeRepo(t)
	// The session works in a subfolder of the clean, merged worktree.
	sub := filepath.Join(paths["merged"], "sub")
	os.Mkdir(sub, 0o755)
	m := testModelAt(t, sub, t.TempDir())

	if out, _ := worktrees(m); !strings.Contains(out, "this session works here") {
		t.Errorf("list:\n%s", out)
	}
	if out, failed := worktrees(m, "remove", "--force", "merged"); !failed || !strings.Contains(out, "this session works in it") {
		t.Errorf("force-remove own: failed=%v %q", failed, out)
	}
	out, _ := worktrees(m, "remove", "all")
	if !strings.Contains(out, "no worktrees removed") || !strings.Contains(out, "larik/merged: this session works in it") {
		t.Errorf("remove all:\n%s", out)
	}
	if got := branches(t, repo); !slices.Contains(got, "merged") {
		t.Errorf("own worktree removed: %v", got)
	}
}
