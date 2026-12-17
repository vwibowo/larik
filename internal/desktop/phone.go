package desktop

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
	"larik/web/mobile"
)

// The phone server lets paired phones follow and type into Desktop's
// terminal sessions, on every machine Desktop is connected to, from the
// PWA in web/mobile. It stays off until a phone is paired.
//
// Pairing: Desktop shows, on its own screen, a QR code of the address with a
// one-time secret, and a short code to type for a phone that can't scan. The
// phone sends either and gets a token in a cookie. Only the token's
// hash is kept, in phones.json; `larik desktop phone revoke` ends it.
//
// It speaks HTTPS with a certificate of Larik's own CA (phone_tls.go). Plain
// HTTP on the same port serves only the setup page, where a phone installs
// that CA, and sends the rest to HTTPS.

// phoneAddr is where the phone server listens.
func phoneAddr() string {
	if a := os.Getenv("LARIK_PHONE_ADDR"); a != "" {
		return a
	}
	return ":7787"
}

const (
	phoneCookie      = "larik_phone"
	pairCodeLife     = 10 * time.Minute
	pairCodeTries    = 5
	phoneInputIdle   = 2 * time.Minute
	phoneStateEvery  = time.Second
	phoneMaxInput    = 64 << 10
	pairCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

// pairedPhone is a phone that may use the server.
type pairedPhone struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Hash     string    `json:"hash"` // sha256 of the token, hex
	Paired   time.Time `json:"paired"`
	LastSeen time.Time `json:"lastSeen,omitzero"`
	// Push is where the phone gets notifications, when it turned them on.
	Push *pushSub `json:"push,omitempty"`
	// Notifications tells, in list's copies, that Push is set.
	Notifications bool `json:"notifications,omitempty"`
}

// phoneServer is the server and what it keeps.
type phoneServer struct {
	a *App

	mu     sync.Mutex
	phones []pairedPhone
	code   string // the open pairing code, "" when none
	link   string // the secret in the QR code, open while code is
	expiry time.Time
	// onPaired is told the name of a phone as it pairs.
	onPaired func(name string)
	fails    int
	saved    time.Time // when lastSeen was saved last
	srv      *http.Server
	tls      *phoneTLS
	push     pushState
	addr     string
	inputs   map[string]*phoneInput
}

func phonesPath() string { return filepath.Join(rex.Dir(), "phones.json") }

func loadPhones() []pairedPhone {
	data, err := os.ReadFile(phonesPath())
	if err != nil {
		return nil
	}
	var phones []pairedPhone
	if json.Unmarshal(data, &phones) != nil {
		return nil
	}
	return phones
}

// savePhones writes the list; s.mu is held.
func (s *phoneServer) savePhones() error {
	data, err := json.MarshalIndent(s.phones, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(phonesPath()), 0o700); err != nil {
		return err
	}
	tmp := phonesPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, phonesPath())
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func newPairCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	out := make([]byte, 8)
	for i, c := range b {
		out[i] = pairCodeAlphabet[int(c)%len(pairCodeAlphabet)]
	}
	return string(out)
}

// normalizeCode drops what a person adds when typing a code.
func normalizeCode(c string) string {
	c = strings.ToUpper(c)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, c)
}

// phone returns the paired phone of a request's cookie.
func (s *phoneServer) phone(r *http.Request) (pairedPhone, bool) {
	c, err := r.Cookie(phoneCookie)
	if err != nil || c.Value == "" {
		return pairedPhone{}, false
	}
	h := tokenHash(c.Value)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.phones {
		if subtle.ConstantTimeCompare([]byte(s.phones[i].Hash), []byte(h)) == 1 {
			s.phones[i].LastSeen = time.Now()
			if time.Since(s.saved) > time.Minute {
				s.saved = time.Now()
				_ = s.savePhones()
			}
			return s.phones[i], true
		}
	}
	return pairedPhone{}, false
}

// paired tells that the phone with hash is still paired.
func (s *phoneServer) paired(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.phones, func(p pairedPhone) bool { return p.Hash == hash })
}

// pairing is an open pairing as Desktop shows it.
type pairing struct {
	Code    string    // to type, as ABCD-EFGH
	URL     string    // the server, to open
	Link    string    // the URL with the secret, for the QR code
	Expires time.Time // when both stop working
	// Setup is the plain-HTTP page that installs Larik's CA on a phone, and
	// Fingerprint the CA's, to compare with what the phone shows.
	Setup, Fingerprint string
}

