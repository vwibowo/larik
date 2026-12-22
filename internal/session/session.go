// Package session persists one conversation: transcript.json (which the model may edit), meta.json, outputs/.
package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"larik-rook/internal/provider"
)

// Meta is the running meter.
type Meta struct {
	Turn          int    `json:"turn"`
	InputTokens   int    `json:"input_tokens"`
	CachedTokens  int    `json:"cached_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	LastContext   int    `json:"last_context_tokens"`
	ContextSource string `json:"context_source,omitempty"` // reported | estimated; empty: unknown legacy provenance
	ContextTurn   int    `json:"context_turn,omitempty"`
	// ContextMeasure is "last_call" once LastContext is a delegated agent's last-call prompt size. Sessions saved
	// before that have the turn's summed input there instead, which overstates the context.
	ContextMeasure string `json:"context_measure,omitempty"`
	// ContextWindow is the window a delegated agent last reported, so a resumed session shows it before a new turn.
	ContextWindow int `json:"context_window,omitempty"`
	// AgentModel is the model a delegated agent last said it was using (its alias may name another later).
	AgentModel       string    `json:"agent_model,omitempty"`
	CostSource       string    `json:"cost_source,omitempty"` // estimated | reported | mixed; empty: unknown
	CostUSD          float64   `json:"cost_usd"`
	CostKnown        bool      `json:"cost_known"`
	T0               time.Time `json:"t0"`
	SessionID        string    `json:"session_id"`
	SubagentCalls    int       `json:"subagent_calls,omitempty"`
	SubagentRequests int       `json:"subagent_requests,omitempty"`
	BashCalls        int       `json:"bash_calls"`
	Edits            int       `json:"transcript_edits"`
	// EditPending persists Session.EditPending, so a restart still knows the transcript holds an edit the API has
	// not accepted, and recovery restores the last accepted copy instead of the edit.
	EditPending bool `json:"edit_pending,omitempty"`
}

// Info identifies a session in the resume list.
type Info struct {
	Workdir  string `json:"workdir"`
	APIType  string `json:"api_type"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Title    string `json:"title"`
	// ContextSum is the sha256 of the first-message context (AGENTS.md, skills, ...), so history views skip it.
	ContextSum string    `json:"context_sum,omitempty"`
	Created    time.Time `json:"created"`
	Updated    time.Time `json:"updated"`
}

// Session owns the files under Dir.
type Session struct {
	Dir        string
	Items      []provider.Item
	Meta       Meta
	Info       Info
	sha        [32]byte
	savedBytes []byte // reused once by MarkGood, not a second read of the full transcript
	savedLen   int
	// EditPending is set when an edit was adopted and the API has not yet accepted a request since.
	EditPending bool
	lock        *os.File // holds the session's writer lock (see Lock)
}

// ErrInUse means another larik-rook is the session's writer.
var ErrInUse = errors.New("this session is open in another larik-rook")

const lockName = "session.lock"

// tryLock takes the exclusive lock on dir's lock file without waiting.
func tryLock(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrInUse
		}
		return nil, err
	}
	return f, nil
}

// Lock makes this process the session's only writer, so two larik-rooks cannot overwrite each other's transcript,
// meter and outputs. It does not wait: it returns ErrInUse when another process holds the session. The operating
// system drops the lock when the process ends, even if it crashes. Locking twice is harmless.
func (s *Session) Lock() error {
	if s.lock != nil {
		return nil
	}
	f, err := tryLock(s.Dir)
	if err != nil {
		return err
	}
	s.lock = f
	return nil
}

// Unlock gives the session up, for another larik-rook or for this one to move to another session.
func (s *Session) Unlock() {
	if s.lock != nil {
		_ = syscall.Flock(int(s.lock.Fd()), syscall.LOCK_UN)
		s.lock.Close()
		s.lock = nil
	}
}

// Open loads or creates the session in dir.
func Open(dir string) (*Session, error) {
	s := &Session{Dir: dir}
	if err := os.MkdirAll(filepath.Join(dir, "outputs"), 0o755); err != nil {
		return nil, err
	}
	s.Meta = Meta{T0: time.Now(), CostKnown: true, SessionID: uuid.NewString()}
	s.Info = Info{Created: time.Now()}
	if b, err := os.ReadFile(filepath.Join(dir, "info.json")); err == nil {
		_ = json.Unmarshal(b, &s.Info)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "meta.json")); err == nil {
		if err := json.Unmarshal(b, &s.Meta); err != nil {
			return nil, err
		}
		s.EditPending = s.Meta.EditPending
	}
	if b, err := os.ReadFile(s.transcriptPath()); err == nil {
		var doc struct {
			Items []provider.Item `json:"items"`
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, err
		}
		s.Items, s.sha, s.savedLen = doc.Items, sha256.Sum256(b), len(doc.Items)
	}
	return s, nil
}

