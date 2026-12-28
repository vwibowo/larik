// Package trace writes a session's debug trace: sessions/<id>/trace.jsonl, an append-only log of typed events
// (tasks, model calls, tool calls, retries, permissions, compaction, timing phases) for the person to inspect with
// `larik trace`, which serves it to a browser. It is opt-in (config "trace"), written by larik only, never read by
// the model, and scrubbed of known secrets before anything reaches disk.
package trace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// File is the trace's name in a session directory; Rotated is the previous generation.
const (
	File    = "trace.jsonl"
	Rotated = "trace.1.jsonl"
)

// Levels. Meta records sizes, ids, outcomes and timings but no content; Full records content too.
const (
	Off  = "off"
	Meta = "meta"
	Full = "full"
)

// DefaultMaxMB is the size at which the trace rotates.
const DefaultMaxMB = 64

// Event is one line of trace.jsonl. Span pairs a "<kind>_start" with its "<kind>_end"; an end carries DurMS.
type Event struct {
	T       time.Time      `json:"t"`
	Task    string         `json:"task"`
	Type    string         `json:"type"`
	Span    string         `json:"span,omitempty"`
	Parent  string         `json:"parent,omitempty"` // the span this one runs inside (a worker's call inside its subagents tool)
	Step    int            `json:"step,omitempty"`
	Call    int            `json:"call,omitempty"`
	Attempt int            `json:"attempt,omitempty"`
	Worker  int            `json:"worker,omitempty"`
	DurMS   float64        `json:"dur_ms,omitempty"`
	Outcome string         `json:"outcome,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

// Writer appends events to one session's trace. A nil *Writer is valid and records nothing, so callers need no
// checks.
type Writer struct {
	mu      sync.Mutex
	dir     string
	level   string
	max     int64
	f       *os.File
	size    int64
	task    string
	spans   int
	secrets []string
	failed  bool
	prefix  string // span ids' prefix; another process appending to the same task uses its own
	noRot   bool   // an appending process never rotates: the owner does
}

// ValidLevel reports whether s is a level ("" means off).
func ValidLevel(s string) bool { return s == "" || s == Off || s == Meta || s == Full }

// Open starts a task's trace in dir. It returns nil when level is off. secrets are exact strings to scrub (API keys,
// header values); secret-looking environment variables are scrubbed too.
func Open(dir, level string, maxMB int, task string, secrets []string) (*Writer, error) {
	if level == "" || level == Off {
		return nil, nil
	}
	if level != Meta && level != Full {
		return nil, fmt.Errorf("trace level %q: use off, meta or full", level)
	}
	if maxMB <= 0 {
		maxMB = DefaultMaxMB
	}
	w := &Writer{dir: dir, level: level, max: int64(maxMB) << 20, task: task, secrets: collectSecrets(secrets)}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

// The environment a traced task gives its bash commands, so a larik they run (`larik mcp call`) appends its own
// events to the same trace, inside the command's span.
const (
	EnvPath   = "LARIK_TRACE"
	EnvTask   = "LARIK_TRACE_TASK"
	EnvLevel  = "LARIK_TRACE_LEVEL"
	EnvParent = "LARIK_TRACE_PARENT"
)

// Env is what to add to a command's environment: the trace to append to, or empty values when w is nil, so a
// trace inherited from an outer larik does not leak into this one's commands.
func (w *Writer) Env(parent string) []string {
	if w == nil {
		return []string{EnvPath + "=", EnvTask + "=", EnvLevel + "=", EnvParent + "="}
	}
	return []string{EnvPath + "=" + filepath.Join(w.dir, File), EnvTask + "=" + w.task, EnvLevel + "=" + w.level,
		EnvParent + "=" + parent}
}

// FromEnv opens the trace a parent larik handed down in the environment (see Env), for appending. It returns nil
// when there is none. The parent span is returned too. secrets are scrubbed as in Open.
func FromEnv(secrets []string) (*Writer, string) {
	path, task, level := os.Getenv(EnvPath), os.Getenv(EnvTask), os.Getenv(EnvLevel)
	if path == "" || task == "" || (level != Meta && level != Full) || filepath.Base(path) != File {
		return nil, ""
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return nil, "" // only ever appended to, never created: the owner made it
	}
	w := &Writer{dir: filepath.Dir(path), level: level, task: task, secrets: collectSecrets(secrets),
		prefix: fmt.Sprintf("%s.p%d", task, os.Getpid()), noRot: true}
	if w.open() != nil {
		return nil, ""
	}
	return w, os.Getenv(EnvParent)
}

func (w *Writer) open() error {
	f, err := os.OpenFile(filepath.Join(w.dir, File), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, st.Size()
	return nil
}

// Full reports whether content is recorded. False for a nil Writer.
func (w *Writer) Full() bool { return w != nil && w.level == Full }

// Level is the writer's level ("off" for nil).
func (w *Writer) Level() string {
	if w == nil {
		return Off
	}
	return w.level
}

// Task is the id of the task being traced.
func (w *Writer) Task() string {
	if w == nil {
		return ""
	}
	return w.task
}

// NewSpan returns a fresh span id within the task.
func (w *Writer) NewSpan() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.spans++
	if w.prefix != "" {
		return fmt.Sprintf("%s.%d", w.prefix, w.spans)
	}
	return fmt.Sprintf("%s.%d", w.task, w.spans)
}

// Emit writes one event. Content in Data is scrubbed; at level meta, string values longer than a short label are
// replaced by their length, so a meta trace carries no prompts, commands or outputs.
func (w *Writer) Emit(e Event) {
	if w == nil {
		return
	}
	if e.T.IsZero() {
		e.T = time.Now()
	}
	e.Task = w.task
	e.Data = w.clean(e.Data)
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	b = append(b, '\n')
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil || w.failed {
		return
	}
	if !w.noRot && w.size+int64(len(b)) > w.max && w.size > 0 {
		w.rotate()
		if w.f == nil {
			return
		}
	}
	n, err := w.f.Write(b)
	w.size += int64(n)
	if err != nil {
		w.failed = true // a full disk must not break the task; the trace just stops
	}
}

func (w *Writer) rotate() {
	w.f.Close()
	w.f = nil
	_ = os.Rename(filepath.Join(w.dir, File), filepath.Join(w.dir, Rotated))
	if w.open() != nil {
		w.failed = true
	}
}

// Close flushes and closes the file.
func (w *Writer) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

// metaKeep are the keys whose string values stay at level meta: labels, ids and outcomes, not content.
var metaKeep = map[string]bool{"name": true, "state": true, "reason": true, "purpose": true, "provider": true,
	"model": true, "api_type": true, "endpoint": true, "auth": true, "mode": true, "sandbox": true, "bash_env": true,
	"phase": true, "id": true, "parent": true, "code": true, "level": true, "version": true, "role": true,
	"finish": true, "kind": true, "answer": true, "workdir": true, "output_file": true, "archive": true,
	"server": true, "tool": true, "status": true}

func (w *Writer) clean(d map[string]any) map[string]any {
	if d == nil {
		return nil
	}
	out := make(map[string]any, len(d))
	for k, v := range d {
		out[k] = w.cleanValue(k, v)
	}
	return out
}

func (w *Writer) cleanValue(k string, v any) any {
	switch x := v.(type) {
	case string:
		if w.level == Meta && !metaKeep[k] {
			return map[string]int{"chars": len(x)}
		}
		return w.scrub(x)
	case json.RawMessage:
		if w.level == Meta {
			return map[string]int{"bytes": len(x)}
		}
		return json.RawMessage(w.scrubJSON(string(x)))
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = w.cleanValue(k, s)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = w.cleanValue(k, s)
		}
		return out
	case []map[string]any:
		out := make([]any, len(x))
		for i, m := range x {
			out[i] = w.clean(m)
		}
		return out
	case map[string]any:
		return w.clean(x)
	}
	return v
}

func (w *Writer) scrub(s string) string {
	for _, sec := range w.secrets {
		if strings.Contains(s, sec) {
			s = strings.ReplaceAll(s, sec, "[redacted]")
		}
	}
	return s
}

// scrubJSON redacts inside raw JSON; the result stays valid JSON because a secret is replaced inside its string.
func (w *Writer) scrubJSON(s string) string {
	out := w.scrub(s)
	if out != s && !json.Valid([]byte(out)) {
		b, _ := json.Marshal(out)
		return string(b)
	}
	return out
}

// secretName matches variable names that look like credentials (as bash_env "filter" would drop them).
func secretName(n string) bool {
	u := strings.ToUpper(n)
	for _, w := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "AUTH", "COOKIE", "SESSION"} {
		if strings.Contains(u, w) {
			return true
		}
	}
	return false
}

var (
	knownMu sync.Mutex
	known   []string
)

// AddSecret registers a value to redact from every trace this process writes (the API key a provider was built
// with, its header values). Registering is cheap and harmless for values that never appear.
func AddSecret(s ...string) {
	knownMu.Lock()
	known = append(known, s...)
	knownMu.Unlock()
}

func collectSecrets(extra []string) []string {
	knownMu.Lock()
	extra = append(append([]string(nil), extra...), known...)
	knownMu.Unlock()
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if len(s) >= 8 && !seen[s] { // short values ("1", "true") would redact ordinary text
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, s := range extra {
		add(s)
	}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && secretName(k) {
			add(v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) }) // longest first: no partial leftovers
	return out
}
