package desktop

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

func phoneTestServer(t *testing.T) *phoneServer {
	t.Helper()
	t.Setenv("LARIK_DESKTOP_DIR", filepath.Join(t.TempDir(), "desktop"))
	t.Setenv("LARIK_PHONE_ADDR", "127.0.0.1:0")
	s := &phoneServer{a: &App{}}
	t.Cleanup(s.stop)
	return s
}

func TestPhonePairingTakesTheCodeOnceAndBurnsAfterWrongTries(t *testing.T) {
	s := phoneTestServer(t)
	if _, err := s.pair("ABCDEFGH", "x"); err == nil {
		t.Fatal("paired with no pairing open")
	}
	open, err := s.openPairing()
	if err != nil {
		t.Fatal(err)
	}
	code, url := open.Code, open.URL
	if !strings.HasPrefix(url, "https://") || len(code) != 9 || code[4] != '-' || !strings.HasPrefix(open.Link, url+"/#pair=") {
		t.Fatalf("pairing shows %q at %q, link %q", code, url, open.Link)
	}
	if _, err := s.pair("WRONG-CODE", "x"); err == nil {
		t.Fatal("a wrong code paired")
	}
	token, err := s.pair(strings.ToLower(code), "  My iPhone ")
	if err != nil {
		t.Fatalf("the shown code, as typed in lower case, did not pair: %v", err)
	}
	if _, err := s.pair(code, "again"); err == nil {
		t.Fatal("a code paired twice")
	}
	list := s.list()
	if len(list) != 1 || list[0].Name != "My iPhone" || list[0].Hash != "" {
		t.Fatalf("list = %+v", list)
	}
	if got := loadPhones(); len(got) != 1 || got[0].Hash != tokenHash(token) || strings.Contains(got[0].Hash, token) {
		t.Fatalf("saved %+v; want only the token's hash", got)
	}

	r := httptest.NewRequest("GET", "/api/state", nil)
	r.AddCookie(&http.Cookie{Name: phoneCookie, Value: token})
	if _, ok := s.phone(r); !ok {
		t.Fatal("the paired token was refused")
	}
	if err := s.revoke(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.phone(r); ok {
		t.Fatal("a revoked token still works")
	}

	code = must(s.openPairing()).Code
	for range pairCodeTries {
		s.pair("ZZZZ-ZZZZ", "x")
	}
	if _, err := s.pair(code, "x"); err == nil {
		t.Fatalf("the code still paired after %d wrong tries", pairCodeTries)
	}
}

func TestPhoneHTTPRefusesWhatIsNotFromAPairedPhone(t *testing.T) {
	s := phoneTestServer(t)
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	do := func(method, path, body string, hdr map[string]string, cookie string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: phoneCookie, Value: cookie})
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	for _, path := range []string{"/api/state", "/api/events", "/api/term?m=local&s=x"} {
		if res := do("GET", path, "", nil, ""); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s without pairing: %d", path, res.StatusCode)
		}
	}
	if res := do("GET", "/api/state", "", nil, "made-up"); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("a made-up token: %d", res.StatusCode)
	}

	code := must(s.openPairing()).Code
	if res := do("POST", "/api/pair", `{"code":"`+code+`"}`, nil, ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("pairing without X-Larik: %d", res.StatusCode)
	}
	if res := do("POST", "/api/pair", `{"code":"`+code+`"}`, map[string]string{"X-Larik": "1", "Origin": "http://evil.example"}, ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("pairing from another origin: %d", res.StatusCode)
	}
	res := do("POST", "/api/pair", `{"code":"`+code+`","name":"Pixel"}`, map[string]string{"X-Larik": "1"}, "")
	var token string
	for _, c := range res.Cookies() {
		if c.Name == phoneCookie {
			token = c.Value
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("cookie %+v is not HttpOnly and SameSite=Strict", c)
			}
		}
	}
	if res.StatusCode != http.StatusOK || token == "" {
		t.Fatalf("pairing: %d, token %q", res.StatusCode, token)
	}
	if res := do("POST", "/api/input?m=local&s=x", "ls\r", nil, token); res.StatusCode != http.StatusForbidden {
		t.Errorf("input without X-Larik: %d", res.StatusCode)
	}
	if res := do("POST", "/api/input?m=local&s=x", "ls\r", map[string]string{"X-Larik": "1"}, token); res.StatusCode == http.StatusNoContent {
		t.Errorf("input to a session that does not exist was taken")
	}

	if res := do("GET", "/", "", nil, ""); res.StatusCode != http.StatusOK || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("the app: %d, headers %v", res.StatusCode, res.Header)
	}
	if res := do("GET", "/embed.go", "", nil, ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("the Go source is served: %d", res.StatusCode)
	}
}

