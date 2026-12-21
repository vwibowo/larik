// Package termproto encodes two terminal reports a program sends about itself:
//
//   - OSC 7501, the Program Status Protocol (https://www.superlogical.com/rex/docs/build/program-status): what the
//     program is doing (idle, working, blocked on the person, done, failed) and why.
//   - OSC 7577, the Program Resume Protocol (https://www.superlogical.com/rex/docs/build/program-resume): the command
//     that brings the program back after the terminal restarts, authenticated with the terminal's OSC7577_TOKEN.
//
// The package only builds the byte sequences; the caller decides when to send them and where to write them.
package termproto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	osc = "\x1b]"
	st  = "\x1b\\"
)

// Status states (OSC 7501).
const (
	Idle    = "idle"
	Working = "working"
	Done    = "done"
	Blocked = "blocked"
	Error   = "error"
	Clear   = "clear"
)

// Blocked kinds (OSC 7501).
const (
	KindPermission = "permission"
	KindQuestion   = "question"
	KindAuth       = "auth"
)

// Limits from the status spec, in bytes of decoded text. Text longer than this is shortened, never sent whole.
const (
	maxMsg   = 2048
	maxTitle = 192
)

// Status is one OSC 7501 report. Every report replaces its record whole, so App (and Title) belong in each one.
type Status struct {
	State    string
	ID       string // a record path such as "build/test"; empty is the root record
	Kind     string // only with Blocked
	Progress *int   // 0–100 with Working or Blocked; nil (or out of range) means indeterminate
	App      string
	Title    string
	Msg      string
}

// Seq encodes the report as OSC 7501 ; pairs ST.
func (s Status) Seq() string {
	pairs := []string{"state=" + s.State}
	if s.ID != "" {
		pairs = append(pairs, "id="+s.ID)
	}
	if s.State == Blocked && s.Kind != "" {
		pairs = append(pairs, "kind="+s.Kind)
	}
	if (s.State == Working || s.State == Blocked) && s.Progress != nil && *s.Progress >= 0 && *s.Progress <= 100 {
		pairs = append(pairs, "progress="+strconv.Itoa(*s.Progress))
	}
	if s.State != Clear {
		if s.App != "" {
			pairs = append(pairs, "app="+s.App)
		}
		if t := Text(s.Title, maxTitle); t != "" {
			pairs = append(pairs, "title="+base64.StdEncoding.EncodeToString([]byte(t)))
		}
		if t := Text(s.Msg, maxMsg); t != "" {
			pairs = append(pairs, "msg="+base64.StdEncoding.EncodeToString([]byte(t)))
		}
	}
	return osc + "7501;" + strings.Join(pairs, ":") + st
}

// Text makes s one line a terminal will accept: control characters (newlines and tabs included) become spaces, runs
// of spaces collapse, and the result is cut at a rune boundary to at most max bytes.
func Text(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	cut := max - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// TokenEnv is the environment variable a supporting terminal puts the resume token in.
const TokenEnv = "OSC7577_TOKEN"

// TakeToken reads the resume token and removes it from this process's environment, so no program started from here
// (a shell command, an agent, an MCP server) inherits it and reports itself in this program's place. It returns ""
// when the variable is absent or not a well-formed token: then no resume report may be sent.
func TakeToken() string {
	tok, ok := os.LookupEnv(TokenEnv)
	if !ok {
		return ""
	}
	_ = os.Unsetenv(TokenEnv)
	if !validToken(tok) {
		return ""
	}
	return tok
}

func validToken(t string) bool {
	if len(t) < 22 || len(t) > 64 {
		return false
	}
	for _, c := range t {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// ErrUnreportable is returned for a command the resume protocol cannot carry (a relative program path, an argument
// with a control character). A program in that state should send a clear report instead.
var ErrUnreportable = errors.New("command cannot be reported for resume")

// Resume builds an OSC 7577 report saying that argv, run in cwd (absolute, or "" for no cwd), brings back the
// process pid. argv[0] is the program: an absolute path or a bare command name.
func Resume(token string, pid int, now time.Time, argv []string, cwd string) (string, error) {
	if len(argv) == 0 || !reportableProgram(argv[0]) {
		return "", ErrUnreportable
	}
	enc := make([]string, len(argv))
	for i, a := range argv {
		if !reportableArg(a) {
			return "", ErrUnreportable
		}
		enc[i] = base64.StdEncoding.EncodeToString([]byte(a))
	}
	body := head(pid, now) + ":argv=" + strings.Join(enc, ",")
	if cwd != "" {
		if !filepath.IsAbs(cwd) || !reportableArg(cwd) {
			return "", ErrUnreportable
		}
		body += ":cwd=" + base64.StdEncoding.EncodeToString([]byte(cwd))
	}
	return sign(token, body), nil
}

// ResumeClear builds the OSC 7577 report that removes pid's resume record. Send it only when the person ends the
// program on purpose: never on SIGHUP, SIGTERM or losing the terminal.
func ResumeClear(token string, pid int, now time.Time) string {
	return sign(token, head(pid, now)+":clear=1")
}

func head(pid int, now time.Time) string {
	return "pid=" + strconv.Itoa(pid) + ":time=" + strconv.FormatInt(now.Unix(), 10)
}

// sign appends the mac: lowercase hex SHA-256 over body, ":" and the token (plain SHA-256, not HMAC).
func sign(token, body string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return osc + "7577;" + body + ":mac=" + hex.EncodeToString(sum[:]) + st
}

func reportableProgram(p string) bool {
	if p == "" || !reportableArg(p) {
		return false
	}
	if filepath.IsAbs(p) {
		return true
	}
	return !strings.ContainsAny(p, `/\`) && !strings.HasPrefix(p, "-") // a bare name, looked up on PATH
}

func reportableArg(a string) bool {
	if !utf8.ValidString(a) {
		return false
	}
	for _, r := range a {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