// openPairing starts the server if it is off and opens a pairing: a code to
// type and a secret for the QR code, either of which pairs one phone.
func (s *phoneServer) openPairing() (pairing, error) {
	if err := s.start(); err != nil {
		return pairing{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.code, s.link, s.expiry, s.fails = newPairCode(), randomToken(24), time.Now().Add(pairCodeLife), 0
	url := phoneURL(s.addr)
	// The secret goes in the fragment, which a browser never sends to a
	// server nor in a Referer: the app reads it and posts it. It is only
	// ever in an https address.
	return pairing{Code: s.code[:4] + "-" + s.code[4:], URL: url, Link: url + "/#pair=" + s.link, Expires: s.expiry,
		Setup: "http://" + strings.TrimPrefix(url, "https://") + "/setup", Fingerprint: s.tls.fingerprint()}, nil
}

func (s *phoneServer) closePairing() {
	s.mu.Lock()
	s.code, s.link = "", ""
	s.mu.Unlock()
}

// pair checks a typed code or the QR code's secret and pairs a phone,
// returning its token.
func (s *phoneServer) pair(code, name string) (string, error) {
	token, name, err := s.pairLocked(code, name)
	if err == nil && s.onPaired != nil {
		s.onPaired(name)
	}
	return token, err
}

func (s *phoneServer) pairLocked(code, name string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.code == "" || time.Now().After(s.expiry) {
		s.code, s.link = "", ""
		return "", "", errors.New("no pairing is open; choose Pair a Phone in Larik Desktop")
	}
	typed := subtle.ConstantTimeCompare([]byte(normalizeCode(code)), []byte(s.code)) == 1
	scanned := subtle.ConstantTimeCompare([]byte(code), []byte(s.link)) == 1
	if !typed && !scanned {
		s.fails++
		if s.fails >= pairCodeTries {
			s.code, s.link = "", ""
			return "", "", errors.New("too many wrong codes; start pairing again in Larik Desktop")
		}
		return "", "", errors.New("that code is not right")
	}
	s.code, s.link = "", ""
	name = strings.TrimSpace(name)
	if len(name) > 64 {
		name = name[:64]
	}
	if name == "" {
		name = "Phone"
	}
	token := randomToken(32)
	s.phones = append(s.phones, pairedPhone{ID: randomToken(6), Name: name, Hash: tokenHash(token), Paired: time.Now()})
	if err := s.savePhones(); err != nil {
		s.phones = s.phones[:len(s.phones)-1]
		return "", "", err
	}
	return token, name, nil
}

// revoke unpairs a phone.
func (s *phoneServer) revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.phones, func(p pairedPhone) bool { return p.ID == id })
	if i < 0 {
		return fmt.Errorf("no paired phone %q", id)
	}
	s.phones = slices.Delete(s.phones, i, i+1)
	return s.savePhones()
}

func (s *phoneServer) list() []pairedPhone {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]pairedPhone, len(s.phones))
	for i, p := range s.phones {
		p.Hash = ""
		p.Notifications, p.Push = p.Push != nil, nil
		out[i] = p
	}
	return out
}

// start listens, once.
func (s *phoneServer) start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		return nil
	}
	if s.tls == nil {
		t, err := loadPhoneTLS()
		if err != nil {
			return err
		}
		s.tls = t
	}
	if _, err := s.tls.certificate(phoneIPs()); err != nil {
		return fmt.Errorf("the phone server's certificate: %w", err)
	}
	ln, err := net.Listen("tcp", phoneAddr())
	if err != nil {
		return fmt.Errorf("the phone server could not listen on %s: %w", phoneAddr(), err)
	}
	s.addr = ln.Addr().String()
	srv := &http.Server{Handler: s.secureHandler(), ReadHeaderTimeout: 10 * time.Second}
	ln = newSniffListener(ln, s.tls.config())
	s.srv = srv
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("phone server: %v", err)
		}
	}()
	return nil
}

func (s *phoneServer) stop() {
	s.mu.Lock()
	srv := s.srv
	s.srv = nil
	for k, in := range s.inputs {
		in.conn.Close()
		delete(s.inputs, k)
	}
	s.mu.Unlock()
	if srv != nil {
		srv.Close()
	}
}

