// Package session persists conversations as append-only JSONL files.
//
// Every entry has an id and a parent id. Branches are separate files: Fork
// copies a prefix of a session into a new one that records its origin.
package session

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"larik/internal/filelock"
	"larik/internal/llm"
)

type EntryType string

const (
	EntryContext    EntryType = "context"
	EntryMeta       EntryType = "meta"
	EntryMessage    EntryType = "message"
	EntryCompaction EntryType = "compaction"
	EntryUsage      EntryType = "usage"      // spend not tied to a message, e.g. subagents
	EntryTask       EntryType = "task"       // a subagent task was started
	EntryRecovery   EntryType = "recovery"   // marks a torn line repaired on resume
	EntryDecision   EntryType = "decision"   // how a tool call was authorized, for audit
	EntryCodeState  EntryType = "code_state" // committed run_code store/load changes
)

type Entry struct {
	Context    []llm.Message    `json:"context,omitempty"`
	ID         string           `json:"id"`
	ParentID   string           `json:"parent_id,omitempty"`
	Type       EntryType        `json:"type"`
	Time       time.Time        `json:"ts"`
	Message    *llm.Message     `json:"message,omitempty"`
	Usage      *llm.Usage       `json:"usage,omitempty"`
	Summary    string           `json:"summary,omitempty"`
	Compaction *CompactionStats `json:"compaction,omitempty"`
	Model      string           `json:"model,omitempty"`  // EntryUsage
	Source     string           `json:"source,omitempty"` // "subagent" for delegated usage
	Meta       *Meta            `json:"meta,omitempty"`
	Decision   *Decision        `json:"decision,omitempty"`
	CodeState  *CodeStateChange `json:"code_state,omitempty"`
}

// CodeStateChange is one successful run_code script's transactional changes.
// Values are encoded JSON. A key in Delete is removed after Set is applied.
//
// Only sessions written before StatePath existed log Set and Delete; their
// entries still replay. A session now logs just the keys a script stored
// and deleted (Stored, Deleted), and keeps the values in StatePath.
type CodeStateChange struct {
	Set     map[string]json.RawMessage `json:"set,omitempty"`
	Delete  []string                   `json:"delete,omitempty"`
	Stored  []string                   `json:"stored,omitempty"`
	Deleted []string                   `json:"deleted,omitempty"`
}

// Decision records how one tool call was authorized: by a rule, a hook,
// the auto-mode check or the user. The call's input is in the assistant
// message that ToolID names, so it isn't repeated here. Replay ignores
// decisions; they exist so the transcript can answer who approved what
// without debug mode.
type Decision struct {
	ToolID string `json:"tool_id"`
	Tool   string `json:"tool"`
	Answer string `json:"answer"`           // e.g. "allow (rules or mode)", "deny (rule)", "allow", "deny"
	Reason string `json:"reason,omitempty"` // why, or the user's feedback
	Rule   string `json:"rule,omitempty"`   // the rule that would cover the call
	Mode   string `json:"mode,omitempty"`   // permission mode in force
}

// CompactionStats records the provider-reported input/output and estimated
// savings of one compaction. Older transcript entries omit it and remain valid.
type CompactionStats struct {
	Trigger      string `json:"trigger,omitempty"`
	BeforeTokens int    `json:"before_tokens"`
	AfterTokens  int    `json:"after_tokens"`
	SavedTokens  int    `json:"saved_tokens"`
	Estimated    bool   `json:"estimated"`
	Available    bool   `json:"available"`
	Inherited    bool   `json:"inherited,omitempty"` // copied only to preserve a fork's active context
}

type Meta struct {
	Cwd        string   `json:"cwd"`
	Provider   string   `json:"provider"`
	Model      string   `json:"model"`
	ToolAddons []string `json:"tools,omitempty"`
	// ForkOf is the session this one branched from, and ForkAt how many of
	// its messages were kept.
	ForkOf string `json:"fork_of,omitempty"`
	ForkAt int    `json:"fork_at,omitempty"`
}

