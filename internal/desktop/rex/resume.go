package rex

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The Program Resume Protocol (OSC 7577, superlogical.com/rex/docs/build/
// program-resume, revision 0.6) lets a program tell its terminal how to
// start it again after a restart: an argv and a directory, signed with a
// token that only the first process of the pseudo-terminal gets, so that
// output the program merely prints (a log, a file, ssh) cannot plant one.
//
// The server keeps each session's records and saves them as they change,
// so that after the machine restarts and takes the server down with it,
// the app finds them (takeResume) for the panes whose sessions are gone.
// A record goes when its program ends: it says so (clear), or its process
// is gone a while; and when the user closes the pane or ends all sessions.

// ResumeTokenEnv is the environment variable that carries a session's token.
const ResumeTokenEnv = "OSC7577_TOKEN"

const (
	// resumeWindow is how far a report's time may be from the server's.
	resumeWindow = 60 * time.Second
	// resumeOwnerGrace is how long an owner may be gone before its record
	// is dropped: a restart takes the server down within it, and the
	// record stays for the next start.
	resumeOwnerGrace = 3 * time.Second
	// maxResumeArgs bounds what a record may carry.
	maxResumeArgs = 256
	// maxResumeRecords bounds the records of one session.
	maxResumeRecords = 16
	// resumeFile is where the server saves the records, in Dir.
	resumeFile = "resume.json"
)

// ResumeRecord is how to start a program again: Argv's elements are its
// arguments, unchanged, and Cwd, when set, its directory.
type ResumeRecord struct {
	PID  int      `json:"pid"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd,omitempty"`
	Time int64    `json:"time"`
	// Seq orders records as they were accepted.
	Seq uint64 `json:"seq"`
}

// newResumeToken makes a session's token: 32 characters of base64url.
func newResumeToken() string {
	var b [24]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// resumeVerdict is what a report does.
type resumeVerdict int

const (
	resumeIgnore resumeVerdict = iota // changes nothing
	resumeReject                      // removes its owner's records
	resumeAccept
)

// resumeReport is a report that passed its checks, or, rejected, the owner
// whose records go.
type resumeReport struct {
	pid   int
	time  int64
	clear bool
	argv  []string
	cwd   string
}

// resumeKeys are the keys this receiver implements, which need may name.
var resumeKeys = map[string]bool{"pid": true, "time": true, "argv": true, "cwd": true, "clear": true, "need": true, "mac": true}

// parseResume checks the body of an OSC 7577 report with the session's
// token. The mac is checked first, then the time (lastTime is the time of
// the owner's last accepted report, 0 for none); a report failing either
// changes nothing. One that passes them but is otherwise wrong is rejected.
func parseResume(body, token string, now time.Time, lastTime func(pid int) int64) (resumeReport, resumeVerdict) {
	var r resumeReport
	if token == "" || body == "?" {
		return r, resumeIgnore
	}
	i := strings.LastIndex(body, ":mac=")
	if i < 0 {
		return r, resumeIgnore
	}
	signed, mac := body[:i], body[i+len(":mac="):]
	if len(mac) != 64 || strings.Trim(mac, "0123456789abcdef") != "" {
		return r, resumeIgnore
	}
	sum := sha256.Sum256([]byte(signed + ":" + token))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(mac)) != 1 {
		return r, resumeIgnore
	}
	pairs := map[string]string{}
	malformed := false
	for _, pair := range strings.Split(signed, ":") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || !resumeKey(k) || !resumeValue(v) {
			malformed = true
			continue
		}
		if _, dup := pairs[k]; dup || k == "mac" {
			malformed = true
			continue
		}
		pairs[k] = v
	}
	t, err := strconv.ParseInt(pairs["time"], 10, 64)
	if err != nil || t <= 0 || strings.HasPrefix(pairs["time"], "0") {
		return r, resumeIgnore
	}
	if d := now.Sub(time.Unix(t, 0)); d > resumeWindow || d < -resumeWindow {
		return r, resumeIgnore
	}
	pid, err := strconv.Atoi(pairs["pid"])
	if err != nil || pid <= 0 || strings.HasPrefix(pairs["pid"], "0") {
		return r, resumeIgnore // no owner to reject for
	}
	if t < lastTime(pid) {
		return r, resumeIgnore
	}
	r.pid, r.time = pid, t
	if malformed {
		return r, resumeReject
	}
	if need, ok := pairs["need"]; ok {
		for _, k := range strings.Split(need, ",") {
			if !resumeKeys[k] {
				return r, resumeReject
			}
		}
	}
	argv, hasArgv := pairs["argv"]
	clearValue, hasClear := pairs["clear"]
	if hasArgv == hasClear {
		return r, resumeReject
	}
	if hasClear {
		if clearValue != "1" {
			return r, resumeReject
		}
		r.clear = true
		return r, resumeAccept
	}
	if argv == "" {
		return r, resumeReject
	}
	for i, e := range strings.Split(argv, ",") {
		if len(r.argv) == maxResumeArgs {
			return r, resumeReject
		}
		s, ok := resumeText(e)
		if !ok || i == 0 && (s == "" || strings.HasPrefix(s, "-") || strings.Contains(s, "/") && !filepath.IsAbs(s)) {
			return r, resumeReject
		}
		r.argv = append(r.argv, s)
	}
	if cwd, ok := pairs["cwd"]; ok {
		s, ok := resumeText(cwd)
		if !ok || !filepath.IsAbs(s) {
			return r, resumeReject
		}
		r.cwd = s
	}
	return r, resumeAccept
}

