//go:build darwin || linux || windows

package rex

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
)

// scrollback is about how many bytes of output a session keeps above its
// screen, for the windows that attach to it.
const scrollback = 8 << 20

// session is a pseudo-terminal of the server and its shell.
type session struct {
	id         string
	shell      string
	loginShell bool
	// runWrapped tells that the session runs a program under the script of
	// --run: its shell is at a prompt once the script has become it.
	runWrapped bool
	created    time.Time
	p          *pty

	mu sync.Mutex
	// vt is the session's screen, kept by the terminal emulator of the
	// app's terminals without a view: a window attaching gets a snapshot
	// of it at its size, as the session shows it now.
	vt     *terminal.Terminal
	vtIn   *io.PipeWriter
	output uint64
	bells  atomic.Int64
	status statusBook
	// token signs the session's OSC 7577 reports, which resume keeps.
	token      string
	resume     *resumeStore
	osc        statusOSC // only read's goroutine uses it
	clients    map[*attached]struct{}
	lastOutput time.Time
	lastInput  time.Time
	resync     *time.Timer
	exited     bool
	code       int
	cols, rows int
	done       chan struct{}
}

// attached is a connection attached to a session, whose output a
// goroutine writes so that a slow client never holds up the others.
type attached struct {
	conn net.Conn
	out  chan []byte
	once sync.Once
}

func (a *attached) send(p []byte) bool {
	select {
	case a.out <- p:
		return true
	default:
		return false // too far behind: drop it, it attaches again
	}
}

func (a *attached) finish() { a.once.Do(func() { close(a.out) }) }

func (a *attached) writer() {
	for p := range a.out {
		if _, err := a.conn.Write(p); err != nil {
			break
		}
	}
	a.conn.Close()
	for range a.out {
	}
}

func newSession(id string, o CreateOptions, resume *resumeStore) (*session, error) {
	path, argv, name, err := shellCommand(o.Command)
	if err != nil {
		return nil, err
	}
	cols, rows := o.Cols, o.Rows
	if cols <= 0 || rows <= 0 {
		cols, rows = 80, 24
	}
	dir := o.Dir
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	token := newResumeToken()
	env := sessionEnv(id, o.Env, token)
	p, err := startPTY(path, argv, dir, env, cols, rows)
	if err != nil {
		return nil, err
	}
	s := &session{
		id: id, shell: name, loginShell: len(o.Command) == 0, runWrapped: IsRunCommand(o.Command), created: time.Now(), p: p,
		clients: map[*attached]struct{}{},
		cols:    cols, rows: rows, done: make(chan struct{}),
		token: token, resume: resume,
	}
	// The emulator's Conn reads nothing, and what it would answer programs
	// is dropped: the windows' terminals answer them.
	pr, pw := io.Pipe()
	vt, err := terminal.New(terminal.Options{
		Conn: discard{pr}, Scrollback: scrollback,
		OnBell: func() { s.bells.Add(1) },
	})
	if err != nil {
		p.hangup()
		return nil, err
	}
	vt.Resize(cols, rows)
	s.vt, s.vtIn = vt, pw
	read := make(chan struct{})
	go func() {
		s.read()
		close(read)
	}()
	go func() {
		code := p.wait()
		// What it printed last is still to read; then hang up whatever
		// else holds the terminal, as terminal apps do.
		select {
		case <-read:
		case <-time.After(150 * time.Millisecond):
			p.close()
			<-read
		}
		s.status.dropLive()
		s.mu.Lock()
		s.exited, s.code = true, code
		for a := range s.clients {
			a.finish()
		}
		clear(s.clients)
		s.mu.Unlock()
		close(s.done)
		s.vtIn.Close()
		s.vt.Close()
	}()
	return s, nil
}

