package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

func decodedArgv(t *testing.T, seq string) []string {
	t.Helper()
	i := strings.Index(seq, "argv=")
	if i < 0 {
		t.Fatalf("no argv in %q", seq)
	}
	field := seq[i+5:]
	field = field[:strings.IndexByte(field, ':')]
	var out []string
	for _, e := range strings.Split(field, ",") {
		b, err := base64.StdEncoding.DecodeString(e)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, string(b))
	}
	return out
}

func TestResumeNamesTheSessionOnceItHasAConversation(t *testing.T) {
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Info.Provider, s.Info.Model = "openai", "gpt-x"
	r := &termReporter{token: "dummy-token-replace-me", pid: 42, exe: "/opt/bin/larik-rook", workdir: "/w",
		sess: func() *session.Session { return s }, now: time.Now}
	if got := strings.Join(decodedArgv(t, r.Resume()), " "); got != "/opt/bin/larik-rook --provider openai --model gpt-x" {
		t.Fatalf("empty session: %q", got)
	}
	s.Items = append(s.Items, provider.Item(`{}`))
	if got := strings.Join(decodedArgv(t, r.Resume()), " "); got != "/opt/bin/larik-rook -r "+filepath.Base(s.Dir) {
		t.Fatalf("with a conversation: %q", got)
	}
	if !strings.Contains(r.Resume(), ":cwd="+base64.StdEncoding.EncodeToString([]byte("/w"))+":mac=") {
		t.Fatal("no cwd")
	}
	if q := r.Quit(false); strings.Contains(q, "7577") || !strings.Contains(q, "7501;state=idle") {
		t.Fatalf("a signal must keep the resume record: %q", q)
	}
	if q := r.Quit(true); !strings.Contains(q, "7577;pid=42:time=") || !strings.Contains(q, ":clear=1:mac=") {
		t.Fatalf("quitting must clear it: %q", q)
	}
	r.token = ""
	if r.Resume() != "" || strings.Contains(r.Quit(true), "7577") {
		t.Fatal("reported without a token")
	}
}

func TestFindSessionByID(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "sessions", "20261221-101010-abcdef")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "info.json"), []byte(`{"provider":"p"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := findSession(home, "20261221-101010-abcdef")
	if err != nil || l.Dir != dir || l.Info.Provider != "p" {
		t.Fatalf("%+v %v", l, err)
	}
	for _, bad := range []string{"", "..", "../x", "nope", ".hidden"} {
		if _, err := findSession(home, bad); err == nil {
			t.Errorf("%q found", bad)
		}
	}
}