type Session struct {
	ID   string
	Path string

	mu   sync.Mutex
	f    *os.File
	tip  string
	seq  int
	torn bool         // read saw an incomplete final line
	buf  bytes.Buffer // reused for each entry, written in one call
}

// Dir returns a collision-resistant sessions directory for a working directory.
func Dir(dataDir, cwd string) string {
	canonical := filepath.Clean(cwd)
	if resolved, err := filepath.EvalSymlinks(canonical); err == nil {
		canonical = resolved
	}
	hash := sha256.Sum256([]byte(canonical))
	return filepath.Join(dataDir, "sessions", fmt.Sprintf("%s-%x", filepath.Base(canonical), hash[:8]))
}

// RawDir holds exact shell output outside the model transcript.
func RawDir(sessionPath string) string { return strings.TrimSuffix(sessionPath, ".jsonl") + ".raw" }

// StatePath holds the session's current run_code store/load values. It is
// rewritten whole on each change, so its size stays within the store's
// limits however many scripts write to it.
func StatePath(sessionPath string) string {
	return strings.TrimSuffix(sessionPath, ".jsonl") + ".state.json"
}

// TraceDir is where debug mode records a session's trace.
func TraceDir(sessionPath string) string { return strings.TrimSuffix(sessionPath, ".jsonl") + ".trace" }

// RawPath maps an opaque tool-call ID to a path without allowing traversal.
func RawPath(sessionPath, toolID string) string {
	return filepath.Join(RawDir(sessionPath), RawName(toolID))
}

// RawName is a safe filename derived from an opaque tool-call ID.
func RawName(toolID string) string {
	h := sha256.Sum256([]byte(toolID))
	return hex.EncodeToString(h[:]) + ".out"
}

func newID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

// Create starts a new session file.
func Create(dir string, meta Meta) (*Session, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	id := newID()
	path := filepath.Join(dir, id+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	s := &Session{ID: id, Path: path, f: f}
	return s, s.append(Entry{Type: EntryMeta, Meta: &meta})
}

// State is what a loaded session reconstructs.
type State struct {
	Meta                   Meta
	Messages               []llm.Message // active context (after the latest compaction)
	All                    []llm.Message // full history for display
	AllTimes               []time.Time   // when each of All was written
	Usage                  llm.Usage
	Cost                   float64
	ByModel                map[string]llm.Usage // usage per model that served it
	Delegated              llm.Usage            // usage from subagents
	DelegatedCost          float64
	DelegatedTasks         int
	Compactions            int
	CompactionMeasurements int
	CompactionSavedTokens  int
	CodeState              map[string]json.RawMessage // run_code store/load values
}

func (st *State) addUsage(model string, u llm.Usage) {
	st.Usage.Add(u)
	st.Cost += llm.Lookup(model).Cost(u)
	if st.ByModel == nil {
		st.ByModel = map[string]llm.Usage{}
	}
	mu := st.ByModel[model]
	mu.Add(u)
	st.ByModel[model] = mu
}

// Open loads a session and reopens it for appending. Metadata checks run
// before any recovery entries are written.
func Open(path string, checkMeta ...func(Meta) error) (*Session, *State, error) {
	s := &Session{ID: strings.TrimSuffix(filepath.Base(path), ".jsonl"), Path: path}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, nil, err
	}
	s.f = f
	st, err := s.read()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	for _, check := range checkMeta {
		if err := check(st.Meta); err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	// After a crash the last line may be torn. End it, so the next entry
	// starts a line of its own instead of joining it and being lost too.
	if torn, err := endsTorn(path); err == nil && torn {
		if _, err := f.Write([]byte("\n")); err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	if s.torn {
		if err := s.append(Entry{Type: EntryRecovery}); err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	return s, st, nil
}

// endsTorn reports whether a non-empty file doesn't end in a newline.
func endsTorn(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return false, err
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, fi.Size()-1); err != nil {
		return false, err
	}
	return last[0] != '\n', nil
}

func lockFile(f *os.File) error {
	if err := filelock.Lock(f, true); err != nil {
		if filelock.Busy(err) {
			return fmt.Errorf("session %s is already open for writing in another process", f.Name())
		}
		return fmt.Errorf("locking session %s: %w", f.Name(), err)
	}
	return nil
}

// Load reads a session without opening it for writing, e.g. to show the
// history of a session another process (or Session) is appending to.
func Load(path string) (*State, error) {
	return (&Session{Path: path}).read()
}

// scanEntries accepts a torn final line only until Open repairs it with a
// recovery entry. An invalid line elsewhere is corruption, not a missing turn.
func scanEntries(path string, r io.Reader, visit func(Entry)) (bool, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 256*1024*1024)
	line, badLine := 0, 0
	var badErr error
	for sc.Scan() {
		line++
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			if badErr != nil {
				return false, fmt.Errorf("session line %d: %w", badLine, badErr)
			}
			badLine, badErr = line, err
			continue
		}
		if badErr != nil {
			if e.Type != EntryRecovery {
				return false, fmt.Errorf("session line %d: %w", badLine, badErr)
			}
			badErr = nil
		} else if e.Type == EntryRecovery {
			return false, fmt.Errorf("session line %d: unexpected recovery entry", line)
		}
		visit(e)
	}
	if err := sc.Err(); err != nil {
		return false, err
	}
	if badErr != nil {
		torn, err := endsTorn(path)
		if err != nil {
			return false, err
		}
		if !torn {
			return false, fmt.Errorf("session line %d: %w", badLine, badErr)
		}
		return true, nil
	}
	return false, nil
}

