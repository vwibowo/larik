// Package worktree gives subagents isolated git worktrees: a separate
// checkout on its own branch, so parallel agents can't clobber each other
// or the user's working tree.
package worktree

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BranchPrefix names the branches Larik creates.
const BranchPrefix = "larik/"

// Worktree is a checkout created for one task.
type Worktree struct {
	Name   string // task-xxxxxx
	Path   string
	Branch string
	Base   string // commit it started from
	Repo   string // main repository root
}

// Outcome is what Finish did with a worktree.
type Outcome struct {
	Kept      bool
	Committed bool     // uncommitted changes were committed on the branch
	Commits   int      // commits on the branch since Base
	Files     []string // files changed since Base
	Warning   string   // e.g. leftovers that could not be committed
}

// repoLocks serializes git operations that touch shared repository state
// (branch refs, worktree metadata) when tasks start or end in parallel.
var repoLocks sync.Map // repo root -> *sync.Mutex

func lock(repo string) func() {
	m, _ := repoLocks.LoadOrStore(repo, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// active holds the paths of worktrees whose task is still running in this
// process, from Create until Finish or Remove, so that a clean worktree
// a task has just started in isn't taken for a leftover.
var active sync.Map // path -> struct{}

// InUse reports whether a task of this process is still working in the
// worktree at path.
func InUse(path string) bool {
	used := false
	active.Range(func(k, _ any) bool {
		used = samePath(k.(string), path)
		return !used
	})
	return used
}

// Dir is where worktrees of repo live under root (the data dir).
func Dir(root, repo string) string {
	slug := strings.NewReplacer("/", "-", "\\", "-", ":", "").Replace(strings.Trim(repo, "/"))
	return filepath.Join(root, slug)
}

// Create adds a worktree of repo at HEAD on a new branch.
func Create(ctx context.Context, root, repo string) (*Worktree, error) {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return CreateNamed(ctx, root, repo, "task-"+hex.EncodeToString(b))
}

// CreateNamed adds a worktree of repo at HEAD on a new branch named
// BranchPrefix+name, in root's folder for repo; a slash in name becomes
// a dash in the folder's name.
func CreateNamed(ctx context.Context, root, repo, name string) (*Worktree, error) {
	base, err := git(ctx, repo, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return nil, errors.New("worktree isolation needs a repository with at least one commit")
	}
	w := &Worktree{Name: name, Branch: BranchPrefix + name, Base: base, Repo: repo}
	if _, err := git(ctx, repo, "check-ref-format", "--branch", w.Branch); err != nil {
		return nil, fmt.Errorf("%q can't name a branch", name)
	}
	w.Path = filepath.Join(Dir(root, repo), strings.ReplaceAll(name, "/", "-"))
	if _, err := os.Lstat(w.Path); err == nil {
		return nil, fmt.Errorf("a worktree named %q is there already", name)
	}
	if err := os.MkdirAll(filepath.Dir(w.Path), 0o700); err != nil {
		return nil, err
	}
	unlock := lock(repo)
	defer unlock()
	if _, err := git(ctx, repo, "worktree", "add", "--quiet", "-b", w.Branch, w.Path, base); err != nil {
		return nil, fmt.Errorf("creating worktree: %w", err)
	}
	active.Store(w.Path, struct{}{})
	return w, nil
}

// Repo is the main repository of the checkout dir is in: the one a
// linked worktree was made from, or the checkout's own top level.
func Repo(ctx context.Context, dir string) (string, error) {
	common, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", errors.New("not in a git repository")
	}
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common), nil
	}
	return git(ctx, dir, "rev-parse", "--show-toplevel") // a bare repository's worktree
}