// sessionEnv returns the environment of a session's shell. When the window
// supplies its environment, use it so a launchd-owned server still gives new
// panes the same login environment as the window. token is the session's
// OSC 7577 token; one the window itself inherited is not passed on.
func sessionEnv(id string, extra []string, token string) []string {
	secretVars := databaseEnvNames()
	var env []string
	hasLang := false
	source := extra
	if source == nil {
		source = os.Environ()
	}
	for _, kv := range source {
		k, _, _ := strings.Cut(kv, "=")
		switch {
		case secretVars[k]:
			continue
		case k == "TERM", k == "COLORTERM", k == "TERM_PROGRAM", k == "TERM_PROGRAM_VERSION",
			k == "TERM_SESSION_ID", k == "TMUX", k == "TMUX_PANE", k == "STY", k == "WINDOWID",
			k == "COLUMNS", k == "LINES", k == "SHLVL", k == "OLDPWD", k == "PWD", k == "_",
			strings.HasPrefix(k, "ITERM_"), strings.HasPrefix(k, "GHOSTTY_"), strings.HasPrefix(k, "KITTY_"),
			strings.HasPrefix(k, "VSCODE_"), strings.HasPrefix(k, "WEZTERM_"), strings.HasPrefix(k, "ALACRITTY_"),
			strings.HasPrefix(k, "LARIK_DESKTOP_"), strings.HasPrefix(k, "MYGO_"), k == ResumeTokenEnv:
			continue
		case k == "LANG" || k == "LC_ALL" || k == "LC_CTYPE":
			hasLang = true
		}
		env = append(env, kv)
	}
	env = append(env,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"TERM_PROGRAM=Larik Desktop",
		"TERM_PROGRAM_VERSION=0.1.0",
		"LARIK_DESKTOP_SESSION="+id,
		"LARIK_DESKTOP_CONTROL="+ControlPath(),
	)
	if token != "" {
		env = append(env, ResumeTokenEnv+"="+token)
	}
	if !hasLang {
		env = append(env, "LANG=en_US.UTF-8")
	}
	return env
}

func (s *session) read() {
	buf := make([]byte, 64<<10)
	for {
		n, err := s.p.read(buf)
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			events := s.osc.scan(data)
			s.mu.Lock()
			s.vt.Feed(data)
			s.output += uint64(n)
			s.lastOutput = time.Now()
			for a := range s.clients {
				if !a.send(data) {
					a.finish()
					delete(s.clients, a)
				}
			}
			s.mu.Unlock()
			s.applyOSC(events)
		}
		if err != nil {
			return
		}
	}
}

// applyOSC records what the program said it is doing. The shell back at
// its prompt or a full reset ends it. A query of what the session
// understands ("?") goes unanswered: the windows' terminals answer
// programs.
func (s *session) applyOSC(events []oscEvent) {
	for _, e := range events {
		switch e.kind {
		case 'S':
			if e.payload != "?" {
				s.status.apply(e.payload, time.Now())
			}
		case 'K':
			if s.resume != nil {
				s.resume.report(s.id, s.token, e.payload, time.Now())
			}
		case 'P':
			s.status.dropLive()
		case 'R':
			s.status.reset()
		}
	}
}

// attach attaches a connection: it gets a snapshot of the session's
// screen and scrollback at its size, then what the session prints, and
// what it sends is typed.
func (s *session) attach(conn net.Conn, cols, rows int) {
	a := &attached{conn: conn, out: make(chan []byte, 2048)}
	s.mu.Lock()
	if cols > 0 && rows > 0 {
		// The screen reflows to the window's size, which the program
		// learns next.
		s.vt.Resize(cols, rows)
	}
	snap := s.vt.Snapshot()
	if title := s.vt.Title(); title != "" {
		snap = append([]byte("\x1b]2;"+title+"\x07"), snap...)
	}
	a.out <- snap
	exited := s.exited
	if exited {
		a.finish()
	} else {
		s.clients[a] = struct{}{}
	}
	s.mu.Unlock()
	go a.writer()
	if exited {
		return
	}
	if cols > 0 && rows > 0 {
		s.resize(cols, rows)
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			s.input(buf[:n])
		}
		if err != nil {
			break
		}
	}
	s.mu.Lock()
	if _, ok := s.clients[a]; ok {
		delete(s.clients, a)
		a.finish()
	}
	s.mu.Unlock()
}

func (s *session) input(p []byte) {
	s.mu.Lock()
	s.lastInput = time.Now()
	exited := s.exited
	s.mu.Unlock()
	if !exited {
		s.p.write(p)
	}
}

// resize sets the size of the terminal and reports whether it changed.
func (s *session) resize(cols, rows int) bool {
	s.mu.Lock()
	changed := cols != s.cols || rows != s.rows
	s.cols, s.rows = cols, rows
	exited := s.exited
	if changed {
		s.vt.Resize(cols, rows)
		// Once the program drew its screen at the new size, the windows
		// get it again.
		if s.resync == nil {
			s.resync = time.AfterFunc(resyncDelay, s.resyncScreen)
		} else {
			s.resync.Reset(resyncDelay)
		}
	}
	s.mu.Unlock()
	if changed && !exited {
		s.p.resize(cols, rows)
	}
	return changed
}