func (s *Session) read() (*State, error) {
	f, err := os.Open(s.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st := &State{}
	torn, err := scanEntries(s.Path, f, func(e Entry) {
		s.tip = e.ID
		s.seq++
		switch e.Type {
		case EntryMeta:
			if e.Meta != nil {
				st.Meta = *e.Meta
			}
		case EntryMessage:
			if e.Message == nil {
				return
			}
			st.Messages = llm.Append(st.Messages, *e.Message)
			st.All = append(st.All, *e.Message)
			st.AllTimes = append(st.AllTimes, e.Time)
			if e.Usage != nil {
				st.addUsage(e.Message.Model, *e.Usage)
			}
		case EntryUsage:
			if e.Usage != nil {
				st.addUsage(e.Model, *e.Usage)
				if e.Source == "subagent" {
					st.Delegated.Add(*e.Usage)
					st.DelegatedCost += llm.Lookup(e.Model).Cost(*e.Usage)
				}
			}
		case EntryTask:
			st.DelegatedTasks++
		case EntryCodeState:
			applyCodeState(&st.CodeState, e.CodeState)
		case EntryContext:
			st.Messages = e.Context
		case EntryCompaction:
			st.Messages = []llm.Message{CompactionMessage(e.Summary, s.Path)}
			if e.Compaction == nil || !e.Compaction.Inherited {
				st.Compactions++
			}
			if e.Compaction != nil && !e.Compaction.Inherited && e.Compaction.Available {
				st.CompactionMeasurements++
				st.CompactionSavedTokens += e.Compaction.SavedTokens
			}
		}
	})
	if err != nil {
		return nil, err
	}
	s.torn = torn
	// The state file, once there is one, is the state: it supersedes what
	// an older version logged.
	if state, ok, err := readStateFile(s.Path); err != nil {
		return nil, err
	} else if ok {
		st.CodeState = state
	}
	return st, nil
}

// readStateFile reads StatePath, reporting whether it exists.
func readStateFile(sessionPath string) (map[string]json.RawMessage, bool, error) {
	data, err := os.ReadFile(StatePath(sessionPath))
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, false, fmt.Errorf("run_code state %s: %w", StatePath(sessionPath), err)
	}
	return state, true, nil
}

