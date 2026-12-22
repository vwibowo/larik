package sandbox

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEnvironModes(t *testing.T) {
	env := []string{"PATH=/bin", "HOME=/h", "LC_ALL=C", "OPENAI_API_KEY=k", "MY_TOKEN=t", "FOO=bar", "SSH_AUTH_SOCK=/s", "KEEPME_KEY=1"}
	names := func(kv []string) string {
		var n []string
		for _, e := range kv {
			k, _, _ := strings.Cut(e, "=")
			n = append(n, k)
		}
		return strings.Join(n, " ")
	}
	c := &Confinement{environ: env, e: Env{Mode: "filter", Allow: []string{"keepme_key"}}}
	if got := names(c.Environ()); got != "PATH HOME LC_ALL FOO KEEPME_KEY" {
		t.Fatalf("filter: %s", got)
	}
	c = &Confinement{environ: env, e: Env{Mode: "clean", Allow: []string{"FOO"}, Deny: []string{"LC_*"}}}
	if got := names(c.Environ()); got != "PATH HOME FOO" {
		t.Fatalf("clean: %s", got)
	}
	c = &Confinement{environ: env, e: Env{Mode: "filter", Deny: []string{"FOO"}}}
	if got := names(c.Environ()); strings.Contains(got, "FOO") {
		t.Fatalf("a named deny must apply: %s", got)
	}
	c = &Confinement{environ: env}
	if c.Environ() != nil {
		t.Fatal("inherit means nil, so the child gets the process environment")
	}
	c = &Confinement{environ: []string{"SECRET=1"}, e: Env{Mode: "clean"}}
	if e := c.Environ(); e == nil || len(e) != 0 {
		t.Fatalf("an empty clean environment must be empty, not nil (nil would inherit everything): %#v", e)
	}
}

func TestNewFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		s Settings
		e Env
	}{
		{s: Settings{Mode: "strict"}}, {s: Settings{Mode: "project", Network: "some"}}, {e: Env{Mode: "wipe"}},
	} {
		if _, err := New(tc.s, tc.e, t.TempDir()); err == nil {
			t.Fatalf("%+v should be refused", tc)
		}
	}
	if runtime.GOOS == "darwin" {
		if _, err := New(Settings{Mode: "project", Write: []string{"relative/path"}}, Env{}, t.TempDir()); err == nil {
			t.Fatal("a relative path must be refused")
		}
	}
	if runtime.GOOS != "darwin" {
		if _, err := New(Settings{Mode: "project"}, Env{}, t.TempDir()); err == nil {
			t.Fatal("off macOS a requested sandbox must fail, not silently run unconfined")
		}
	}
}

func TestProfileContents(t *testing.T) {
	c := &Confinement{s: Settings{Mode: "project", Network: "none", AllowSockets: []string{"/tmp/x.sock"}}, home: "/Users/u", larik: "/Users/u/.larik"}
	p := c.profile("/work", "/Users/u/.larik/sessions/s1")
	for _, want := range []string{`(deny file-write*)`, `(subpath "/work")`, `(subpath "/Users/u/.larik/sessions/s1")`,
		`(deny file-read*`, `/Users/u/.ssh`, `/Users/u/.larik/auth.json`, `(deny network*)`,
		`(deny network-outbound (remote unix-socket))`, `/private/var/run/mDNSResponder`, `/tmp/x.sock`, `appleevents`} {
		if !strings.Contains(p, want) {
			t.Errorf("profile lacks %s", want)
		}
	}
	var writes string // the write rule only: config.json also appears, correctly, in the read rule (.docker/config.json)
	for _, l := range strings.Split(p, "\n") {
		if strings.HasPrefix(l, "(allow file-write*") {
			writes = l
		}
	}
	if strings.Contains(writes, `"/Users/u/.larik")`) || strings.Contains(writes, "config.json") ||
		strings.Contains(writes, `(subpath "/Users/u")`) {
		t.Error("the state folder and home must not be writable as a whole: the model could edit config.json or trust itself")
	}
	if q := quote(`a"b\c`); q != `"a\"b\\c"` {
		t.Fatalf("quote: %s", q)
	}
}

// ---- the real thing, on macOS ----------------------------------------------------------------------------- //

func realSandbox(t *testing.T, s Settings) (*Confinement, string, string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("Seatbelt is macOS only")
	}
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
		t.Skip("no sandbox-exec")
	}
	// The pretend home must be somewhere the sandbox does not allow writes: temp folders are allowed, so use a folder
	// under the real home, and remove it afterwards.
	real, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home")
	}
	home, err := os.MkdirTemp(real, ".larik-sbx-test-")
	if err != nil {
		t.Skip("cannot create a folder under home")
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	larik := filepath.Join(home, ".larik")
	sess := filepath.Join(larik, "sessions", "s1")
	work := filepath.Join(home, "work")
	for _, d := range []string{sess, work, filepath.Join(home, ".ssh")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(home, ".ssh", "id"), []byte("PRIVATE"), 0o600)
	os.WriteFile(filepath.Join(larik, "auth.json"), []byte("TOKENS"), 0o600)
	os.WriteFile(filepath.Join(larik, "config.json"), []byte("{}"), 0o600)
	s.Mode = "project"
	c, err := New(s, Env{}, larik)
	if err != nil {
		t.Fatal(err)
	}
	c.home = home // pretend this temp folder is the person's home
	return c, work, sess
}