func (s *Session) transcriptPath() string { return filepath.Join(s.Dir, "transcript.json") }

// OutPath is where bash output of call k in the current turn goes.
func (s *Session) OutPath(k int) string {
	return filepath.Join(s.Dir, "outputs", "t"+pad(s.Meta.Turn)+"_c"+pad1(k)+".txt")
}

// Save writes transcript.json atomically, keeping the previous accepted copy as transcript.last_good.json.
func (s *Session) Save() error {
	b, err := json.MarshalIndent(map[string]any{"items": s.Items}, "", " ")
	if err != nil {
		return err
	}
	if err := atomicWrite(s.transcriptPath(), b); err != nil {
		return err
	}
	s.sha, s.savedLen = sha256.Sum256(b), len(s.Items)
	s.savedBytes = b
	s.Meta.EditPending = s.EditPending
	m, _ := json.Marshal(s.Meta)
	if err := atomicWrite(filepath.Join(s.Dir, "meta.json"), m); err != nil {
		return err
	}
	s.Info.Updated = time.Now()
	in, _ := json.Marshal(s.Info)
	return atomicWrite(filepath.Join(s.Dir, "info.json"), in)
}

// MarkGood records the current transcript as one the API accepted, for revert after a bad edit. While an edit is
// pending the API has not accepted this transcript, so the last accepted copy is kept.
func (s *Session) MarkGood() error {
	defer func() { s.savedBytes = nil }()
	if s.EditPending {
		return nil
	}
	b := s.savedBytes
	var err error
	if b == nil {
		b, err = os.ReadFile(s.transcriptPath())
	}
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.Dir, "transcript.last_good.json"), b)
}