func TestPhoneMachinesListSessionsOfEveryConnectedMachine(t *testing.T) {
	a := feedApp(t)
	ms := a.phoneMachines()
	if len(ms) != 3 || ms[0].ID != localMachine || !ms[0].Local {
		t.Fatalf("machines = %+v; want this one first, then the others", ms)
	}
	byID := map[string]phoneMachine{}
	for _, m := range ms {
		byID[m.ID] = m
	}
	prod := byID["ssh:prod"]
	if !prod.Online || prod.Host != "ssh prod" || prod.Glyph != "server" || len(prod.Workspaces) != 1 {
		t.Fatalf("prod = %+v", prod)
	}
	got := map[string]phonePane{}
	for _, p := range prod.Workspaces[0].Panes {
		got[p.SID] = p
	}
	if _, ok := got["r4"]; ok || len(got) != 3 {
		t.Fatalf("prod's sessions = %+v; want the three live ones", got)
	}
	if r1 := got["r1"]; r1.Status.State != string(ps.Blocked) || r1.Status.Msg != "deploy?" || r1.Dir != "/srv/api" {
		t.Errorf("r1 = %+v", r1)
	}
	if r3 := got["r3"]; r3.Status.State != string(ps.Idle) {
		t.Errorf("an idle shell = %+v", r3)
	}
	if dev := byID["ssh:dev"]; dev.Online || len(dev.Workspaces) != 0 {
		t.Errorf("a lost machine = %+v", dev)
	}
}

// A phone attaches without resizing the session, and what it types reaches
// the program.
func TestWatchKeepsTheSessionSizeAndTypes(t *testing.T) {
	client := startTestServer(t)
	in, err := client.Create(rex.CreateOptions{Command: []string{"cat"}, Cols: 117, Rows: 33})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := client.Watch(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("hello phone\r")); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	deadline := time.Now().Add(3 * time.Second)
	buf := make([]byte, 4096)
	for !strings.Contains(got.String(), "hello phone") {
		conn.SetReadDeadline(deadline)
		n, err := conn.Read(buf)
		got.Write(buf[:n])
		if err != nil && err != io.EOF {
			t.Fatalf("read %q: %v", got.String(), err)
		}
	}
	list, err := client.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.ID == in.ID && (s.Cols != 117 || s.Rows != 33) {
			t.Fatalf("the session is %dx%d after a phone attached; want 117x33", s.Cols, s.Rows)
		}
	}
}

