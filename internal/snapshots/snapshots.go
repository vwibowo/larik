// Package snapshots gives each turn an undo. Every folder worked in has one private git repository under
// <home>/snapshots, whose work tree is the folder. Before a turn its files are committed there, after it they are
// committed again, and Undo takes back what the turn changed. Nothing is ever written to the project's own
// repository, index or branches. Files the project's .gitignore excludes are not snapshotted (nor restored).
package snapshots

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"larik-rook/internal/telemetry"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	timeout = 30 * time.Second
	// maxFile: a larger file is data or media, rarely what a turn edits, and copying it into every snapshot costs
	// seconds and disk. Once left out it stays out, so undo never mistakes it for a new file.
	maxFile = 1 << 20
)

// alwaysLeftOut is what can be made again.
var alwaysLeftOut = []string{"node_modules/", ".venv/", "venv/", "__pycache__/", "*.pyc", ".mypy_cache/",
	".pytest_cache/", ".ruff_cache/", ".tox/", ".DS_Store"}

// Entry is one turn's checkpoint.
type Entry struct {
	Commit  string  `json:"commit"` // files before the turn
	End     string  `json:"end,omitempty"`
	Label   string  `json:"label"`
	Time    float64 `json:"time"`
	EndTime float64 `json:"end_time,omitempty"`
	Undone  bool    `json:"undone,omitempty"`
}

// Result is what an undo did.
type Result struct {
	Label     string
	Restored  []string // taken back
	Kept      []string // taken back around edits made after the turn
	Conflicts []string // changed after the turn in the same places: left as they are
}

// Snapshots is the checkpoint store for one session in one folder.
type Snapshots struct {
	gitDir, index, workdir string
	mu                     sync.Mutex
	opCtx                  context.Context // protected by mu; shared across an aggregate snapshot operation
	// Disabled says why undo is unavailable (empty when it works).
	Disabled  string
	permanent bool
	turn      *os.File // holds the workspace's turn lock from Checkpoint until Finish
}

// New puts the repository for workdir under home/snapshots and the session's entries in sessionDir.
func New(home, sessionDir, workdir string) *Snapshots {
	abs, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		abs = workdir
	}
	sum := sha256.Sum256([]byte(abs))
	s := &Snapshots{
		gitDir:  filepath.Join(home, "snapshots", filepath.Base(abs)+"-"+hex.EncodeToString(sum[:])[:16]),
		index:   filepath.Join(sessionDir, "snapshots.json"),
		workdir: abs,
	}
	if h, err := os.UserHomeDir(); (err == nil && abs == h) || abs == "/" {
		s.Disabled, s.permanent = "undo is off when working directly in "+abs, true
	}
	return s
}

func (s *Snapshots) git(args ...string) (string, error) {
	return s.gitIn(s.workdir, args...)
}

func (s *Snapshots) gitIn(dir string, args ...string) (string, error) {
	ctx, cancel := s.operationBudget()
	defer cancel()
	full := append([]string{"-c", "core.fsmonitor=false", "-c", "core.quotePath=false", "--git-dir=" + s.gitDir,
		"--work-tree=" + s.workdir, "-c", "user.name=larik-rook", "-c", "user.email=larik-rook@localhost",
		"-c", "commit.gpgsign=false"}, args...)
	cleanupLocks := s.cancelledGitLocks()
	c := exec.CommandContext(ctx, "git", full...)
	c.Dir, c.Env = dir, cleanEnv()
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 250 * time.Millisecond
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	if errors.Is(err, exec.ErrNotFound) {
		s.permanent, s.Disabled = true, "git is not installed"
		return "", errors.New("git is not installed")
	}
	if ctx.Err() != nil {
		cleanupLocks()
		return "", fmt.Errorf("snapshot cancelled or exceeded its time budget: %w", ctx.Err())
	}
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return "", errors.New(clip(msg, 500))
	}
	return out.String(), nil
}

// cleanEnv drops GIT_* so a caller's GIT_DIR cannot redirect the private repository.
func cleanEnv() []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			env = append(env, e)
		}
	}
	return env
}

