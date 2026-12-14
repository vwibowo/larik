// Package tools implements the built-in tools the agent can call.
package tools

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"larik/internal/llm"
	"larik/internal/pathpolicy"
	"larik/internal/textutil"
)

// Result is what a tool returns to the model. Display is an optional
// richer rendering for the UI (e.g. a diff) that the model never sees.
type Result struct {
	Content string
	IsError bool
	Display string
	// Hunks places a file change in the file, so the UI can number its lines.
	Hunks []textutil.Hunk
	// Changes are the files a shell command changed, for the UI.
	Changes []textutil.FileChange
	// Images go to the model with Content: image blocks, base64, and the
	// document blocks of a PDF read whole (see llm.ImageBlocks).
	Images []llm.Block
}

type Tool interface {
	Spec() llm.ToolSpec
	// ReadOnly tools never modify state; they may run in parallel and are
	// allowed in plan mode.
	ReadOnly() bool
	Run(ctx context.Context, env *Env, input json.RawMessage) Result
}

// InputValidator is implemented by tools whose arguments the model only
// knows from a schema the API doesn't enforce (MCP tools, above all when
// reached through call_tool). The agent checks the input before asking for
// permission, so a malformed call is rejected without bothering the user.
type InputValidator interface {
	ValidateInput(input json.RawMessage) error
}

// Env is the shared state tools operate in.
type Env struct {
	Cwd string

	// BeforeWrite is called with the absolute path before a file is modified,
	// so checkpoints can snapshot it.
	BeforeWrite func(path string) error
	// WillWrite, if set, is told a file is about to change, so the browser
	// can keep the pages it has open.
	WillWrite func()
	// RecordOriginal, if set, keeps a file's original state for undo when a
	// change is found only afterwards (a shell command's; see shelltrack.go).
	RecordOriginal func(path string, existed bool, data []byte, mode os.FileMode) error

	// Diagnostics, if set, returns compiler/linter feedback for a file just
	// written (from language servers); it's appended to edit/write results.
	Diagnostics func(ctx context.Context, path string) string
	// Touch, if set, is told about files the agent reads (to warm up LSP).
	Touch func(path string)
	// AcceptsDocument, if set, reports whether the model's provider can be
	// sent a document of mediaType, so read can return a PDF whole.
	AcceptsDocument func(mediaType string) bool

	// SecretPaths are files or directory trees built-in read/search tools must
	// not expose. Symlinks resolving into one of these paths are protected too.
	SecretPaths []string
	// SecretEnv names credential variables bash commands must not inherit.
	SecretEnv []string
	// SanitizeEnv overrides the default scrubber, including personal passthrough rules.
	SanitizeEnv func([]string) []string
	// RawOutputDir is a private directory beside the session transcript.
	RawOutputDir string
	TokenSaver   *atomic.Bool
	// KeepTruncatedBashOutput retains exact output when the preview is truncated,
	// even if token-saver filtering is disabled.
	KeepTruncatedBashOutput bool
	// DisableRawOutputTool suppresses captures and hints intended for raw_output.
	DisableRawOutputTool bool

	mu    sync.Mutex
	reads map[string]readMark // path -> its state when last read
	// repo is the git top-level directory containing Cwd, once found; a
	// command can create a repository, so not finding one isn't kept.
	repo string
	// dirtyCache holds the already-changed files read before the last
	// shell command, by absolute path, so the next command re-reads only
	// those whose size, mode or modification time has moved since.
	dirtyCache map[string]fileState
	// shown records the reads whose output is in the model's context, so
	// reading the same unchanged lines again can answer in a line. The
	// agent forgets them when that context goes (ForgetShown), and turns
	// this off where it can't tell (NoReadDedup).
	shown       map[shownKey]readMark
	NoReadDedup atomic.Bool
}

type shownKey struct {
	path          string
	offset, limit int
}

// ForgetShown drops the record of reads the model has seen: its context
// was replaced (compaction, /clear, a restored session).
func (e *Env) ForgetShown() {
	e.mu.Lock()
	e.shown = nil
	e.mu.Unlock()
}

func NewEnv(cwd string) *Env { return &Env{Cwd: cwd, reads: map[string]readMark{}} }

// readAllowed reports whether path is outside Larik's credential paths. It
// checks both lexical paths and resolved symlinks. SecretPaths is immutable
// after an Env is handed to tools.
func (e *Env) readAllowed(path string) bool {
	return e.readFilter()(path)
}

// readFilter resolves the immutable secret roots once per search, rather than
// repeating their symlink lookups for every candidate file.
func (e *Env) readFilter() func(string) bool {
	if e == nil || len(e.SecretPaths) == 0 {
		return func(string) bool { return true }
	}
	plain, resolved := e.secretRoots()
	return func(path string) bool {
		path = e.Abs(path)
		if insideAny(path, plain) {
			return false
		}
		return !insideAny(resolveReadPath(path), resolved)
	}
}

