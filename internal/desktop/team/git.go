package team

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// gitTimeout bounds every git command, so a hung repository (a network
// mount, a lock) can't stall the dispatcher.
const gitTimeout = 30 * time.Second

// git runs git in dir and returns its trimmed output.
func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// Never wait on a password prompt or an editor.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], clip(msg, 300))
	}
	return strings.TrimSpace(out.String()), nil
}

// RepoRoot is the root of the git repository dir is in, or "" when it is
// in none.
func RepoRoot(dir string) string {
	root, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	return root
}

// repoDirty tells that a repository has changes not committed, files not
// yet tracked included.
func repoDirty(root string) (bool, error) {
	out, err := git(root, "status", "--porcelain", "--untracked-files=normal")
	return out != "", err
}

// currentBranch is the branch checked out, or "" on a detached HEAD.
func currentBranch(root string) string {
	out, err := git(root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return out
}

func branchExists(root, name string) bool {
	_, err := git(root, "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	return err == nil
}

// defaultBranch is the branch new work starts from: the one origin's HEAD
// names, else main or master, else the one checked out.
func defaultBranch(root string) string {
	if out, err := git(root, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if name, ok := strings.CutPrefix(out, "origin/"); ok && branchExists(root, name) {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if branchExists(root, name) {
			return name
		}
	}
	return currentBranch(root)
}

// prepareBranch checks out branch in root, making it from base when it is
// new. The repository must be clean, so nobody's work is carried over. It
// returns the branch that was checked out before.
func prepareBranch(root, branch, base string) (prev string, err error) {
	dirty, err := repoDirty(root)
	if err != nil {
		return "", err
	}
	if dirty {
		return "", errDirty
	}
	prev = currentBranch(root)
	if prev == "" {
		// A detached HEAD: go back to the commit.
		if prev, err = git(root, "rev-parse", "HEAD"); err != nil {
			return "", err
		}
	}
	if branchExists(root, branch) {
		_, err = git(root, "switch", "--quiet", branch)
	} else {
		if base == "" {
			return prev, errors.New("the repository has no branch to start from")
		}
		_, err = git(root, "switch", "--quiet", "--create", branch, base)
	}
	return prev, err
}

var errDirty = errors.New("the repository has changes that are not committed; commit or stash them, then retry")

// restoreBranch goes back to prev once a task is over, when the task left
// nothing uncommitted. It tells whether it could.
func restoreBranch(root, prev string) (bool, error) {
	if prev == "" {
		return true, nil
	}
	dirty, err := repoDirty(root)
	if err != nil {
		return false, err
	}
	if dirty {
		return false, nil
	}
	if isCommitID(prev) && !branchExists(root, prev) {
		_, err = git(root, "switch", "--quiet", "--detach", prev)
	} else {
		_, err = git(root, "switch", "--quiet", prev)
	}
	return err == nil, err
}

// isCommitID tells a full commit hash, as prepareBranch keeps for a
// detached HEAD.
func isCommitID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// branchSummary is what a branch holds that base doesn't: its commits, a
// line each, and the size of its diff.
func branchSummary(root, base, branch string) string {
	if base == "" || branch == "" {
		return ""
	}
	log, err := git(root, "log", "--oneline", "--no-decorate", "--max-count=20", base+".."+branch)
	if err != nil {
		return ""
	}
	if log == "" {
		return "no commits"
	}
	stat, _ := git(root, "diff", "--shortstat", base+"..."+branch)
	if stat != "" {
		return log + "\n" + stat
	}
	return log
}

// BranchName is the branch of a task: larik/task-<id>-<slug of title>.
func BranchName(id int, title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
		switch {
		case ok:
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return fmt.Sprintf("larik/task-%d", id)
	}
	return fmt.Sprintf("larik/task-%d-%s", id, slug)
}