// Finish commits any leftover changes on the worktree's branch, then
// removes the worktree and branch if nothing changed, or keeps both.
func (w *Worktree) Finish(message string) (Outcome, error) {
	// The task's own context may be cancelled; finishing must still run.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	defer active.Delete(w.Path) // kept or removed, its task is done
	var out Outcome

	committed, err := w.commitAll(ctx, message)
	var cerr commitError
	switch {
	case errors.As(err, &cerr):
		out.Warning = "could not commit the remaining changes: " + cerr.err.Error()
	case err != nil:
		return out, err
	}
	out.Committed = committed

	count, err := git(ctx, w.Path, "rev-list", "--count", w.Base+"..HEAD")
	if err != nil {
		return out, err
	}
	out.Commits, _ = strconv.Atoi(count)
	if files, err := git(ctx, w.Path, "diff", "--no-ext-diff", "--name-only", w.Base, "HEAD"); err == nil && files != "" {
		out.Files = strings.Split(files, "\n")
	}
	if out.Commits > 0 || out.Warning != "" {
		out.Kept = true
		return out, nil
	}
	return out, w.Remove(ctx)
}

// commitError is a commit that failed, as against git failing to say
// what there is to commit.
type commitError struct{ err error }

func (e commitError) Error() string { return e.err.Error() }

// commitAll commits whatever is uncommitted in the worktree on its
// branch, and reports whether there was anything.
func (w *Worktree) commitAll(ctx context.Context, message string) (bool, error) {
	status, err := git(ctx, w.Path, "status", "--porcelain")
	if err != nil || status == "" {
		return false, err
	}
	if _, err := git(ctx, w.Path, "add", "-A"); err != nil {
		return false, err
	}
	args := []string{"commit", "--quiet", "--no-verify", "-m", message}
	if _, err := git(ctx, w.Path, args...); err != nil {
		// No identity configured: commit under a Larik one instead.
		if _, err2 := git(ctx, w.Path, append(larikIdentity, args...)...); err2 != nil {
			return false, commitError{err}
		}
	}
	return true, nil
}

// larikIdentity commits as Larik where git has no identity of yours.
var larikIdentity = []string{"-c", "user.name=Larik", "-c", "user.email=larik@localhost"}

// Merged is what Merge brought in.
type Merged struct {
	Into      string   // the branch checked out in the repository
	Committed bool     // uncommitted changes were committed on the worktree's branch first
	Commits   int      // commits the branch had that Into didn't
	Files     []string // files those changed
}

// ConflictError is a merge that conflicted, and was undone.
type ConflictError struct {
	Branch, Into string
	Files        []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("merging %s into %s conflicts in %s; nothing was merged", e.Branch, e.Into, strings.Join(e.Files, ", "))
}

// Merge brings the worktree's work into the branch checked out in the
// repository: what's uncommitted in it is committed on its branch with
// message, and the branch is merged in. The worktree stays, for Remove
// once whatever runs in it has stopped. A merge that conflicts is undone,
// with a ConflictError, and one git refuses, for changes in the checkout
// that it would overwrite, fails as git says.
func (w *Worktree) Merge(ctx context.Context, message string) (Merged, error) {
	var out Merged
	into, err := git(ctx, w.Repo, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return out, errors.New("the repository's checkout isn't on a branch to merge into")
	}
	out.Into = into
	if out.Committed, err = w.commitAll(ctx, message); err != nil {
		return out, fmt.Errorf("committing what's uncommitted in the worktree: %w", err)
	}
	if n, err := git(ctx, w.Repo, "rev-list", "--count", "HEAD.."+w.Branch); err == nil {
		out.Commits, _ = strconv.Atoi(n)
	}
	if out.Commits > 0 {
		if files, err := git(ctx, w.Repo, "diff", "--no-ext-diff", "--name-only", "HEAD..."+w.Branch); err == nil && files != "" {
			out.Files = strings.Split(files, "\n")
		}
		if err := w.mergeIn(ctx, into); err != nil {
			return out, err
		}
	}
	return out, nil
}