// writeStateFile replaces StatePath with state, atomically, so a crash
// leaves the old state or the new one.
func writeStateFile(sessionPath string, state map[string]json.RawMessage) error {
	if state == nil {
		state = map[string]json.RawMessage{} // {} still supersedes the log
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	path := StatePath(sessionPath)
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o600)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// CompactionMessage is how a summary re-enters the context. When the
// transcript path is known, the model is told where to look up details
// the summary left out.
func CompactionMessage(summary, transcript string) llm.Message {
	text := "This session continues from an earlier conversation that was summarized to save context. Summary:\n\n" + summary
	if transcript != "" {
		text += "\n\nThe full transcript, including everything before this summary, is in " + transcript +
			" (JSONL, one entry per line). If you need an exact detail the summary left out, such as a command, an error message or a file path, search it with grep instead of guessing."
	}
	return llm.UserText(text)
}

func (s *Session) AppendMessage(m llm.Message, usage *llm.Usage) error {
	return s.append(Entry{Type: EntryMessage, Message: &m, Usage: usage})
}

// AppendUsage records spend that isn't part of this transcript.
func (s *Session) AppendUsage(model string, u llm.Usage) error {
	return s.append(Entry{Type: EntryUsage, Model: model, Usage: &u})
}

// AppendSubagentUsage records spend made by a delegated child.
func (s *Session) AppendSubagentUsage(model string, u llm.Usage) error {
	return s.append(Entry{Type: EntryUsage, Model: model, Source: "subagent", Usage: &u})
}

// AppendDecision records how a tool call was authorized.
func (s *Session) AppendDecision(d Decision) error {
	return s.append(Entry{Type: EntryDecision, Decision: &d})
}

// AppendTask records that a subagent task was started.
func (s *Session) AppendTask() error { return s.append(Entry{Type: EntryTask}) }

// SaveCodeState commits one successful script's store/load changes: it
// logs the keys the script changed, then replaces the state file with
// state, the whole state after them. Values are kept only in the state
// file, so the log grows by key names, not values. Neither happens if the
// log can't be written.
func (s *Session) SaveCodeState(state map[string]json.RawMessage, change CodeStateChange) error {
	marker := CodeStateChange{Deleted: change.Delete}
	for key := range change.Set {
		marker.Stored = append(marker.Stored, key)
	}
	sort.Strings(marker.Stored)
	if err := s.append(Entry{Type: EntryCodeState, CodeState: &marker}); err != nil {
		return err
	}
	return writeStateFile(s.Path, state)
}

func applyCodeState(state *map[string]json.RawMessage, change *CodeStateChange) {
	if change == nil {
		return
	}
	if *state == nil && len(change.Set) > 0 {
		*state = map[string]json.RawMessage{}
	}
	for key, value := range change.Set {
		(*state)[key] = append(json.RawMessage(nil), value...)
	}
	for _, key := range change.Delete {
		delete(*state, key)
	}
}

func (s *Session) AppendCompaction(summary string, stats ...CompactionStats) error {
	e := Entry{Type: EntryCompaction, Summary: summary}
	if len(stats) > 0 {
		e.Compaction = &stats[0]
	}
	return s.append(e)
}

func (s *Session) append(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return errors.New("session closed")
	}
	s.seq++
	e.ID = fmt.Sprintf("%s-%d", s.ID, s.seq)
	e.ParentID = s.tip
	e.Time = time.Now()
	// Unescaped <, > and & keep code and shell output greppable: the
	// compaction summary points the model at this file for exact details.
	s.buf.Reset()
	enc := json.NewEncoder(&s.buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e); err != nil {
		return err
	}
	if _, err := s.f.Write(s.buf.Bytes()); err != nil {
		return err
	}
	s.tip = e.ID
	return nil
}

func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}

type Info struct {
	ID       string
	Path     string
	Modified time.Time
	Title    string // first user prompt
	Name     string // the name given it, if any (see SetName)
	ForkOf   string // parent session id for branches
	Cwd      string // the directory the session ran in
	Model    string // "provider/model" it started with
}