func resumeKey(k string) bool {
	if k == "" {
		return false
	}
	for _, c := range k {
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

func resumeValue(v string) bool {
	for _, c := range v {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case strings.ContainsRune("_.,+/=-", c):
		default:
			return false
		}
	}
	return true
}

// resumeText decodes a base64 element: standard alphabet, padding optional
// but correct when present, UTF-8 without control characters.
func resumeText(e string) (string, bool) {
	enc := base64.RawStdEncoding
	if strings.HasSuffix(e, "=") {
		enc = base64.StdEncoding
	}
	b, err := enc.Strict().DecodeString(e)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	s := string(b)
	for _, c := range s {
		if c < 0x20 || c >= 0x7f && c <= 0x9f {
			return "", false
		}
	}
	return s, true
}

// resumeStore is the records of the server's sessions, and those it found
// saved when it started, of sessions it no longer has.
type resumeStore struct {
	mu   sync.Mutex
	path string
	seq  uint64
	// live are the records of this server's sessions, by session and
	// owner; last the time of each owner's last accepted report.
	live map[string]map[int]*resumeEntry
	last map[int]int64
	// saved are the records of sessions of a server before this one.
	saved map[string][]ResumeRecord
	// alive tells whether an owner still runs; tests replace it.
	alive func(pid int) bool
}

type resumeEntry struct {
	rec      ResumeRecord
	goneFrom time.Time
}

// loadResumeStore reads the records saved in dir.
func loadResumeStore(dir string) *resumeStore {
	st := &resumeStore{path: filepath.Join(dir, resumeFile), live: map[string]map[int]*resumeEntry{}, last: map[int]int64{}, saved: map[string][]ResumeRecord{}, alive: processAlive}
	if b, err := os.ReadFile(st.path); err == nil {
		var file map[string][]ResumeRecord
		if json.Unmarshal(b, &file) == nil {
			for sid, recs := range file {
				for _, r := range recs {
					if len(r.Argv) > 0 {
						st.saved[sid] = append(st.saved[sid], r)
						st.seq = max(st.seq, r.Seq)
					}
				}
			}
		}
	}
	return st
}

// report takes an OSC 7577 report of a session.
func (st *resumeStore) report(sid, token, body string, now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	r, verdict := parseResume(body, token, now, func(pid int) int64 { return st.last[pid] })
	if verdict == resumeIgnore {
		return
	}
	recs := st.live[sid]
	if verdict == resumeReject || r.clear {
		if _, had := recs[r.pid]; had {
			delete(recs, r.pid)
			st.saveLocked()
		}
		if verdict == resumeAccept {
			st.last[r.pid] = r.time
		}
		return
	}
	st.last[r.pid] = r.time
	if recs == nil {
		recs = map[int]*resumeEntry{}
		st.live[sid] = recs
	}
	if _, known := recs[r.pid]; !known && len(recs) >= maxResumeRecords {
		return
	}
	st.seq++
	recs[r.pid] = &resumeEntry{rec: ResumeRecord{PID: r.pid, Argv: r.argv, Cwd: r.cwd, Time: r.time, Seq: st.seq}}
	st.saveLocked()
}

// has tells whether a session of this server has a record.
func (st *resumeStore) has(sid string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.live[sid]) > 0
}

// prune drops the records whose owners are gone, past the grace.
func (st *resumeStore) prune(now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	changed := false
	for sid, recs := range st.live {
		for pid, e := range recs {
			if st.alive(pid) {
				e.goneFrom = time.Time{}
				continue
			}
			if e.goneFrom.IsZero() {
				e.goneFrom = now
			} else if now.Sub(e.goneFrom) >= resumeOwnerGrace {
				delete(recs, pid)
				changed = true
			}
		}
		if len(recs) == 0 {
			delete(st.live, sid)
		}
	}
	if changed {
		st.saveLocked()
	}
}

// forget drops a session's records, as the user closed it.
func (st *resumeStore) forget(sid string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	_, live := st.live[sid]
	_, saved := st.saved[sid]
	if live || saved {
		delete(st.live, sid)
		delete(st.saved, sid)
		st.saveLocked()
	}
}

// forgetAll drops every record, as the user ended all sessions.
func (st *resumeStore) forgetAll() {
	st.mu.Lock()
	defer st.mu.Unlock()
	clear(st.live)
	clear(st.saved)
	os.Remove(st.path)
}

// take returns the record to start again for a session of a server before
// this one, and forgets the session's records, so that a start that fails
// is not tried again. Of several records the first accepted wins: the
// outermost program usually reports first.
func (st *resumeStore) take(sid string) (ResumeRecord, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	recs := st.saved[sid]
	if len(recs) == 0 {
		return ResumeRecord{}, false
	}
	delete(st.saved, sid)
	st.saveLocked()
	return slices.MinFunc(recs, func(a, b ResumeRecord) int { return int(a.Seq) - int(b.Seq) }), true
}

// saveLocked writes the records, readable by the user alone.
func (st *resumeStore) saveLocked() {
	file := map[string][]ResumeRecord{}
	for sid, recs := range st.saved {
		file[sid] = recs
	}
	for sid, recs := range st.live {
		for _, e := range recs {
			file[sid] = append(file[sid], e.rec)
		}
	}
	if len(file) == 0 {
		os.Remove(st.path)
		return
	}
	b, err := json.Marshal(file)
	if err != nil {
		return
	}
	tmp := st.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, st.path)
	}
}
