package traceweb

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"larik/internal/session"
	"larik/internal/trace"
)

func fixture(t *testing.T) (*Server, string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "20261228-1")
	if err := os.MkdirAll(filepath.Join(dir, "outputs"), 0o700); err != nil {
		t.Fatal(err)
	}
	info, _ := json.Marshal(session.Info{Title: "fix the bug", Workdir: "/w", Provider: "local", Model: "m", Updated: time.Now()})
	os.WriteFile(filepath.Join(dir, "info.json"), info, 0o600)
	os.WriteFile(filepath.Join(dir, trace.File), []byte(`{"t":"2026-12-28T10:00:00Z","task":"1","type":"task_start"}`+"\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "outputs", "turn-001-1.txt"), []byte("<b>output</b>"), 0o600)
	os.WriteFile(filepath.Join(home, "secret.txt"), []byte("no"), 0o600)
	s, err := New(home)
	if err != nil {
		t.Fatal(err)
	}
	s.port = 4567
	return s, "20261228-1"
}

func get(s *Server, path, host, cookie string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = host
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: s.cookie(), Value: cookie})
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestAllowedHostIsAnAddressOnly(t *testing.T) {
	s, _ := fixture(t)
	if s.AllowHost("desktop.example") == nil || s.AllowHost("") == nil {
		t.Fatal("a host name was accepted: it would reopen DNS rebinding")
	}
	if w := get(s, "/api/sessions", "192.0.2.4:4567", s.token); w.Code != http.StatusForbidden {
		t.Fatalf("alias before it is allowed: %d", w.Code)
	}
	if err := s.AllowHost("192.0.2.4"); err != nil {
		t.Fatal(err)
	}
	if w := get(s, "/api/sessions", "192.0.2.4:4567", s.token); w.Code != http.StatusOK {
		t.Fatalf("allowed alias: %d", w.Code)
	}
	if w := get(s, "/api/sessions", "192.0.2.4:9999", s.token); w.Code != http.StatusForbidden {
		t.Fatalf("alias on another port: %d", w.Code)
	}
}

func TestCookieNamesThePort(t *testing.T) {
	s, _ := fixture(t)
	other, _ := fixture(t)
	other.port = 4568
	if s.cookie() == other.cookie() {
		t.Fatal("two inspectors in one browser would replace each other's cookie")
	}
	c := get(s, "/?token="+s.token, "127.0.0.1:4567", "").Result().Cookies()
	if len(c) != 1 || c[0].Name != "larik_trace_4567" {
		t.Fatalf("cookie = %+v", c)
	}
}

func TestTokenCookieAndHost(t *testing.T) {
	s, _ := fixture(t)
	host := "127.0.0.1:4567"
	if w := get(s, "/", host, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie: %d", w.Code)
	}
	if w := get(s, "/?token=wrong", host, ""); w.Code != http.StatusForbidden {
		t.Fatalf("wrong token: %d", w.Code)
	}
	w := get(s, "/?token="+s.token, host, "")
	c := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || len(c) != 1 || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode || w.Header().Get("Location") != "/" {
		t.Fatalf("token exchange: %d %+v", w.Code, c)
	}
	for _, h := range []string{"evil.example:4567", "127.0.0.1:9999", "localhost.evil:4567"} {
		if w := get(s, "/api/sessions", h, s.token); w.Code != http.StatusForbidden {
			t.Fatalf("host %s: %d", h, w.Code)
		}
	}
	if w := get(s, "/", "localhost:4567", s.token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Larik trace") {
		t.Fatalf("app: %d", w.Code)
	}
	if csp := get(s, "/", host, s.token).Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe") {
		t.Fatalf("csp = %q", csp)
	}
	r := httptest.NewRequest("POST", "/api/sessions", nil)
	r.Host = host
	r.AddCookie(&http.Cookie{Name: s.cookie(), Value: s.token})
	pw := httptest.NewRecorder()
	s.Handler().ServeHTTP(pw, r)
	if pw.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", pw.Code)
	}
}

func TestAPI(t *testing.T) {
	s, id := fixture(t)
	host, tok := "127.0.0.1:4567", s.token
	var list []Session
	if err := json.Unmarshal(get(s, "/api/sessions", host, tok).Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].ID != id || list[0].TraceBytes == 0 {
		t.Fatalf("sessions = %+v %v", list, err)
	}
	var p trace.Page
	if err := json.Unmarshal(get(s, "/api/sessions/"+id+"/events?offset=0", host, tok).Body.Bytes(), &p); err != nil || len(p.Events) != 1 || p.Next == 0 {
		t.Fatalf("events = %+v %v", p, err)
	}
	w := get(s, "/api/sessions/"+id+"/outputs/turn-001-1.txt", host, tok)
	if w.Code != 200 || w.Body.String() != "<b>output</b>" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("output: %d %q %q", w.Code, w.Body.String(), w.Header().Get("Content-Type"))
	}
	for _, path := range []string{
		"/api/sessions/nope/events", "/api/sessions/../events", "/api/sessions/" + id + "/outputs/..%2F..%2F..%2Fsecret.txt",
		"/api/sessions/" + id + "/outputs/.hidden", "/api/sessions/" + id + "/outputs/missing.txt",
	} {
		if w := get(s, path, host, tok); w.Code == 200 {
			t.Fatalf("%s served: %q", path, w.Body.String())
		}
	}
}

func TestStreamFollowsAppendsAndRotation(t *testing.T) {
	streamPoll = 10 * time.Millisecond
	s, id := fixture(t)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	s.port = ts.Listener.Addr().(*net.TCPAddr).Port
	req, _ := http.NewRequest("GET", ts.URL+"/api/sessions/"+id+"/stream?offset=0", nil)
	req.AddCookie(&http.Cookie{Name: s.cookie(), Value: s.token})
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("%v %v", res, err)
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	next := func() trace.Page {
		t.Helper()
		done := make(chan trace.Page, 1)
		go func() {
			for sc.Scan() {
				if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
					var p trace.Page
					json.Unmarshal([]byte(d), &p)
					done <- p
					return
				}
			}
		}()
		select {
		case p := <-done:
			return p
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
		return trace.Page{}
	}
	if p := next(); len(p.Events) != 1 {
		t.Fatalf("first page = %+v", p)
	}
	dir := filepath.Join(s.Home, "sessions", id)
	f, _ := os.OpenFile(filepath.Join(dir, trace.File), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"t":"2026-12-28T10:00:01Z","task":"1","type":"task_end"}` + "\n")
	f.Close()
	if p := next(); len(p.Events) != 1 || !strings.Contains(string(p.Events[0]), "task_end") || p.Reset {
		t.Fatalf("appended page = %+v", p)
	}
	os.Rename(filepath.Join(dir, trace.File), filepath.Join(dir, trace.Rotated))
	// The new file is already longer than the old offset: only its identity shows it is another file.
	os.WriteFile(filepath.Join(dir, trace.File), []byte(strings.Repeat(`{"t":"2026-12-28T10:00:02Z","task":"2","type":"task_start"}`+"\n", 5)), 0o600)
	if p := next(); !p.Reset || len(p.Events) != 5 {
		t.Fatalf("rotation not reported: %+v", p)
	}
}