// List returns sessions in dir, newest first.
func List(dir string) ([]Info, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	named := map[string]bool{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".name") {
			named[strings.TrimSuffix(e.Name(), ".name")] = true
		}
	}
	var out []Info
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, e.Name())
		sc := scanCached(path, fi)
		id := strings.TrimSuffix(e.Name(), ".jsonl")
		in := Info{ID: id, Path: path, Modified: fi.ModTime(), Title: sc.title, ForkOf: sc.forkOf, Cwd: sc.cwd, Model: sc.model}
		if named[id] {
			in.Name = readName(path)
		}
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out, nil
}

// Find resolves a session id (or unique prefix) in dir.
func Find(dir, id string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	var match string
	matches := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".jsonl")
		if name == id {
			return filepath.Join(dir, entry.Name()), nil
		}
		if strings.HasPrefix(name, id) {
			matches++
			match = entry.Name()
		}
	}
	switch matches {
	case 0:
		return "", fmt.Errorf("no session %q in %s", id, dir)
	case 1:
		return filepath.Join(dir, match), nil
	default:
		return "", fmt.Errorf("session id %q is ambiguous", id)
	}
}

// scan reads a session's title (first prompt) and fork origin.
// scanned is what scan found in a file, as of its size and mtime.
type scanned struct {
	size                      int64
	mod                       time.Time
	title, forkOf, cwd, model string
}

var (
	scanMu    sync.Mutex
	scanCache = map[string]scanned{}
)

// scanCached is scan, kept until the file changes: listing every project
// again, as the desktop's sidebar does every few seconds, then reads only
// the transcripts that grew.
func scanCached(path string, fi os.FileInfo) scanned {
	scanMu.Lock()
	s, ok := scanCache[path]
	scanMu.Unlock()
	if ok && s.size == fi.Size() && s.mod.Equal(fi.ModTime()) {
		return s
	}
	s = scan(path)
	s.size, s.mod = fi.Size(), fi.ModTime()
	scanMu.Lock()
	scanCache[path] = s
	scanMu.Unlock()
	return s
}