// lock serializes git across processes: the terminal and other sessions may work in the same folder.
func (s *Snapshots) lock() (func(), error) {
	if err := os.MkdirAll(s.gitDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.gitDir, "larik.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	ctx, cancel := s.operationBudget()
	defer cancel()
	done := telemetry.Start(ctx, "snapshot_lock")
	timer := time.NewTicker(10 * time.Millisecond)
	defer timer.Stop()
	for {
		if e := ctx.Err(); e != nil {
			f.Close()
			done(e)
			return nil, e
		}
		e := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if e == nil {
			done(nil)
			break
		}
		if !errors.Is(e, syscall.EWOULDBLOCK) && !errors.Is(e, syscall.EAGAIN) {
			f.Close()
			done(e)
			return nil, e
		}
		select {
		case <-ctx.Done():
			f.Close()
			done(ctx.Err())
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}

// commit snapshots the files as they are and returns the commit.
func (s *Snapshots) commit(message string) (string, error) {
	if _, err := os.Stat(filepath.Join(s.gitDir, "HEAD")); err != nil {
		if _, err := s.git("init", "-q"); err != nil {
			return "", err
		}
		_ = os.MkdirAll(filepath.Join(s.gitDir, "info"), 0o755)
		_ = os.WriteFile(filepath.Join(s.gitDir, "info", "exclude"), []byte(strings.Join(alwaysLeftOut, "\n")+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(s.gitDir, "workdir"), []byte(s.workdir+"\n"), 0o644)
		s.borrowObjects()
	}
	nested := s.leaveOutLarge()
	args := []string{"add", "-A", "--", "."}
	for _, p := range nested {
		args = append(args, ":(exclude,literal)"+strings.TrimRight(p, "/"))
	}
	if _, err := s.git(args...); err != nil {
		return "", err
	}
	if _, err := s.git("commit", "-q", "--allow-empty", "--no-verify", "-m", message); err != nil {
		return "", err
	}
	out, err := s.git("rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}

// borrowObjects reads the project's own objects instead of storing a copy (never written to).
func (s *Snapshots) borrowObjects() {
	ctx, cancel := s.operationBudget()
	defer cancel()
	c := exec.CommandContext(ctx, "git", "rev-parse", "--git-common-dir")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 250 * time.Millisecond
	c.Dir, c.Env = s.workdir, cleanEnv()
	out, err := c.Output()
	if err != nil {
		return
	}
	common := strings.TrimSpace(string(out))
	if !filepath.IsAbs(common) {
		common = filepath.Join(s.workdir, common)
	}
	objects := filepath.Join(common, "objects")
	if st, err := os.Stat(objects); err == nil && st.IsDir() {
		_ = os.MkdirAll(filepath.Join(s.gitDir, "objects", "info"), 0o755)
		_ = os.WriteFile(filepath.Join(s.gitDir, "objects", "info", "alternates"), []byte(objects+"\n"), 0o644)
	}
}

// leaveOutLarge excludes untracked files over maxFile for good, and returns untracked nested repositories
// (listed as "name/"), which cannot be added until they have a commit.
func (s *Snapshots) leaveOutLarge() (nested []string) {
	out, err := s.git("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil
	}
	var big []string
	for _, p := range strings.Split(out, "\x00") {
		if p == "" {
			continue
		}
		if strings.HasSuffix(p, "/") {
			nested = append(nested, p)
			continue
		}
		if st, err := os.Lstat(filepath.Join(s.workdir, p)); err == nil && st.Size() > maxFile {
			big = append(big, "/"+p)
		}
	}
	if len(big) > 0 {
		if f, err := os.OpenFile(filepath.Join(s.gitDir, "info", "exclude"), os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.WriteString(strings.Join(big, "\n") + "\n")
			f.Close()
		}
	}
	return nested
}

// Entries are this session's checkpoints, oldest first.
func (s *Snapshots) Entries() []Entry {
	b, err := os.ReadFile(s.index)
	if err != nil {
		return nil
	}
	var e []Entry
	_ = json.Unmarshal(b, &e)
	return e
}

func (s *Snapshots) save(e []Entry) error {
	b, _ := json.MarshalIndent(e, "", " ")
	tmp := s.index + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.index)
}

// acquireTurn takes the workspace's turn lock without waiting. Two turns that overlap in one workspace would each
// record the other's edits as their own, so the later one is refused an undo record instead.
func (s *Snapshots) acquireTurn() error {
	if err := os.MkdirAll(s.gitDir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.gitDir, "turn.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return errors.New("another turn is running in this workspace, so its edits cannot be told apart from this turn's")
		}
		return err
	}
	s.turn = f
	return nil
}

func (s *Snapshots) releaseTurn() {
	if s.turn != nil {
		_ = syscall.Flock(int(s.turn.Fd()), syscall.LOCK_UN)
		s.turn.Close()
		s.turn = nil
	}
}

// Checkpoint records the files before a turn and returns the commit ("" when undo is unavailable). On success the
// workspace's turn lock is held until Finish; on an error it is not held.
func (s *Snapshots) Checkpoint(label string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.CheckpointContext(ctx, label)
}
func (s *Snapshots) CheckpointContext(ctx context.Context, label string) (string, error) {
	if err := s.lockMu(ctx); err != nil {
		return "", err
	}
	defer s.mu.Unlock()
	old := s.opCtx
	s.opCtx = ctx
	defer func() { s.opCtx = old }()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.permanent {
		return "", nil
	}
	s.releaseTurn() // a turn that never finished must not block this one
	if err := s.acquireTurn(); err != nil {
		s.Disabled = "undo is off for this turn: " + err.Error()
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			s.releaseTurn()
		}
	}()
	unlock, err := s.lock()
	if err != nil {
		s.Disabled = "undo is off: " + err.Error()
		return "", err
	}
	defer unlock()
	c, err := s.commit("before: " + clip(label, 200))
	if err != nil {
		s.Disabled = "undo is off until the next checkpoint succeeds: " + err.Error()
		return "", err
	}
	s.Disabled = ""
	if err := s.save(append(s.Entries(), Entry{Commit: c, Label: clip(label, 200), Time: now()})); err != nil {
		return c, err
	}
	ok = true
	return c, nil
}

// Finish records the end of a turn, so undo cannot claim later edits as that turn's work.
func (s *Snapshots) Finish(commit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.FinishContext(ctx, commit)
}
func (s *Snapshots) FinishContext(ctx context.Context, commit string) error {
	if err := s.lockMu(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	old := s.opCtx
	s.opCtx = ctx
	defer func() { s.opCtx = old }()
	defer s.releaseTurn()
	if err := ctx.Err(); err != nil {
		return err
	}
	if commit == "" {
		return nil
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	end, err := s.commit("after")
	if err != nil {
		return err
	}
	es := s.Entries()
	for i := range es {
		if es[i].Commit == commit {
			es[i].End, es[i].EndTime = end, now()
		}
	}
	return s.save(es)
}

// CanUndo reports whether a finished, not yet undone turn exists.
func (s *Snapshots) CanUndo() bool {
	for _, e := range s.Entries() {
		if e.End != "" && !e.Undone {
			return true
		}
	}
	return false
}

// Undo takes back the newest finished turn that has not been undone.
func (s *Snapshots) Undo() (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Disabled != "" && s.permanent {
		return nil, errors.New(s.Disabled)
	}
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	es := s.Entries()
	idx := -1
	for i := len(es) - 1; i >= 0; i-- {
		if es[i].End != "" && !es[i].Undone {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, errors.New("nothing to undo")
	}
	e := es[idx]
	now, err := s.commit("before safe restore") // the files as they are, for the three-way comparison
	if err != nil {
		return nil, err
	}
	owned, err := s.changedPaths(e.Commit, e.End)
	if err != nil {
		return nil, err
	}
	trees := map[string]map[string]ver{}
	for _, c := range []string{now, e.Commit, e.End} {
		if trees[c], err = s.tree(c, owned); err != nil {
			return nil, err
		}
	}
	res := &Result{Label: e.Label}
	for _, p := range owned {
		before, after, cur := trees[e.Commit][p], trees[e.End][p], trees[now][p]
		switch {
		case before == after || cur == before:
			continue
		case cur == after:
			if err := s.apply(p, before); err != nil {
				res.Conflicts = append(res.Conflicts, p+" ("+err.Error()+")")
				continue
			}
			res.Restored = append(res.Restored, p)
		default: // changed since the turn: take the turn's change back around it when the lines do not overlap
			merged, ok := s.merge(cur, after, before)
			if !ok || before.mode == "" {
				res.Conflicts = append(res.Conflicts, p)
				continue
			}
			if err := s.writeFile(p, merged, cur.mode); err != nil {
				res.Conflicts = append(res.Conflicts, p+" ("+err.Error()+")")
				continue
			}
			res.Kept = append(res.Kept, p)
		}
	}
	es[idx].Undone = true
	return res, s.save(es)
}

// UndoFrom takes back every finished turn from the one that began at commit through the newest, newest first, so the
// files end up as they were before that turn. Turns already undone are skipped.
func (s *Snapshots) UndoFrom(commit string) (*Result, error) {
	total := &Result{}
	for {
		es := s.Entries()
		target := -1
		for i, e := range es {
			if e.Commit == commit {
				target = i
			}
		}
		if target < 0 {
			return total, errors.New("no checkpoint for that turn")
		}
		more := false
		for i := target; i < len(es); i++ {
			more = more || (es[i].End != "" && !es[i].Undone)
		}
		if !more {
			return total, nil
		}
		r, err := s.Undo()
		if err != nil {
			return total, err
		}
		if total.Label == "" {
			total.Label = r.Label
		}
		total.Restored = append(total.Restored, r.Restored...)
		total.Kept = append(total.Kept, r.Kept...)
		total.Conflicts = append(total.Conflicts, r.Conflicts...)
	}
}

// ver is a file's version in a commit: mode and object id; the zero value means no file.
type ver struct{ mode, oid string }

func (s *Snapshots) changedPaths(a, b string) ([]string, error) {
	out, err := s.git("diff", "--name-status", "--no-renames", "-z", a, b)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	var paths []string
	for i := 0; i+1 < len(parts); i += 2 {
		paths = append(paths, parts[i+1])
	}
	return paths, nil
}

func (s *Snapshots) tree(commit string, paths []string) (map[string]ver, error) {
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
	}
	found := map[string]ver{}
	for i := 0; i < len(paths); i += 200 {
		args := []string{"ls-tree", "-r", "-z", "--full-tree", commit, "--"}
		for _, p := range paths[i:min(i+200, len(paths))] {
			args = append(args, ":(literal)"+p)
		}
		out, err := s.git(args...)
		if err != nil {
			return nil, err
		}
		for _, row := range strings.Split(out, "\x00") {
			meta, path, ok := strings.Cut(row, "\t")
			if !ok || !want[path] {
				continue
			}
			f := strings.Fields(meta) // mode type oid
			if len(f) == 3 {
				found[path] = ver{f[0], f[2]}
			}
		}
	}
	return found, nil
}

func (s *Snapshots) blob(oid string) ([]byte, error) {
	out, err := s.git("cat-file", "blob", oid)
	return []byte(out), err
}

// merge applies the change from base to theirs onto ours; ok is false when they overlap or cannot be merged by line.
func (s *Snapshots) merge(ours, base, theirs ver) ([]byte, bool) {
	var texts [3][]byte
	for i, v := range []ver{ours, base, theirs} {
		if v.mode != "100644" && v.mode != "100755" {
			return nil, false
		}
		b, err := s.blob(v.oid)
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			return nil, false
		}
		texts[i] = b
	}
	dir, err := os.MkdirTemp("", "larik-merge-")
	if err != nil {
		return nil, false
	}
	defer os.RemoveAll(dir)
	var names []string
	for i, n := range []string{"current", "turn-end", "turn-start"} {
		p := filepath.Join(dir, n)
		if os.WriteFile(p, texts[i], 0o600) != nil {
			return nil, false
		}
		names = append(names, p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"merge-file", "-p"}, names...)...).Output()
	return out, err == nil
}

// safePath resolves rel inside the work tree and refuses anything that leaves it, including through symlinks.
func (s *Snapshots) safePath(rel string) (string, error) {
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(filepath.Clean(rel), "..") {
		return "", fmt.Errorf("path %q is outside the folder", rel)
	}
	full := filepath.Join(s.workdir, rel)
	parent := filepath.Dir(full)
	// Resolve the deepest existing ancestor: a symlinked directory must not lead out of the folder.
	for {
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			if r != s.workdir && !strings.HasPrefix(r, s.workdir+string(filepath.Separator)) {
				return "", fmt.Errorf("path %q leaves the folder through a link", rel)
			}
			break
		}
		if parent == s.workdir || parent == filepath.Dir(parent) {
			break
		}
		parent = filepath.Dir(parent)
	}
	return full, nil
}

// apply puts file p back to version v, or removes it when v is the zero value.
func (s *Snapshots) apply(p string, v ver) error {
	full, err := s.safePath(p)
	if err != nil {
		return err
	}
	switch v.mode {
	case "":
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return err
		}
		for d := filepath.Dir(full); d != s.workdir; d = filepath.Dir(d) { // empty folders the turn made
			if os.Remove(d) != nil {
				break
			}
		}
		return nil
	case "100644", "100755":
		b, err := s.blob(v.oid)
		if err != nil {
			return err
		}
		return s.writeFile(p, b, v.mode)
	case "120000":
		b, err := s.blob(v.oid)
		if err != nil {
			return err
		}
		_ = os.Remove(full)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.Symlink(string(b), full)
	}
	return fmt.Errorf("mode %s (a nested repository) is not restored", v.mode)
}

func (s *Snapshots) writeFile(p string, b []byte, mode string) error {
	full, err := s.safePath(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	perm := os.FileMode(0o644)
	if mode == "100755" {
		perm = 0o755
	}
	tmp := full + ".larik-tmp"
	if err := os.WriteFile(tmp, b, perm); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, full)
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Snapshots) operationContext() context.Context {
	if s.opCtx != nil {
		return s.opCtx
	}
	return context.Background()
}
func (s *Snapshots) lockMu(ctx context.Context) error {
	if s.mu.TryLock() {
		return nil
	}
	timer := time.NewTicker(10 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			if s.mu.TryLock() {
				return nil
			}
		}
	}
}