// phoneURL is the address a phone on the local network opens.
func phoneURL(addr string) string {
	_, port, _ := net.SplitHostPort(addr)
	host := "localhost"
	if ip := lanIP(); ip != "" {
		host = ip
	}
	return "https://" + net.JoinHostPort(host, port)
}

// lanIP is this computer's address on a private network, IPv4 first.
func lanIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var v6 string
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || !n.IP.IsPrivate() {
			continue
		}
		if n.IP.To4() != nil {
			return n.IP.String()
		}
		if v6 == "" {
			v6 = n.IP.String()
		}
	}
	return v6
}

// --- HTTP ---------------------------------------------------------------

func (s *phoneServer) handler() http.Handler {
	mux := http.NewServeMux()
	var files fs.FS = mobile.FS
	// For working on the app: serve it from disk, as it is edited.
	if dir := os.Getenv("LARIK_PHONE_WEB"); dir != "" {
		files = os.DirFS(dir)
	}
	static := http.FileServerFS(files)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".go") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/sw.js" || r.URL.Path == "/index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		// The setup page asks this, cross-origin, to learn that the phone
		// trusts the certificate now; it says nothing else.
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/pair", s.handlePair)
	mux.HandleFunc("GET /api/state", s.auth(s.handleState))
	mux.HandleFunc("GET /api/events", s.auth(s.handleEvents))
	mux.HandleFunc("GET /api/term", s.auth(s.handleTerm))
	mux.HandleFunc("POST /api/input", s.auth(s.handleInput))
	mux.HandleFunc("GET /api/push", s.auth(s.handlePushGet))
	mux.HandleFunc("POST /api/push", s.auth(s.handlePushSet))
	mux.HandleFunc("DELETE /api/push", s.auth(s.handlePushDelete))
	mux.HandleFunc("POST /api/push/test", s.auth(s.handlePushTest))
	return headers(mux)
}

// secureHandler serves the app over TLS only. Over plain HTTP it serves the
// setup page and the CA's certificate, and sends the rest to HTTPS.
func (s *phoneServer) secureHandler() http.Handler {
	app := s.handler()
	setup := s.setupHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			app.ServeHTTP(w, r)
			return
		}
		setup.ServeHTTP(w, r)
	})
}