func (e *Env) secretRoots() (plain, resolved []string) {
	for _, path := range e.SecretPaths {
		path = e.Abs(path)
		plain = append(plain, path)
		resolved = append(resolved, resolveReadPath(path))
	}
	return plain, resolved
}

// Resolve existing ancestors too: sign-in files may not exist yet, while
// their configuration directory is already reached through a symlink.
func resolveReadPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolveReadPath(parent), filepath.Base(path))
}

// ripgrep does not follow symlinks encountered inside a tree. Once the root
// itself is allowed, its fast content search is safe unless it contains a
// protected root (lexically or through resolved ancestor paths).
func (e *Env) searchNeedsFilter(root string) bool {
	plain, resolved := e.secretRoots()
	actual := resolveReadPath(root)
	for i := range plain {
		if insideAny(plain[i], []string{root}) || insideAny(resolved[i], []string{actual}) {
			return true
		}
	}
	return false
}

func insideAny(path string, roots []string) bool {
	// Be conservative on case-insensitive filesystems too.
	path = strings.ToLower(filepath.Clean(path))
	for _, root := range roots {
		root = strings.ToLower(filepath.Clean(root))
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (e *Env) commandEnv(current []string) []string {
	env := quietEnv(current)
	if e.SanitizeEnv != nil {
		return e.SanitizeEnv(env)
	}
	return ScrubEnv(env, e.SecretEnv, nil)
}

// ScrubEnv filters credential variables before launching a shell command.
// Passthrough names are selected from personal settings.
func ScrubEnv(env, secret, passthrough []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(name)
		if upper == "BASH_ENV" || upper == "ENV" || strings.HasPrefix(upper, "BASH_FUNC_") {
			continue
		}
		credential := slices.Contains(secret, name) || strings.HasSuffix(upper, "_API_KEY") ||
			strings.HasSuffix(upper, "_AUTH_TOKEN") || strings.HasSuffix(upper, "_ACCESS_TOKEN")
		if credential && !slices.Contains(passthrough, name) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// WriteFile writes bytes to a project path using the same freshness,
// checkpointing, and path-boundary rules as the built-in file tools.
func (e *Env) WriteFile(path string, data []byte) error {
	if e == nil {
		return fmt.Errorf("file writes need a tool environment")
	}
	path = e.Abs(path)
	root, rel, err := e.writeRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := e.checkFresh(path); err != nil {
		return err
	}
	_, statErr := root.Stat(rel)
	if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if err := e.beforeWrite(path); err != nil {
		return fmt.Errorf("cannot checkpoint %s: %w", path, err)
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return err
	}
	if err := replaceFile(root, rel, data); err != nil {
		return err
	}
	e.markRead(path)
	return nil
}

// readMark is a file's modification time and size when it was read. Size
// catches a change within the file system's timestamp granularity.
type readMark struct {
	mod  time.Time
	size int64
}

// Abs resolves p against the working directory.
func (e *Env) Abs(p string) string {
	if p == "" {
		return e.Cwd
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(e.Cwd, p)
}

func (e *Env) markRead(path string) {
	if fi, err := os.Stat(path); err == nil {
		e.mu.Lock()
		e.reads[path] = readMark{fi.ModTime(), fi.Size()}
		e.mu.Unlock()
	}
}

// ErrStale reports that a write was refused because the file's current content
// was never read. Tools whose output isn't text, such as a screenshot, use it
// to suggest another path instead of telling the model to read a JPEG.
var ErrStale = errors.New("the file was not read before writing")

// stale carries a freshness message that errors.Is recognizes as ErrStale,
// without the sentinel's own text being appended to what the model reads.
type stale struct{ error }

func (stale) Unwrap() error { return ErrStale }

// checkFresh ensures an existing file was read and hasn't changed since, so
// the model never overwrites content it hasn't seen.
func (e *Env) checkFresh(path string) error {
	fi, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	e.mu.Lock()
	seen, ok := e.reads[path]
	e.mu.Unlock()
	if !ok {
		return stale{fmt.Errorf("%s exists but has not been read yet; read it first", path)}
	}
	if !fi.ModTime().Equal(seen.mod) || fi.Size() != seen.size {
		return stale{fmt.Errorf("%s was modified since it was last read; read it again", path)}
	}
	return nil
}

func (e *Env) beforeWrite(path string) error {
	if e.WillWrite != nil {
		e.WillWrite()
	}
	if e.BeforeWrite != nil {
		return e.BeforeWrite(path)
	}
	return nil
}

func (e *Env) writeRoot(path string) (*os.Root, string, error) {
	rel, err := pathpolicy.WritePath(e.Cwd, path)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(e.Cwd)
	return root, rel, err
}

// replaceFile writes a sibling temporary file and renames it over the target.
// Replacing the directory entry avoids modifying a hard-linked file outside
// the project and avoids following a target symlink installed during the write.
func replaceFile(root *os.Root, rel string, data []byte) error {
	mode := os.FileMode(0o644)
	if fi, err := root.Stat(rel); err == nil {
		mode = fi.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(rel), ".larik-write-"+hex.EncodeToString(nonce[:]))
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	var n int
	if n, err = f.Write(data); err != nil || n != len(data) {
		f.Close()
		if err == nil {
			return io.ErrShortWrite
		}
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = root.Chmod(tmp, mode); err != nil {
		return err
	}
	return root.Rename(tmp, rel)
}

func errorf(format string, args ...any) Result {
	return Result{Content: fmt.Sprintf(format, args...), IsError: true}
}

func decode[T any](input json.RawMessage) (T, error) {
	var v T
	if len(input) == 0 {
		return v, fmt.Errorf("INVALID_JSON: tool input was missing or malformed")
	}
	if err := json.Unmarshal(input, &v); err != nil {
		return v, fmt.Errorf("INVALID_JSON: %v", err)
	}
	return v, nil
}

func schema(s string) json.RawMessage { return json.RawMessage(s) }

// Registry is an ordered tool set.
type Registry struct {
	list   []Tool
	byName map[string]Tool
	// specs are taken once, when the registry is built for a fresh
	// context: tool descriptions are part of the cached prompt prefix, so
	// a tool whose description depends on config (the task tool's model
	// roles) must not change it mid-context.
	specs []llm.ToolSpec
	// deferred tools are in byName but not in list or specs: the model
	// reaches them through tool_search and call_tool (see deferred.go).
	deferred      []Tool
	deferredNames map[string]bool
}

func NewRegistry(ts ...Tool) *Registry {
	r := &Registry{byName: map[string]Tool{}}
	for _, t := range ts {
		spec := t.Spec()
		r.list = append(r.list, t)
		r.specs = append(r.specs, spec)
		r.byName[spec.Name] = t
	}
	return r
}

// With returns a new registry with ts appended.
func (r *Registry) With(ts ...Tool) *Registry {
	nr := NewRegistry(append(append([]Tool(nil), r.list...), ts...)...)
	nr.deferred, nr.deferredNames = r.deferred, r.deferredNames
	for _, t := range r.deferred {
		nr.byName[t.Spec().Name] = t
	}
	return nr
}

// Builtin returns the specialized file tools of the retired default suite.
// The Bash-first core doesn't offer them; `larik bench --as` still runs a
// subagent role with them.
func Builtin() []Tool {
	return []Tool{Read{}, Write{}, WriteFiles{}, Edit{}, Bash{}, RawOutput{}, Grep{}, Glob{}, TodoWrite{}, MultiEdit{}, NotebookEdit{}}
}

// Default returns a registry of the Builtin tools.
func Default() *Registry { return NewRegistry(Builtin()...) }

func (r *Registry) Get(name string) (Tool, bool) { t, ok := r.byName[name]; return t, ok }

// Specs returns the tool specs as they were when the registry was built.
func (r *Registry) Specs() []llm.ToolSpec {
	return append([]llm.ToolSpec(nil), r.specs...)
}

// afterWrite appends diagnostics for a modified file to a tool result.
func (e *Env) afterWrite(ctx context.Context, path string, res Result) Result {
	if e.Diagnostics == nil || res.IsError {
		return res
	}
	if d := e.Diagnostics(ctx, path); d != "" {
		res.Content += "\n\n" + d
	}
	return res
}

// ConcurrencySafe marks tools that aren't read-only (they still need
// permission) but can safely run in parallel with other such calls.
type ConcurrencySafe interface {
	ConcurrencySafe() bool
}

// Parallel reports whether a tool may run alongside other parallel calls.
func Parallel(t Tool) bool {
	if t.ReadOnly() {
		return true
	}
	c, ok := t.(ConcurrencySafe)
	return ok && c.ConcurrencySafe()
}

// RewriteFile changes an existing file through the same checks as edit:
// the project boundary and protected paths, an undo snapshot and an
// atomic replace. fn gets the current content and returns the new. It
// skips edit's read-before-write check, so callers must derive the
// change from the content fn is given (a language server's code action,
// computed on the file as it is now).
func (e *Env) RewriteFile(path string, fn func(old []byte) ([]byte, error)) error {
	path = e.Abs(path)
	root, rel, err := e.writeRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := root.ReadFile(rel)
	if err != nil {
		return err
	}
	updated, err := fn(data)
	if err != nil {
		return err
	}
	if string(updated) == string(data) {
		return nil
	}
	if _, err := pathpolicy.WritePath(e.Cwd, path); err != nil {
		return err
	}
	if err := e.beforeWrite(path); err != nil {
		return fmt.Errorf("cannot checkpoint %s: %w", path, err)
	}
	if err := replaceFile(root, rel, updated); err != nil {
		return err
	}
	e.markRead(path)
	return nil
}