// Called while the private repository lock is held. Only remove lockfiles that
// did not exist before this Git process, after its process group has been reaped.
// Existing locks and locks in the user's project repository are never touched.
func (s *Snapshots) cancelledGitLocks() func() {
	paths := []string{filepath.Join(s.gitDir, "index.lock"), filepath.Join(s.gitDir, "HEAD.lock")}
	if head, e := os.ReadFile(filepath.Join(s.gitDir, "HEAD")); e == nil {
		ref := strings.TrimSpace(strings.TrimPrefix(string(head), "ref: "))
		if strings.HasPrefix(ref, "refs/") {
			clean := filepath.Clean(ref)
			if clean == ref && !strings.Contains(clean, "..") {
				paths = append(paths, filepath.Join(s.gitDir, clean+".lock"))
			}
		}
	}
	var absent []string
	for _, p := range paths {
		if _, e := os.Lstat(p); os.IsNotExist(e) {
			absent = append(absent, p)
		}
	}
	return func() {
		for _, p := range absent {
			_ = os.Remove(p)
		}
	}
}

func (s *Snapshots) operationBudget() (context.Context, context.CancelFunc) {
	if s.opCtx != nil {
		return context.WithCancel(s.opCtx)
	}
	return context.WithTimeout(context.Background(), timeout)
}