// End to end over HTTP: pair, list a real session, stream its terminal and
// type into it, as the phone app does.
func TestPhoneStreamsAndTypesIntoARealSession(t *testing.T) {
	client := startTestServer(t)
	t.Setenv("LARIK_PHONE_ADDR", "127.0.0.1:0")
	in, err := client.Create(rex.CreateOptions{Command: []string{"cat"}, Cols: 101, Rows: 29})
	if err != nil {
		t.Fatal(err)
	}
	hello, _ := client.Hello()
	a := &App{client: client, hello: hello}
	a.hosts = map[string]*hostConn{localMachine: {m: machine{ID: localMachine, Name: "This Mac"}, client: client, hello: hello,
		state: connReady, watch: sessionWatch{sessions: map[string]rex.SessionInfo{in.ID: in}}}}
	a.current = "elsewhere" // list the machine's sessions, not tabs
	// This goroutine stands in for the window's thread.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				a.runPosted()
			}
		}
	}()
	s := &phoneServer{a: a}
	defer s.stop()
	srv := httptest.NewServer(s.handler())
	defer srv.Close()

	code := must(s.openPairing()).Code
	req, _ := http.NewRequest("POST", srv.URL+"/api/pair", strings.NewReader(`{"code":"`+code+`"}`))
	req.Header.Set("X-Larik", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	cookie := res.Cookies()[0]
	get := func(path string) *http.Response {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.AddCookie(cookie)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	res = get("/api/state")
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), `"sid":"`+in.ID+`"`) || !strings.Contains(string(body), `"cols":101`) {
		t.Fatalf("state %d: %s", res.StatusCode, body)
	}

	term := get("/api/term?m=local&s=" + in.ID)
	defer term.Body.Close()
	if term.StatusCode != 200 {
		t.Fatalf("term: %d", term.StatusCode)
	}
	req, _ = http.NewRequest("POST", srv.URL+"/api/input?m=local&s="+in.ID, strings.NewReader("typed on the phone\r"))
	req.Header.Set("X-Larik", "1")
	req.AddCookie(cookie)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusNoContent {
		t.Fatalf("input: %v %v", res, err)
	}
	got := make(chan string, 1)
	go func() {
		var out strings.Builder
		lines := bufio.NewScanner(term.Body)
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				b, _ := base64.StdEncoding.DecodeString(data)
				out.Write(b)
				if strings.Contains(out.String(), "typed on the phone") {
					got <- out.String()
					return
				}
			}
		}
	}()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("what the phone typed never came back on its terminal stream")
	}
	list, _ := client.List()
	for _, info := range list {
		if info.ID == in.ID && (info.Cols != 101 || info.Rows != 29) {
			t.Fatalf("session resized to %dx%d", info.Cols, info.Rows)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// The QR code's secret pairs a phone as the typed code does, once, and says
// who paired; a new pairing makes the old secret useless.
func TestPhoneQRSecretPairsOnce(t *testing.T) {
	s := phoneTestServer(t)
	var paired []string
	s.onPaired = func(name string) { paired = append(paired, name) }
	old := must(s.openPairing())
	open := must(s.openPairing())
	_, secret, _ := strings.Cut(open.Link, "#pair=")
	_, oldSecret, _ := strings.Cut(old.Link, "#pair=")
	if _, err := s.pair(oldSecret, "x"); err == nil {
		t.Fatal("the secret of a replaced pairing paired")
	}
	if _, err := s.pair(secret, "iPhone"); err != nil {
		t.Fatalf("the QR secret did not pair: %v", err)
	}
	if _, err := s.pair(secret, "again"); err == nil {
		t.Fatal("the QR secret paired twice")
	}
	if _, err := s.pair(open.Code, "typed"); err == nil {
		t.Fatal("the typed code still paired after the QR code was used")
	}
	if len(paired) != 1 || paired[0] != "iPhone" {
		t.Fatalf("told of %q", paired)
	}
}

func TestQRImageHasAQuietZone(t *testing.T) {
	img, err := qrImage("http://192.168.1.20:7787/#pair=" + strings.Repeat("A", 32))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	if b.Dx() != b.Dy() || b.Dx() < 29 {
		t.Fatalf("bounds %v", b)
	}
	for i := range 4 {
		for j := range b.Dx() {
			for _, p := range [][2]int{{i, j}, {j, i}, {b.Dx() - 1 - i, j}, {j, b.Dy() - 1 - i}} {
				if r, _, _, _ := img.At(p[0], p[1]).RGBA(); r != 0xffff {
					t.Fatalf("pixel %v of the quiet zone is dark", p)
				}
			}
		}
	}
	// The finder pattern's corner, just inside the quiet zone, is dark.
	if r, _, _, _ := img.At(4, 4).RGBA(); r != 0 {
		t.Fatal("no finder pattern at the top left")
	}
}