func sh(c *Confinement, work, sess, cmd string) (string, error) {
	x := c.Command(cmd, work, sess)
	x.Dir = work
	out, err := x.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func TestSandboxWritesOnlyWhereWorkHappens(t *testing.T) {
	c, work, sess := realSandbox(t, Settings{})
	home := c.home
	if out, err := sh(c, work, sess, "echo hi > a.txt && cat a.txt && echo x > "+filepath.Join(sess, "transcript.json")); err != nil || !strings.Contains(out, "hi") {
		t.Fatalf("work and session folder must be writable: %v %s", err, out)
	}
	for _, target := range []string{filepath.Join(home, "stray.txt"), filepath.Join(c.larik, "config.json"),
		filepath.Join(c.larik, "trusted.json"), filepath.Join(home, ".ssh", "authorized_keys")} {
		if out, err := sh(c, work, sess, "echo evil > "+target); err == nil {
			t.Fatalf("a write to %s must be refused (%s)", target, out)
		}
	}
}

func TestSandboxHidesCredentialsAndAllowReadExemptsOne(t *testing.T) {
	c, work, sess := realSandbox(t, Settings{})
	for _, f := range []string{filepath.Join(c.home, ".ssh", "id"), filepath.Join(c.larik, "auth.json")} {
		if out, err := sh(c, work, sess, "cat "+f); err == nil || strings.Contains(out, "PRIVATE") || strings.Contains(out, "TOKENS") {
			t.Fatalf("%s must be unreadable: %v %q", f, err, out)
		}
	}
	if out, err := sh(c, work, sess, "cat "+filepath.Join(c.larik, "config.json")); err != nil || out != "{}" {
		t.Fatalf("ordinary files stay readable: %v %q", err, out)
	}
	c.s.AllowRead = []string{filepath.Join(c.home, ".ssh")}
	if out, err := sh(c, work, sess, "cat "+filepath.Join(c.home, ".ssh", "id")); err != nil || out != "PRIVATE" {
		t.Fatalf("allow_read should exempt the folder: %v %q", err, out)
	}
}

func TestSandboxNetworkModes(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback")
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	probe := "exec 3<>/dev/tcp/127.0.0.1/" + strings.Split(ln.Addr().String(), ":")[1] + " && echo connected"
	for mode, want := range map[string]bool{"all": true, "local": true, "none": false} {
		c, work, sess := realSandbox(t, Settings{Network: mode})
		out, err := sh(c, work, sess, probe)
		if got := err == nil && strings.Contains(out, "connected"); got != want {
			t.Errorf("network %q: connected=%v want %v (%v %s)", mode, got, want, err, out)
		}
	}
}

// shortTempDir is a fresh folder whose socket paths fit macOS's 104-byte limit: /tmp, or $TMPDIR when /tmp cannot
// be written (the tests themselves running inside another sandbox, such as an agent's).
func shortTempDir(t *testing.T) string {
	t.Helper()
	for _, base := range []string{"/tmp", os.TempDir()} {
		if len(base)+len("/sbx0123456789/agent.sock") > 100 {
			continue
		}
		if dir, err := os.MkdirTemp(base, "sbx"); err == nil {
			t.Cleanup(func() { os.RemoveAll(dir) })
			return dir
		}
	}
	t.Skip("no writable temporary folder short enough for a unix socket path")
	return ""
}

func TestSandboxRefusesUnixSocketsUnlessAllowed(t *testing.T) {
	if _, err := exec.LookPath("nc"); err != nil {
		t.Skip("no nc")
	}
	dir := shortTempDir(t)
	sock := filepath.Join(dir, "agent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("no unix sockets here")
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	c, work, sess := realSandbox(t, Settings{})
	if _, err := sh(c, work, sess, "nc -U "+sock+" </dev/null"); err == nil {
		t.Fatal("a local agent socket must be unreachable by default")
	}
	c.s.AllowSockets = []string{sock}
	if out, err := sh(c, work, sess, "nc -U "+sock+" </dev/null"); err != nil {
		t.Fatalf("an allowed socket must work: %v %s", err, out)
	}
}

func TestEnvironmentReachesTheCommand(t *testing.T) {
	c := &Confinement{environ: []string{"PATH=/usr/bin:/bin", "HOME=/tmp", "SECRET_TOKEN=abc", "FOO=bar"}, e: Env{Mode: "filter"}}
	x := c.Command(`echo "${SECRET_TOKEN:-gone}-${FOO:-gone}"`, os.TempDir(), "")
	out, err := x.Output()
	if err != nil || strings.TrimSpace(string(out)) != "gone-bar" {
		t.Fatalf("%v %q", err, out)
	}
}

func TestEnvironForKeepsAnAgentsOwnSignInUnlessDenied(t *testing.T) {
	env := []string{"PATH=/bin", "HOME=/h", "ANTHROPIC_API_KEY=k", "ELASTIC_PASSWORD=p", "OTHER_TOKEN=t", "FOO=bar"}
	names := func(kv []string) string {
		var n []string
		for _, e := range kv {
			k, _, _ := strings.Cut(e, "=")
			n = append(n, k)
		}
		return strings.Join(n, " ")
	}
	extra := []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"}
	c := &Confinement{environ: env, e: Env{Mode: "filter"}}
	if got := names(c.EnvironFor(extra)); got != "PATH HOME ANTHROPIC_API_KEY FOO" { // its sign-in stays; other secrets go
		t.Fatalf("filter: %s", got)
	}
	if got := names(c.Environ()); strings.Contains(got, "ANTHROPIC_API_KEY") { // commands get no extra
		t.Fatalf("Environ must not pass an agent's credentials: %s", got)
	}
	c = &Confinement{environ: env, e: Env{Mode: "clean"}}
	if got := names(c.EnvironFor(extra)); got != "PATH HOME ANTHROPIC_API_KEY" {
		t.Fatalf("clean: %s", got)
	}
	c = &Confinement{environ: env, e: Env{Mode: "filter", Deny: []string{"ANTHROPIC_API_KEY"}}}
	if got := names(c.EnvironFor(extra)); strings.Contains(got, "ANTHROPIC_API_KEY") {
		t.Fatalf("a named deny wins over an agent's need: %s", got)
	}
	c = &Confinement{environ: env}
	if c.EnvironFor(extra) != nil {
		t.Fatal("with bash_env off the agent inherits everything (nil)")
	}
}

// The policy an agent's own sandbox is given matches this one: caches and sandbox.write writable, credentials hidden
// unless allow_read reopens them, the allowed sockets, and the network ("" is "all").
func TestAgentPolicyMatchesTheSandbox(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	home, _ := os.UserHomeDir()
	c := &Confinement{s: Settings{Mode: "project", Write: []string{"/opt/extra"}, AllowRead: []string{"~/.ssh"},
		DenyRead: []string{"/opt/secret"}, AllowSockets: []string{"/tmp/agent.sock"}}, larik: t.TempDir(), home: home}
	p := c.AgentPolicy()
	has := func(ps []string, want string) bool {
		for _, x := range ps {
			if x == want {
				return true
			}
		}
		return false
	}
	if !has(p.Write, real(filepath.Join(home, "Library/Caches"))) || !has(p.Write, real("/opt/extra")) {
		t.Fatalf("write %v", p.Write)
	}
	ssh := real(filepath.Join(home, ".ssh"))
	if !has(p.AllowRead, ssh) || has(p.DenyRead, ssh) || !has(p.DenyRead, real("/opt/secret")) ||
		!has(p.DenyRead, real(filepath.Join(home, ".aws"))) {
		t.Fatalf("read allow %v deny %v", p.AllowRead, p.DenyRead)
	}
	if !has(p.Sockets, real("/tmp/agent.sock")) || p.Network != "all" {
		t.Fatalf("sockets %v network %q", p.Sockets, p.Network)
	}
	if has(p.Write, real(home)) {
		t.Fatal("the home folder itself must not be writable")
	}
}

func TestBrowserDataListsEveryBrowserFolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x/config")
	t.Setenv("XDG_DATA_HOME", "/x/data")
	got := strings.Join(browserData("/h"), "\n")
	for _, want := range []string{"/h/Library/WebKit", "/h/Library/HTTPStorages", "/x/data/larik/browser-profile",
		"/x/config/larik/Sessions"} {
		if !strings.Contains(got, want) {
			t.Errorf("browserData misses %s:\n%s", want, got)
		}
	}
}

func TestSandboxHidesBrowserData(t *testing.T) {
	c, work, sess := realSandbox(t, Settings{})
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(c.home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(c.home, ".local", "share"))
	files := []string{
		filepath.Join(c.home, "Library", "WebKit", "dev.larik.desktop.panes", "WebsiteData", "cookies.db"),
		filepath.Join(c.home, "Library", "HTTPStorages", "dev.larik.desktop.panes.binarycookies"),
		filepath.Join(c.home, ".local", "share", "larik", "browser-profile", "Default", "Cookies"),
		filepath.Join(c.home, ".config", "larik", "Sessions", "id", "cookies.sqlite"),
	}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("COOKIE"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		if out, err := sh(c, work, sess, "cat "+f); err == nil || strings.Contains(out, "COOKIE") {
			t.Errorf("%s must be unreadable: %v %q", f, err, out)
		}
	}
	// The rest of Desktop's data folder stays readable.
	other := filepath.Join(c.home, ".local", "share", "larik", "desktop", "notes.txt")
	os.MkdirAll(filepath.Dir(other), 0o700)
	os.WriteFile(other, []byte("fine"), 0o600)
	if out, err := sh(c, work, sess, "cat "+other); err != nil || out != "fine" {
		t.Errorf("%s should stay readable: %v %q", other, err, out)
	}
}