// mergeIn merges the branch into the repository's checkout, undoing a
// merge that conflicts.
func (w *Worktree) mergeIn(ctx context.Context, into string) error {
	unlock := lock(w.Repo)
	defer unlock()
	args := []string{"merge", "--quiet", "--no-edit", w.Branch}
	if _, err := git(ctx, w.Repo, "var", "GIT_COMMITTER_IDENT"); err != nil {
		args = append(larikIdentity, args...) // a merge commit needs one
	}
	_, err := git(ctx, w.Repo, args...)
	if err == nil {
		return nil
	}
	if _, merging := git(ctx, w.Repo, "rev-parse", "--quiet", "--verify", "MERGE_HEAD"); merging != nil {
		return err // refused before it began
	}
	conflict := &ConflictError{Branch: w.Branch, Into: into}
	if files, err := git(ctx, w.Repo, "diff", "--name-only", "--diff-filter=U"); err == nil && files != "" {
		conflict.Files = strings.Split(files, "\n")
	}
	if _, err := git(ctx, w.Repo, "merge", "--abort"); err != nil {
		return fmt.Errorf("%v, and undoing it failed: %w", conflict, err)
	}
	return conflict
}

// Remove deletes the worktree and its branch.
func (w *Worktree) Remove(ctx context.Context) error {
	active.Delete(w.Path)
	unlock := lock(w.Repo)
	defer unlock()
	if _, err := git(ctx, w.Repo, "worktree", "remove", "--force", w.Path); err != nil {
		return err
	}
	_, err := git(ctx, w.Repo, "branch", "-D", w.Branch)
	os.Remove(filepath.Dir(w.Path)) // the per-repository dir, once empty
	return err
}

// Report describes an outcome for the agent that delegated the task.
func (w *Worktree) Report(o Outcome) string {
	if !o.Kept {
		return "[worktree] The subagent made no changes; its worktree was removed."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[worktree] The subagent worked in an isolated git worktree. Its changes are on branch %s (%d commit(s) on top of %s), NOT in your working tree.",
		w.Branch, o.Commits, short(w.Base))
	if len(o.Files) > 0 {
		files := o.Files
		more := ""
		if len(files) > 20 {
			files, more = files[:20], fmt.Sprintf(" and %d more", len(o.Files)-20)
		}
		fmt.Fprintf(&b, "\nFiles changed: %s%s.", strings.Join(files, ", "), more)
	}
	if o.Warning != "" {
		fmt.Fprintf(&b, "\nWarning: %s. The worktree at %s still has them.", o.Warning, w.Path)
	}
	fmt.Fprintf(&b, "\nReview with `git diff %s...%s`, then bring the changes in with `git merge %s` (or `git cherry-pick`). "+
		"The worktree is at %s; when done, clean up with `git worktree remove %s && git branch -D %s`.",
		short(w.Base), w.Branch, w.Branch, w.Path, w.Path, w.Branch)
	return b.String()
}

// Info describes an existing Larik worktree.
type Info struct {
	Path    string
	Branch  string
	Commits int // ahead of the repository's HEAD
	Dirty   bool
	InUse   bool // a task of this process is still working in it (see InUse)
}

// Matches reports whether name names the worktree: its branch, with or
// without BranchPrefix, its folder's name, or its path.
func (in Info) Matches(name string) bool {
	return in.Branch == name || in.Branch == BranchPrefix+name || filepath.Base(in.Path) == name || samePath(in.Path, name)
}

