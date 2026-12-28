// Package traceweb serves session traces to a browser: the web inspector behind `larik trace`. It is read-only,
// listens on loopback only, and needs the random token from the address it prints, because a full trace holds
// prompts, commands and outputs.
package traceweb

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"larik/internal/session"
	"larik/internal/trace"
	webtrace "larik/web/trace"
)

const cookieName = "larik_trace"

// Server is the inspector for the sessions under Home.
type Server struct {
	Home  string
	token string
	port  int
	alias string // another IP address the browser may name this server by (AllowHost)
}

// AllowHost lets requests name the server by ip as well as by 127.0.0.1 or localhost: Larik Desktop shows another
// machine's loopback through a proxy at a reserved address (192.0.2.4). Only an IP address is accepted, never a
// name, so a page on a name that resolves here still cannot reach the server (DNS rebinding).
func (s *Server) AllowHost(ip string) error {
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("--allow-host takes an IP address, not %q", ip)
	}
	s.alias = ip
	return nil
}

// cookie is the session cookie's name. It names the port: cookies are shared by every port of a host, and two
// inspectors open in one browser must not replace each other's.
func (s *Server) cookie() string { return cookieName + "_" + strconv.Itoa(s.port) }

// New makes a server with a fresh token.
func New(home string) (*Server, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &Server{Home: home, token: hex.EncodeToString(b)}, nil
}

// Listen opens 127.0.0.1:port (0 picks a free port). There is deliberately no way to listen elsewhere.
func (s *Server) Listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	s.port = ln.Addr().(*net.TCPAddr).Port
	return ln, nil
}

// URL is the address to open: it carries the token once, which the server trades for a cookie. session, when set,
// is the session to show first.
func (s *Server) URL(sessionID string) string {
	u := fmt.Sprintf("http://127.0.0.1:%d/?token=%s", s.port, s.token)
	if sessionID != "" {
		u += "#/s/" + sessionID
	}
	return u
}

// Serve runs until the listener closes.
func (s *Server) Serve(ln net.Listener) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	return srv.Serve(ln)
}

// Handler is the whole inspector: static app, JSON API, security checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webtrace.FS, ".")
	files := http.FileServer(http.FS(static))
	mux.HandleFunc("GET /api/sessions", s.sessions)
	mux.HandleFunc("GET /api/sessions/{id}/events", s.events)
	mux.HandleFunc("GET /api/sessions/{id}/stream", s.stream)
	mux.HandleFunc("GET /api/sessions/{id}/outputs/{name}", s.output)
	mux.Handle("GET /", files)
	return s.guard(mux)
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; "+
			"connect-src 'self'; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "read-only", http.StatusMethodNotAllowed)
			return
		}
		// DNS rebinding: a page on another name that resolves to 127.0.0.1 must not reach us.
		if !s.hostOK(r.Host) {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		if t := r.URL.Query().Get("token"); t != "" {
			if !s.tokenOK(t) {
				http.Error(w, "wrong token", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: s.cookie(), Value: s.token, Path: "/", HttpOnly: true,
				SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusSeeOther) // the token leaves the address bar and history
			return
		}
		c, err := r.Cookie(s.cookie())
		if err != nil || !s.tokenOK(c.Value) {
			http.Error(w, "open the address larik trace printed (it carries the access token)", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostOK(host string) bool {
	p := strconv.Itoa(s.port)
	if host == "127.0.0.1:"+p || host == "localhost:"+p {
		return true
	}
	return s.alias != "" && host == net.JoinHostPort(s.alias, p)
}

func (s *Server) tokenOK(t string) bool {
	return subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) == 1
}

// Session is one row of the sessions list.
type Session struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Workdir    string    `json:"workdir"`
	Provider   string    `json:"provider"`
	Model      string    `json:"model"`
	APIType    string    `json:"api_type"`
	Created    time.Time `json:"created"`
	Updated    time.Time `json:"updated"`
	TraceBytes int64     `json:"trace_bytes"`
	Rotated    bool      `json:"rotated,omitempty"`
}

func (s *Server) list() []Session {
	out := []Session{}
	for _, l := range session.List(s.Home) {
		row := Session{ID: filepath.Base(l.Dir), Title: l.Info.Title, Workdir: l.Info.Workdir, Provider: l.Info.Provider,
			Model: l.Info.Model, APIType: l.Info.APIType, Created: l.Info.Created, Updated: l.Info.Updated}
		if st, err := os.Stat(filepath.Join(l.Dir, trace.File)); err == nil {
			row.TraceBytes = st.Size()
		}
		if _, err := os.Stat(filepath.Join(l.Dir, trace.Rotated)); err == nil {
			row.Rotated = true
		}
		out = append(out, row)
	}
	return out
}

// dir maps a session id to its folder only through the session list: no request path reaches the file system.
func (s *Server) dir(id string) (string, bool) {
	for _, l := range session.List(s.Home) {
		if filepath.Base(l.Dir) == id {
			return l.Dir, true
		}
	}
	return "", false
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.list()) }

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.dir(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	read := trace.Read
	if r.URL.Query().Get("part") == "rotated" {
		read = trace.ReadRotated
	}
	p, err := read(dir, offset)
	if err != nil {
		http.Error(w, "could not read the trace", http.StatusInternalServerError)
		return
	}
	writeJSON(w, p)
}

// Stream timing: how often the trace file is checked, and how often an idle stream sends a comment so proxies and
// the browser keep it open.
var (
	streamPoll = 250 * time.Millisecond
	streamPing = 15 * time.Second
)

// stream follows a session's trace as Server-Sent Events: each message is a Page read from where the last one
// ended (Reset when the file rotated). It starts at ?offset= and runs until the browser goes away.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.dir(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 2000\n\n")
	fl.Flush()
	tick := time.NewTicker(streamPoll)
	defer tick.Stop()
	lastWrite := time.Now()
	var file os.FileInfo // the trace being followed: another file at the same name means it rotated
	file, _ = os.Stat(filepath.Join(dir, trace.File))
	for {
		reset := false
		if st, err := os.Stat(filepath.Join(dir, trace.File)); err == nil {
			if file != nil && !os.SameFile(file, st) {
				offset, reset = 0, true
			}
			file = st
		}
		p, err := trace.Read(dir, offset)
		p.Reset = p.Reset || reset
		if err == nil && (len(p.Events) > 0 || p.Reset) {
			b, _ := json.Marshal(p)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			fl.Flush()
			offset, lastWrite = p.Next, time.Now()
			if p.Next < p.Size { // more is already there: read it at once
				continue
			}
		} else if err == nil && p.Next != offset {
			offset = p.Next // skipped an unreadable line
		}
		if time.Since(lastWrite) >= streamPing {
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
			lastWrite = time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

// maxOutput bounds an output file served to the browser.
const maxOutput = 32 << 20

func (s *Server) output(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.dir(r.PathValue("id"))
	name := r.PathValue("name")
	if !ok || name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(dir, "outputs", name)
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if st.Size() > maxOutput {
		http.Error(w, "output file too large to show; it is "+p, http.StatusRequestEntityTooLarge)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8") // never rendered as HTML
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil && !errors.Is(err, net.ErrClosed) {
		return
	}
}