func (s *phoneServer) setupHandler() http.Handler {
	var files fs.FS = mobile.FS
	if dir := os.Getenv("LARIK_PHONE_WEB"); dir != "" {
		files = os.DirFS(dir)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /setup", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, files, "setup.html")
	})
	mux.HandleFunc("GET /icon.svg", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, files, "icon.svg") })
	mux.HandleFunc("GET /larik-ca.crt", func(w http.ResponseWriter, r *http.Request) {
		// This content type has iOS offer the certificate as a profile and
		// Android as a CA certificate to install.
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="larik-ca.crt"`)
		_, _ = w.Write(s.tls.ca.Raw)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			jsonError(w, http.StatusForbidden, "use https")
			return
		}
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/setup", http.StatusFound)
			return
		}
		http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusFound)
	})
	return headers(mux)
}

func headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

// sameOrigin guards the requests that change something: the app sends
// X-Larik, which a page elsewhere cannot without a preflight this server
// never allows, and its Origin, when sent, is this server.
func sameOrigin(r *http.Request) bool {
	if r.Header.Get("X-Larik") != "1" {
		return false
	}
	o := r.Header.Get("Origin")
	return o == "" || strings.TrimPrefix(strings.TrimPrefix(o, "http://"), "https://") == r.Host
}

type phoneHandler func(w http.ResponseWriter, r *http.Request, p pairedPhone)

func (s *phoneServer) auth(h phoneHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.phone(r)
		if !ok {
			jsonError(w, http.StatusUnauthorized, "this phone is not paired")
			return
		}
		if r.Method != http.MethodGet && !sameOrigin(r) {
			jsonError(w, http.StatusForbidden, "request refused")
			return
		}
		h(w, r, p)
	}
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *phoneServer) handlePair(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		jsonError(w, http.StatusForbidden, "request refused")
		return
	}
	var body struct{ Code, Name string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	token, err := s.pair(body.Code, body.Name)
	if err != nil {
		jsonError(w, http.StatusForbidden, err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{Name: phoneCookie, Value: token, Path: "/", MaxAge: 400 * 24 * 3600,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"paired": true})
}

func (s *phoneServer) handleState(w http.ResponseWriter, r *http.Request, _ pairedPhone) {
	state, err := s.a.phoneState()
	if err != nil {
		jsonError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(state)
}

// handleEvents streams the state as server-sent events whenever it changes.
func (s *phoneServer) handleEvents(w http.ResponseWriter, r *http.Request, p pairedPhone) {
	flush, ok := w.(http.Flusher)
	if !ok {
		jsonError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	tick := time.NewTicker(phoneStateEvery)
	defer tick.Stop()
	var last []byte
	idle := 0
	for {
		state, err := s.a.phoneState()
		switch {
		case !s.paired(p.Hash):
			return
		case err == nil && !bytes.Equal(state, last):
			last, idle = state, 0
			if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", state); err != nil {
				return
			}
			flush.Flush()
		default:
			if idle++; idle >= 25 {
				idle = 0
				if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
					return
				}
				flush.Flush()
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}

// handleTerm streams a session's terminal: a snapshot at the size it has
// in Desktop, then its output, as base64 server-sent events.
func (s *phoneServer) handleTerm(w http.ResponseWriter, r *http.Request, p pairedPhone) {
	flush, ok := w.(http.Flusher)
	if !ok {
		jsonError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	client, err := s.a.phoneSession(r.URL.Query().Get("m"), r.URL.Query().Get("s"))
	if err != nil {
		jsonError(w, http.StatusNotFound, err.Error())
		return
	}
	conn, err := client.Watch(r.URL.Query().Get("s"))
	if err != nil {
		jsonError(w, http.StatusBadGateway, "could not attach to the session")
		return
	}
	defer conn.Close()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	flush.Flush()
	// Hang up when the phone leaves or is unpaired.
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-r.Context().Done():
				conn.Close()
				return
			case <-t.C:
				if !s.paired(p.Hash) {
					conn.Close()
					return
				}
			}
		}
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			if _, werr := fmt.Fprintf(w, "data: %s\n\n", base64.StdEncoding.EncodeToString(buf[:n])); werr != nil {
				return
			}
			flush.Flush()
		}
		if err != nil {
			_, _ = io.WriteString(w, "event: end\ndata: \n\n")
			flush.Flush()
			return
		}
	}
}

// phoneInput is a connection attached to a session for typing into it.
// What the session prints to it is drained; it closes when unused a while.
type phoneInput struct {
	conn net.Conn
	used time.Time
}

func (s *phoneServer) handleInput(w http.ResponseWriter, r *http.Request, _ pairedPhone) {
	machineID, sid := r.URL.Query().Get("m"), r.URL.Query().Get("s")
	data, err := io.ReadAll(io.LimitReader(r.Body, phoneMaxInput+1))
	if err != nil || len(data) == 0 || len(data) > phoneMaxInput {
		jsonError(w, http.StatusBadRequest, "invalid input")
		return
	}
	client, err := s.a.phoneSession(machineID, sid)
	if err != nil {
		jsonError(w, http.StatusNotFound, err.Error())
		return
	}
	key := machineID + "\x00" + sid
	s.mu.Lock()
	in := s.inputs[key]
	s.mu.Unlock()
	if in == nil {
		conn, err := client.Watch(sid)
		if err != nil {
			jsonError(w, http.StatusBadGateway, "could not attach to the session")
			return
		}
		in = &phoneInput{conn: conn}
		go func() { _, _ = io.Copy(io.Discard, conn) }()
		s.mu.Lock()
		if s.inputs == nil {
			s.inputs = map[string]*phoneInput{}
			go s.reapInputs()
		}
		if old := s.inputs[key]; old != nil {
			conn.Close()
			in = old
		} else {
			s.inputs[key] = in
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	in.used = time.Now()
	s.mu.Unlock()
	if _, err := in.conn.Write(data); err != nil {
		s.mu.Lock()
		if s.inputs[key] == in {
			delete(s.inputs, key)
		}
		s.mu.Unlock()
		in.conn.Close()
		jsonError(w, http.StatusBadGateway, "the session did not take the input")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *phoneServer) reapInputs() {
	for range time.Tick(30 * time.Second) {
		s.mu.Lock()
		for k, in := range s.inputs {
			if time.Since(in.used) > phoneInputIdle {
				in.conn.Close()
				delete(s.inputs, k)
			}
		}
		s.mu.Unlock()
	}
}

// --- What the phone shows ------------------------------------------------

type phoneMachine struct {
	ID         string           `json:"id"`
	Name       string           `json:"name"`
	Host       string           `json:"host"`
	Glyph      string           `json:"glyph"`
	Local      bool             `json:"local,omitempty"`
	Online     bool             `json:"online"`
	Workspaces []phoneWorkspace `json:"workspaces"`
}

type phoneWorkspace struct {
	ID     int         `json:"id"`
	Name   string      `json:"name"`
	Active bool        `json:"active,omitempty"`
	Panes  []phonePane `json:"panes"`
}

type phonePane struct {
	ID     int         `json:"id"`
	SID    string      `json:"sid"`
	Kind   string      `json:"kind"`
	Dir    string      `json:"dir"`
	Size   phoneSize   `json:"size"`
	Status phoneStatus `json:"status"`
}

type phoneSize struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

type phoneStatus struct {
	App   string `json:"app"`
	State string `json:"state"`
	Msg   string `json:"msg"`
	At    int64  `json:"at"` // Unix milliseconds
}

// phoneState is what the phone's list shows, as JSON, read on the window's
// thread.
func (a *App) phoneState() ([]byte, error) {
	done := make(chan []byte, 1)
	a.onMain(func() {
		b, _ := json.Marshal(map[string]any{"machines": a.phoneMachines()})
		done <- b
	})
	select {
	case b := <-done:
		return b, nil
	case <-time.After(5 * time.Second):
		return nil, errors.New("Larik Desktop is not responding")
	}
}

// phoneSession finds the connection of a machine that has session sid.
func (a *App) phoneSession(machineID, sid string) (*rex.Client, error) {
	done := make(chan *rex.Client, 1)
	a.onMain(func() {
		h := a.hosts[machineID]
		if h.ready() {
			if in, ok := h.watch.sessions[sid]; ok && !in.Exited {
				done <- h.client
				return
			}
		}
		done <- nil
	})
	select {
	case c := <-done:
		if c == nil {
			return nil, errors.New("no such session")
		}
		return c, nil
	case <-time.After(5 * time.Second):
		return nil, errors.New("Larik Desktop is not responding")
	}
}

// phoneMachines lists the connected machines and their sessions. The
// machine the window shows has its tabs; another has one list of sessions.
func (a *App) phoneMachines() []phoneMachine {
	ids := make([]string, 0, len(a.hosts))
	for id := range a.hosts {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int {
		switch {
		case x == localMachine:
			return -1
		case y == localMachine:
			return 1
		}
		return strings.Compare(x, y)
	})
	out := []phoneMachine{}
	for _, id := range ids {
		h := a.hosts[id]
		if h == nil {
			continue
		}
		switch h.state {
		case connReady, connConnecting, connFailed, connLost:
		default:
			continue
		}
		m := phoneMachine{ID: id, Name: h.m.Name, Host: h.hello.Host.Model, Glyph: hostGlyph(h.helloHost(), h.m.remote()),
			Local: !h.m.remote(), Online: h.state == connReady, Workspaces: []phoneWorkspace{}}
		if h.m.remote() {
			m.Host = "ssh " + h.m.Target
		}
		if m.Host == "" {
			m.Host = h.hello.Host.Name
		}
		if !m.Online {
			out = append(out, m)
			continue
		}
		home := h.hello.Host.Home
		if id == a.current {
			for i, t := range a.tabs {
				ws := phoneWorkspace{ID: t.ID, Name: t.Name, Active: i == a.active, Panes: []phonePane{}}
				if ws.Name == "" {
					ws.Name = fmt.Sprintf("Tab %d", i+1)
				}
				for _, p := range t.panes() {
					in, ok := h.watch.sessions[p.SID]
					if p.terminalState() == nil || !ok || in.Exited {
						continue
					}
					pp := phoneSessionPane(in, home)
					pp.ID = p.ID
					if rec, ok := p.agentStatus(); ok {
						pp.Status = phoneStatusOf(rec, in)
					}
					if a.needsYou(p) && pp.Status.State != string(ps.Blocked) && pp.Status.State != string(ps.Error) {
						pp.Status.State = string(ps.Done)
					}
					ws.Panes = append(ws.Panes, pp)
				}
				m.Workspaces = append(m.Workspaces, ws)
			}
		} else {
			ws := phoneWorkspace{ID: 1, Name: "Sessions", Panes: []phonePane{}}
			for _, in := range h.watch.sessions {
				if !in.Exited {
					ws.Panes = append(ws.Panes, phoneSessionPane(in, home))
				}
			}
			slices.SortFunc(ws.Panes, func(x, y phonePane) int { return strings.Compare(x.SID, y.SID) })
			m.Workspaces = append(m.Workspaces, ws)
		}
		out = append(out, m)
	}
	return out
}

// phoneSessionPane describes a session from what its server says of it.
func phoneSessionPane(in rex.SessionInfo, home string) phonePane {
	p := phonePane{SID: in.ID, Kind: "terminal", Dir: shortDirIn(in.Dir, home), Size: phoneSize{in.Cols, in.Rows}}
	if rec, ok := urgentStatus(in.Status); ok {
		p.Status = phoneStatusOf(rec, in)
		return p
	}
	// To the minute: a program at work prints all the time, and the list
	// would change, and redraw on the phone, with every line.
	p.Status = phoneStatus{State: string(ps.Idle), At: in.LastOutput.Truncate(time.Minute).UnixMilli()}
	if !in.Idle {
		p.Status.State = string(ps.Working)
		p.Status.App = in.Program
		p.Status.Msg = strings.TrimSpace(in.Program + " " + strings.Join(in.Args, " "))
	}
	return p
}

func phoneStatusOf(rec rex.ProgramStatus, in rex.SessionInfo) phoneStatus {
	msg := rec.Msg
	if rec.State == ps.Blocked {
		msg = waitingFor(rec)
	}
	if msg == "" {
		msg = rec.Title
	}
	at := rec.Updated
	if at.IsZero() {
		at = in.LastOutput
	}
	return phoneStatus{App: rec.App, State: string(rec.State), Msg: msg, At: at.UnixMilli()}
}

// --- Desktop side ---------------------------------------------------------

// startPhone starts the server when phones are paired.
func (a *App) startPhone() {
	a.phone = &phoneServer{a: a, phones: loadPhones()}
	a.phone.onPaired = func(name string) { a.onMain(func() { a.phonePaired(name) }) }
	if len(a.phone.phones) > 0 {
		if err := a.phone.start(); err != nil {
			log.Print(err)
		}
	}
}

// pairPhone opens pairing and shows it on Desktop's own screen, in the
// pairing window (phone_window.go), so only a person looking at it can
// pair a phone.
func (a *App) pairPhone() error {
	if a.phone == nil {
		a.startPhone()
	}
	return a.showPairWindow()
}

// controlPhone answers `larik desktop phone`: pair, list and revoke.
func (a *App) controlPhone(request controlRequest) controlResponse {
	if a.phone == nil {
		a.startPhone()
	}
	switch request.Op {
	case "phone.pair":
		if err := a.pairPhone(); err != nil {
			return controlError(err)
		}
		return controlResponse{Data: map[string]any{"pairing": "open", "shown": "on the Larik Desktop screen"}}
	case "phone.list":
		return controlResponse{Data: a.phone.list()}
	case "phone.revoke":
		if a.win == nil {
			return controlResponse{Error: "revoking a phone needs the Larik Desktop window open"}
		}
		name := ""
		for _, p := range a.phone.list() {
			if p.ID == request.Phone {
				name = p.Name
			}
		}
		if name == "" {
			return controlResponse{Error: fmt.Sprintf("no paired phone %q", request.Phone)}
		}
		res, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Title: "Unpair " + name + "?",
			Message: name + " will stop seeing your sessions at once.", Buttons: []string{"Cancel", "Unpair"},
			DefaultButton: 0, CancelButton: 0})
		if err != nil || res.Button != 1 {
			return controlResponse{Error: "unpairing cancelled"}
		}
		return controlError(a.phone.revoke(request.Phone))
	}
	return controlResponse{Error: "unknown phone operation"}
}