// scan reads the start of a session: its first prompt, as a title, and
// what its meta entry says.
func scan(path string) (s scanned) {
	f, err := os.Open(path)
	if err != nil {
		return s
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for i := 0; sc.Scan() && i < 50; i++ {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Type == EntryMeta && e.Meta != nil {
			s.forkOf, s.cwd = e.Meta.ForkOf, e.Meta.Cwd
			if e.Meta.Model != "" {
				s.model = e.Meta.Model
				if e.Meta.Provider != "" {
					s.model = e.Meta.Provider + "/" + e.Meta.Model
				}
			}
		}
		if e.Type == EntryMessage && e.Message != nil && IsPrompt(*e.Message) {
			t := strings.ReplaceAll(strings.TrimSpace(e.Message.Text()), "\n", " ")
			if len(t) > 80 {
				t = t[:77] + "..."
			}
			s.title = t
			return s
		}
	}
	return s
}

// IsPrompt reports whether m starts a turn: a user message with text and
// no tool results. Cutting a transcript just before one never leaves a
// tool call without its result. Messages Larik writes as the user
// (background task results, Stop-hook feedback) aren't prompts: they can
// arrive mid-turn, and there's nothing for the user to redo.
func IsPrompt(m llm.Message) bool {
	text := strings.TrimSpace(m.Text())
	if m.Role != llm.RoleUser || text == "" {
		return false
	}
	if strings.HasPrefix(text, "<task-notification ") || strings.HasPrefix(text, "<hook-feedback ") {
		return false
	}
	for _, b := range m.Blocks {
		if b.Type == llm.BlockToolResult {
			return false
		}
	}
	return true
}

// Prompts returns the indexes of the prompts in msgs.
func Prompts(msgs []llm.Message) []int {
	var out []int
	for i, m := range msgs {
		if IsPrompt(m) {
			out = append(out, i)
		}
	}
	return out
}

// Fork creates a new session in dir holding the first keep messages of
// the session at src (all of them if keep < 0). keep must fall on a turn
// boundary: the end, or the index of a prompt. Usage is not copied, so
// each branch reports only its own spend. The run_code state is the
// source's current state, wherever the branch is cut.
func Fork(dir, src string, keep int, configure ...func(*Meta) error) (*Session, *State, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var (
		meta    Meta
		entries []Entry
		msgs    []llm.Message
		state   map[string]json.RawMessage // the source's run_code state now
	)
	_, err = scanEntries(src, f, func(e Entry) {
		switch e.Type {
		case EntryMeta:
			if e.Meta != nil {
				meta = *e.Meta
			}
		case EntryMessage:
			if e.Message != nil {
				msgs = append(msgs, *e.Message)
				entries = append(entries, e)
			}
		case EntryContext:
			entries = append(entries, e)
		case EntryCompaction:
			entries = append(entries, e)
		case EntryCodeState:
			applyCodeState(&state, e.CodeState)
		}
	})
	if err != nil {
		return nil, nil, err
	}
	for _, apply := range configure {
		if err := apply(&meta); err != nil {
			return nil, nil, err
		}
	}
	if current, ok, err := readStateFile(src); err != nil {
		return nil, nil, err
	} else if ok {
		state = current
	}
	if keep < 0 {
		keep = len(msgs)
	}
	if keep > len(msgs) || (keep < len(msgs) && !IsPrompt(msgs[keep])) {
		return nil, nil, fmt.Errorf("can only branch before a prompt or at the end (message %d of %d)", keep, len(msgs))
	}

	meta.ForkOf = strings.TrimSuffix(filepath.Base(src), ".jsonl")
	meta.ForkAt = keep
	s, err := Create(dir, meta)
	if err != nil {
		return nil, nil, err
	}
	n := 0
	for _, e := range entries {
		if e.Type == EntryMessage {
			if n == keep {
				break
			}
			n++
			err = s.append(Entry{Type: EntryMessage, Message: e.Message})
		} else if e.Type == EntryContext {
			err = s.AppendContext(e.Context)
		} else {
			err = s.append(Entry{Type: EntryCompaction, Summary: e.Summary, Compaction: &CompactionStats{Inherited: true}})
		}
		if err != nil {
			s.Close()
			os.Remove(s.Path)
			return nil, nil, err
		}
	}
	path := s.Path
	// Carry only raw outputs whose tool results survived the branch cut.
	copied := map[string]bool{}
	for _, m := range msgs[:keep] {
		for _, b := range m.Blocks {
			if b.Type != llm.BlockToolResult || b.ID == "" || copied[b.ID] {
				continue
			}
			copied[b.ID] = true
			from, to := RawPath(src, b.ID), RawPath(s.Path, b.ID)
			if _, statErr := os.Stat(from); statErr != nil {
				continue
			}
			if err = os.MkdirAll(RawDir(s.Path), 0o700); err == nil {
				var source, target *os.File
				source, err = os.Open(from)
				if err == nil {
					target, err = os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
					if err == nil {
						_, err = io.Copy(target, source)
						closeErr := target.Close()
						if err == nil {
							err = closeErr
						}
					}
					source.Close()
				}
			}
			if err != nil {
				s.Close()
				os.Remove(s.Path)
				os.RemoveAll(RawDir(s.Path))
				return nil, nil, err
			}
		}
	}
	// A branch starts from the source's state as it is now: the values
	// aren't logged, so the state at the branch point can't be rebuilt.
	if len(state) > 0 {
		if err := writeStateFile(path, state); err != nil {
			s.Close()
			os.Remove(path)
			os.RemoveAll(RawDir(path))
			return nil, nil, err
		}
	}
	s.Close()
	return Open(path)
}

// AppendContext records a replacement of active memory without rewriting history.
func (s *Session) AppendContext(messages []llm.Message) error {
	return s.append(Entry{Type: EntryContext, Context: messages})
}

func (s *Session) FilePath() string {
	if s == nil {
		return ""
	}
	return s.Path
}
func (s *Session) SessionID() string {
	if s == nil {
		return ""
	}
	return s.ID
}
