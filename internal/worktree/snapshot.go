package worktree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Snapshot seeds a task with the parent's working files, including uncommitted
// changes. The returned tree is an index tree, never a commit on a user branch.
func (w *Worktree) Snapshot(ctx context.Context, source string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "ls-files", "-co", "--exclude-standard", "-z")
	cmd.Dir = source
	cmd.Env = gitEnv()
	files, err := cmd.Output()
	if err != nil {
		return "", err
	}
	for _, name := range strings.Split(string(files), "\x00") {
		if name == "" {
			continue
		}
		src := filepath.Join(source, name)
		dst := filepath.Join(w.Path, name)
		info, err := os.Lstat(src)
		if os.IsNotExist(err) {
			if err = os.RemoveAll(dst); err != nil {
				return "", err
			}
			continue
		}
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", fmt.Errorf("submodule %s requires explicit setup", name)
		}
		if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, e := os.Readlink(src)
			if e != nil {
				return "", e
			}
			_ = os.Remove(dst)
			if e = os.Symlink(target, dst); e != nil {
				return "", e
			}
			continue
		}
		data, e := os.ReadFile(src)
		if e != nil {
			return "", e
		}
		if e = os.WriteFile(dst, data, info.Mode().Perm()); e != nil {
			return "", e
		}
	}
	if _, err = git(ctx, w.Path, "add", "-A"); err != nil {
		return "", err
	}
	return git(ctx, w.Path, "write-tree")
}

// Patch captures only child changes relative to its dirty-parent snapshot.
func (w *Worktree) Patch(ctx context.Context, base string) (string, error) {
	if _, err := git(ctx, w.Path, "add", "-A"); err != nil {
		return "", err
	}
	patch, err := git(ctx, w.Path, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--binary", base)
	return patch, err
}

// Lock serializes integrations with other Larik operations on shared Git state.
func Lock(repo string) func() { return lock(repo) }

func (w *Worktree) ChangedPaths(ctx context.Context, base string) ([]string, error) {
	text, e := git(ctx, w.Path, "diff", "--no-ext-diff", "--no-textconv", "--cached", "--name-only", "-z", base)
	if e != nil {
		return nil, e
	}
	var out []string
	for _, p := range strings.Split(text, "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

// ApplyPatch checks the whole patch before modifying worktree files, leaving
// the user's index untouched. Native Git commands ignore environment redirects.
func ApplyPatch(ctx context.Context, root, patch string) error {
	for _, args := range [][]string{{"--check", "-"}, {"-"}} {
		base := []string{"-C", root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "apply"}
		cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
		cmd.Env = gitEnv()
		cmd.Stdin = strings.NewReader(patch)
		if out, e := cmd.CombinedOutput(); e != nil {
			return fmt.Errorf("%s: %w", out, e)
		}
	}
	return nil
}