// AdoptEdit loads transcript.json if the model changed it since the last Save. Items appended after the last
// Save (this turn's output, when the edit happened mid-turn) are kept after the edited ones.
// It reports whether an edit was adopted, and a harness note for the model.
func (s *Session) AdoptEdit() (adopted bool, note string) {
	b, err := os.ReadFile(s.transcriptPath())
	if err != nil || sha256.Sum256(b) == s.sha {
		return false, ""
	}
	var doc struct {
		Items []provider.Item `json:"items"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		s.sha = sha256.Sum256(b)
		return false, "[harness] transcript.json was edited but could not be loaded (" + err.Error() +
			"); the previous transcript is used."
	}
	tail := append([]provider.Item(nil), s.Items[min(s.savedLen, len(s.Items)):]...)
	before := s.savedLen
	s.Items = append(doc.Items, tail...)
	s.sha = sha256.Sum256(b)
	s.Meta.Edits++
	s.EditPending = true
	return true, "[harness] loaded your edited transcript.json (" + itoa(before) + " -> " + itoa(len(doc.Items)) + " items)."
}

// RestoreGood reverts to transcript.last_good.json.
func (s *Session) RestoreGood() error {
	b, err := os.ReadFile(filepath.Join(s.Dir, "transcript.last_good.json"))
	if err != nil {
		return errors.New("no accepted transcript to restore")
	}
	var doc struct {
		Items []provider.Item `json:"items"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	s.Items = doc.Items
	s.EditPending = false
	return s.Save()
}

func atomicWrite(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
func pad(n int) string { // at least three digits, and never fewer: turn 1000 must not reuse turn 000's file name
	s := itoa(n)
	for len(s) < 3 {
		s = "0" + s
	}
	return s
}
func pad1(n int) string { return itoa(n) }

// Listed is a saved session as the resume list shows it.
type Listed struct {
	Dir  string
	Info Info
}

// List returns the sessions under home/sessions, newest first. Sessions without info.json are skipped.
func List(home string) []Listed {
	ents, _ := os.ReadDir(filepath.Join(home, "sessions"))
	var out []Listed
	for _, e := range ents {
		dir := filepath.Join(home, "sessions", e.Name())
		b, err := os.ReadFile(filepath.Join(dir, "info.json"))
		if err != nil {
			continue
		}
		var in Info
		if json.Unmarshal(b, &in) == nil && in.Title != "" {
			out = append(out, Listed{dir, in})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Info.Updated.After(out[j].Info.Updated) })
	return out
}

// Latest is the newest session started in workdir.
func Latest(home, workdir string) (Listed, bool) {
	for _, l := range List(home) {
		if l.Info.Workdir == workdir {
			return l, true
		}
	}
	return Listed{}, false
}

// NewDir creates a fresh session directory under home/sessions. The name is the time plus a random suffix, and the
// directory is created exclusively, so two sessions started in the same second never share a transcript.
func NewDir(home string) (string, error) {
	root := filepath.Join(home, "sessions")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	for i := 0; i < 20; i++ {
		var b [3]byte
		_, _ = rand.Read(b[:])
		dir := filepath.Join(root, time.Now().Format("20060102-150405")+"-"+hex.EncodeToString(b[:]))
		err := os.Mkdir(dir, 0o755)
		if err == nil {
			return dir, nil
		}
		if !os.IsExist(err) {
			return "", err
		}
	}
	return "", errors.New("could not create a session directory")
}

// Fork copies the session in src into a new session directory under home and returns it. The copy has its own
// session id (so its prompt cache is its own) and a title marking it as a fork; the original is not touched.
func Fork(home, src string) (string, error) {
	dst, err := NewDir(home)
	if err != nil {
		return "", err
	}
	err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		// Sockets, links, the lock and a delegated agent's conversation id are not part of the copy: a fork starts
		// its own conversation with the agent.
		if !d.Type().IsRegular() || d.Name() == lockName || d.Name() == "acp_session.json" || d.Name() == "claude_session.json" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		_ = os.RemoveAll(dst)
		return "", err
	}
	s, err := Open(dst)
	if err != nil {
		_ = os.RemoveAll(dst)
		return "", err
	}
	s.Meta.SessionID = uuid.NewString()
	if !strings.HasPrefix(s.Info.Title, "fork: ") {
		s.Info.Title = "fork: " + s.Info.Title
	}
	s.Info.Created = time.Now()
	if err := s.Save(); err != nil {
		_ = os.RemoveAll(dst)
		return "", err
	}
	return dst, nil
}

func cleanTitle(title string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return "", errors.New("the title is empty")
	}
	if r := []rune(title); len(r) > 120 {
		title = string(r[:120])
	}
	return title, nil
}

// Rename gives the session in dir a new title. Its last-updated time is left alone, so it keeps its place in lists.
func Rename(dir, title string) error {
	title, err := cleanTitle(title)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "info.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var in Info
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	in.Title = title
	out, _ := json.Marshal(in)
	return atomicWrite(path, out)
}

// SetTitle retitles this session and writes info.json at once, which also works before its first turn has been saved.
func (s *Session) SetTitle(title string) error {
	title, err := cleanTitle(title)
	if err != nil {
		return err
	}
	s.Info.Title = title
	return s.SaveInfo()
}

// SaveInfo writes info.json now, without waiting for the next turn's save and without touching the last-updated time.
func (s *Session) SaveInfo() error {
	if s.Info.Updated.IsZero() {
		s.Info.Updated = time.Now()
	}
	out, _ := json.Marshal(s.Info)
	return atomicWrite(filepath.Join(s.Dir, "info.json"), out)
}

// Delete removes the session in dir. It refuses anything that is not a session folder directly under home/sessions,
// so a wrong path can never remove other files. The folder's snapshot repository is shared with other sessions and
// stays.
func Delete(home, dir string) error {
	root, err := filepath.Abs(filepath.Join(home, "sessions"))
	if err != nil {
		return err
	}
	d, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if filepath.Dir(d) != root || filepath.Base(d) == "." || filepath.Base(d) == ".." {
		return errors.New("not a session folder: " + dir)
	}
	if st, err := os.Lstat(d); err != nil || !st.IsDir() { // a link is not followed
		return errors.New("no such session: " + filepath.Base(d))
	}
	if _, err := os.Stat(filepath.Join(d, "info.json")); err != nil {
		return errors.New("not a session folder: " + filepath.Base(d))
	}
	// A session that is open, here or in another larik-rook, is not deleted from under its writer.
	lk, err := tryLock(d)
	if err != nil {
		return err
	}
	defer lk.Close()
	return os.RemoveAll(d)
}