// List returns Larik-created worktrees of repo.
func List(ctx context.Context, repo string) ([]Info, error) {
	out, err := git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []Info
	var cur Info
	flush := func() {
		if strings.HasPrefix(cur.Branch, BranchPrefix) {
			if n, err := git(ctx, repo, "rev-list", "--count", "HEAD.."+cur.Branch); err == nil {
				cur.Commits, _ = strconv.Atoi(n)
			}
			if st, err := git(ctx, cur.Path, "status", "--porcelain"); err == nil && st != "" {
				cur.Dirty = true
			}
			cur.InUse = InUse(cur.Path)
			list = append(list, cur)
		}
		cur = Info{}
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur.Path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch refs/heads/"):
			cur.Branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	flush()
	return list, nil
}

// Open returns the Larik worktree of repo with the given name, branch or
// path.
func Open(ctx context.Context, repo, name string) (*Worktree, error) {
	list, err := List(ctx, repo)
	if err != nil {
		return nil, err
	}
	for _, in := range list {
		if in.Matches(name) {
			return &Worktree{Name: strings.TrimPrefix(in.Branch, BranchPrefix), Path: in.Path, Branch: in.Branch, Repo: repo}, nil
		}
	}
	return nil, fmt.Errorf("no Larik worktree %q", name)
}

// samePath reports whether a and b name the same folder, as git may
// keep one with symlinks resolved (/private/var for /var on macOS).
func samePath(a, b string) bool {
	if !filepath.IsAbs(b) {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

func short(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	// Larik runs these Git commands directly with repository-triggered
	// executable helpers disabled.
	gitArgs := []string{
		"-C", dir,
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "core.pager=cat",
		"-c", "diff.external=",
		"-c", "commit.gpgSign=false",
		"-c", "tag.gpgSign=false",
	}
	for _, override := range executableRepoConfig(ctx, dir) {
		gitArgs = append(gitArgs, "-c", override)
	}
	cmd := exec.CommandContext(ctx, "git", append(gitArgs, args...)...)
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	for _, arg := range args {
		if arg == "-z" || arg == "--binary" {
			s = string(out)
			break
		}
	}
	if err != nil {
		if s == "" {
			s = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], s)
	}
	return s, nil
}

// executableRepoConfig returns command-line overrides for local/worktree
// config whose values Git can execute. Querying config does not run those
// values; overriding each on the real invocation also covers named diff and
// filter drivers, whose names cannot be known in advance.
func executableRepoConfig(ctx context.Context, dir string) []string {
	const pattern = `^(core\.(fsmonitor|hookspath|sshcommand|editor|pager)|sequence\.editor|diff\.external|diff\..*\.(command|textconv)|filter\..*\.(clean|smudge|process)|merge\..*\.driver|gpg\..*\.program|gpg\.program|credential\..*\.helper|pager\..*)$`
	seen := map[string]bool{}
	var keys []string
	for _, scope := range []string{"--local", "--worktree"} {
		// NUL-terminated: subsection names may contain spaces and newlines.
		cmd := exec.CommandContext(ctx, "git", "-C", dir, "config", scope, "--includes", "--name-only", "-z", "--get-regexp", pattern)
		cmd.Env = gitEnv()
		out, err := cmd.Output()
		if err != nil {
			continue
		}
		for _, key := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
			if key == "" {
				continue
			}
			// These have deliberate safe values in git(), which an empty
			// override could accidentally weaken (an empty hooksPath means
			// Git's default hooks directory).
			switch strings.ToLower(key) {
			case "core.hookspath", "core.fsmonitor", "core.pager", "diff.external":
				continue
			}
			if !seen[key] {
				seen[key] = true
				keys = append(keys, key+"=")
			}
			if strings.HasPrefix(key, "filter.") {
				// Subsection names are case-sensitive and may contain dots.
				required := key[:strings.LastIndex(key, ".")] + ".required"
				if !seen[required] {
					seen[required] = true
					keys = append(keys, required+"=false")
				}
			}
		}
	}
	return keys
}

func gitEnv() []string {
	out := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if key == "GIT_DIR" || key == "GIT_WORK_TREE" || key == "GIT_COMMON_DIR" || key == "GIT_INDEX_FILE" || key == "GIT_OBJECT_DIRECTORY" || key == "GIT_ALTERNATE_OBJECT_DIRECTORIES" || key == "GIT_EXTERNAL_DIFF" || key == "GIT_CONFIG_PARAMETERS" || key == "GIT_CONFIG_COUNT" ||
			strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "GIT_TERMINAL_PROMPT=0")
}