// resyncDelay is how long after the last resize the screen of a
// full-screen program is sent again.
const resyncDelay = 150 * time.Millisecond

// resyncScreen sends the windows the screen of a full-screen program as
// the session has it. A window resizes its terminal as it draws, and the
// session as the request reaches it, while the program's output is on its
// way: what the program drew for one size may land in a screen of
// another, which full-screen programs, redrawing only what changed, do
// not mend. Shells' scrollback reflows alike in both and needs nothing.
func (s *session) resyncScreen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exited || len(s.clients) == 0 {
		return
	}
	snap := s.vt.Snapshot()
	if !bytes.Contains(snap, []byte("\x1b[?1049h")) {
		return
	}
	// Clear the alternate screen the window shows, then draw it anew.
	msg := append([]byte("\x1b[?1049h\x1b[H\x1b[2J"), snap...)
	for a := range s.clients {
		if !a.send(msg) {
			a.finish()
			delete(s.clients, a)
		}
	}
}

// kill hangs up the session and waits a little for it to end.
func (s *session) kill() {
	s.mu.Lock()
	exited := s.exited
	s.mu.Unlock()
	if !exited {
		s.p.hangup()
	}
	select {
	case <-s.done:
	case <-time.After(time.Second):
		s.p.kill()
	}
}

// info describes the session and what runs in its foreground.
func (s *session) info() SessionInfo {
	s.mu.Lock()
	in := SessionInfo{
		ID: s.id, Shell: s.shell, Created: s.created,
		Title: s.vt.Title(), LastOutput: s.lastOutput, LastInput: s.lastInput,
		Output: s.output, Bells: int(s.bells.Load()), Exited: s.exited, ExitCode: s.code,
		Attached: len(s.clients), Cols: s.cols, Rows: s.rows,
	}
	s.mu.Unlock()
	in.PID = s.p.pid()
	in.StatusTracked, in.ResumeTracked = true, true
	in.Resumable = s.resume != nil && s.resume.has(s.id)
	if in.Exited {
		in.Status = s.status.list(false)
		return in
	}
	fg := s.p.foreground()
	if fg <= 0 {
		fg = in.PID
	}
	p := inspect(fg)
	in.Idle = fg == in.PID && s.loginShell
	if _, wrapper := p.runWrapper(); fg == in.PID && s.runWrapped && !wrapper {
		in.Idle = true // the script has become the user's shell
	}
	in.StatusTracked = true
	// Working and blocked mean something only while their program runs.
	in.Status = s.status.list(!in.Idle)
	in.Program, in.Args, in.Dir = p.programName(), p.args, p.dir
	if in.Program == "" {
		in.Program = s.shell
	}
	if in.Dir == "" && !in.Idle {
		in.Dir = inspect(in.PID).dir
	}
	return in
}

// discard is the Conn of a session's emulator: it reads from a pipe that
// closes with the session, and drops what it writes.
type discard struct{ r *io.PipeReader }

func (d discard) Read(p []byte) (int, error)  { return d.r.Read(p) }
func (d discard) Write(p []byte) (int, error) { return len(p), nil }
func (d discard) Close() error                { return d.r.Close() }

// databaseEnvNames prevents connection credentials from entering shells and
// the coding agents they may run. The connection file contains names only.
func databaseEnvNames() map[string]bool {
	secret := map[string]bool{}
	for _, filename := range []string{"database-connections.json", "database-connections-v2.json"} {
		data, err := os.ReadFile(filepath.Join(Dir(), filename))
		if err != nil || len(data) > 1<<20 {
			continue
		}
		var connections map[string]struct {
			URLEnv      string `json:"url_env"`
			DSNEnv      string `json:"dsn_env"`
			PasswordEnv string `json:"password_env"`
		}
		if json.Unmarshal(data, &connections) != nil {
			continue
		}
		for _, connection := range connections {
			for _, name := range []string{connection.URLEnv, connection.DSNEnv, connection.PasswordEnv} {
				if name != "" {
					secret[name] = true
				}
			}
		}
	}
	return secret
}
