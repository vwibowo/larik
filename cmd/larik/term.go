package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"larik-rook/internal/session"
	"larik-rook/internal/termproto"
	"larik-rook/internal/tui"
)

// appID is how larik-rook names itself in status reports: a stable id for grouping and icons, not a label.
const appID = "larik-rook"

// resumeToken is the terminal's OSC 7577 token, taken out of the environment at start so nothing larik-rook runs
// inherits it. Empty when the terminal offers no resume.
var resumeToken string

// termReporter builds the interface's terminal reports: OSC 7501 for what larik-rook is doing, OSC 7577 for the
// command that brings the running session back after the terminal restarts.
type termReporter struct {
	token   string
	pid     int
	exe     string // absolute path of this program: the resumed command runs in a fresh environment
	workdir string
	sess    func() *session.Session
	now     func() time.Time
}

// newTermReporter returns nil when stdout is not a terminal: there is nobody to report to.
func newTermReporter(workdir string, sess func() *session.Session) tui.Term {
	if !term.IsTerminal(os.Stdout.Fd()) {
		return nil
	}
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		exe = "" // the program cannot be named: no resume reports
	}
	return &termReporter{token: resumeToken, pid: os.Getpid(), exe: exe, workdir: workdir, sess: sess, now: time.Now}
}

func (t *termReporter) Status(state, kind, msg string) string {
	return termproto.Status{State: state, Kind: kind, App: appID, Msg: msg}.Seq()
}

// Resume names the running session when it has a conversation (`-r ID` brings it back with its provider and model),
// and otherwise a fresh start on the same provider and model.
func (t *termReporter) Resume() string {
	if t.token == "" || t.exe == "" {
		return ""
	}
	seq, err := termproto.Resume(t.token, t.pid, t.now(), t.argv(), t.workdir)
	if err != nil { // the new command cannot be carried: an old one must not be resumed instead
		return termproto.ResumeClear(t.token, t.pid, t.now())
	}
	return seq
}

func (t *termReporter) argv() []string { return append([]string{t.exe}, sessionArgs(t.sess())...) }

// sessionArgs are the arguments that bring a session back: `-r ID` when it has a conversation (it keeps its provider
// and model), and otherwise a fresh start on the same provider and model.
func sessionArgs(s *session.Session) []string {
	if len(s.Items) > 0 {
		return []string{"-r", filepath.Base(s.Dir)}
	}
	var args []string
	if s.Info.Provider != "" {
		args = append(args, "--provider", s.Info.Provider)
	}
	if s.Info.Model != "" {
		args = append(args, "--model", s.Info.Model)
	}
	return args
}

// Quit leaves the status at rest, and drops the resume record only when the person quit: a signal or a lost terminal
// is exactly when the terminal should bring the session back.
func (t *termReporter) Quit(byPerson bool) string {
	out := t.Status(termproto.Idle, "", "")
	if byPerson && t.token != "" {
		out += termproto.ResumeClear(t.token, t.pid, t.now())
	}
	return out
}

// headlessStatus reports a -p run's status on stderr, where its activity goes, when stderr is a terminal.
type headlessStatus struct{ w io.Writer }

func newHeadlessStatus() headlessStatus {
	if !term.IsTerminal(os.Stderr.Fd()) {
		return headlessStatus{}
	}
	return headlessStatus{os.Stderr}
}

func (h headlessStatus) report(state, msg string) {
	if h.w != nil {
		_, _ = io.WriteString(h.w, termproto.Status{State: state, App: appID, Msg: msg}.Seq())
	}
}

// done reports how the run ended, just before larik-rook exits: done, error, or idle for an interruption.
func (h headlessStatus) done(err error) {
	switch {
	case err == nil:
		h.report(termproto.Done, "reply ready")
	case strings.Contains(err.Error(), "context canceled"):
		h.report(termproto.Idle, "")
	default:
		h.report(termproto.Error, err.Error())
	}
}

// findSession is the session with id (its folder's name, as `larik-rook sessions` lists it).
func findSession(home, id string) (session.Listed, error) {
	if id == "" || id != filepath.Base(id) || strings.HasPrefix(id, ".") {
		return session.Listed{}, fmt.Errorf("no session %q (see `larik-rook sessions`)", id)
	}
	dir := filepath.Join(home, "sessions", id)
	b, err := os.ReadFile(filepath.Join(dir, "info.json"))
	if err != nil {
		return session.Listed{}, fmt.Errorf("no session %q (see `larik-rook sessions`)", id)
	}
	var in session.Info
	if err := json.Unmarshal(b, &in); err != nil {
		return session.Listed{}, fmt.Errorf("session %q: %w", id, err)
	}
	return session.Listed{Dir: dir, Info: in}, nil
}
