package agentsmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectFileLoadsOnlyWhenTrusted(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	write(t, filepath.Join(proj, "AGENTS.md"), "Run `make test` before finishing.")
	r := Load(home, proj)
	if r.Text != "" || !strings.HasSuffix(r.Pending, "AGENTS.md") {
		t.Fatalf("an untrusted project file must not load: %+v", r)
	}
	if err := Trust(home, proj); err != nil {
		t.Fatal(err)
	}
	r = Load(home, proj)
	if !strings.Contains(r.Text, "make test") || r.Pending != "" {
		t.Fatalf("%+v", r)
	}
	if err := Untrust(home, proj); err != nil || Load(home, proj).Text != "" {
		t.Fatal("untrust should stop loading it")
	}
}

func TestPersonalFileAlwaysLoadsAndComesFirst(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "AGENTS.md"), "I prefer tabs.")
	write(t, filepath.Join(proj, "AGENTS.md"), "project rule")
	_ = Trust(home, proj)
	r := Load(home, proj)
	if i, j := strings.Index(r.Text, "I prefer tabs"), strings.Index(r.Text, "project rule"); i < 0 || j < 0 || i > j {
		t.Fatal(r.Text)
	}
	if !strings.Contains(r.Text, `owner="yours"`) || !strings.Contains(r.Text, `owner="project"`) {
		t.Fatal("blocks must say whose they are")
	}
}

func TestTrustIsForThatFolderOnly(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	write(t, filepath.Join(proj, "AGENTS.md"), "x")
	_ = Trust(home, proj)
	if Trusted(home, filepath.Join(proj, "sub")) || Trusted(home, filepath.Dir(proj)) {
		t.Fatal("trusting a folder must not trust its parent or children")
	}
}

func TestFindWalksUpButStopsAtGitRoot(t *testing.T) {
	outer := t.TempDir()
	write(t, filepath.Join(outer, "AGENTS.md"), "outer")
	repo := filepath.Join(outer, "repo")
	write(t, filepath.Join(repo, ".git", "HEAD"), "")
	write(t, filepath.Join(repo, "pkg", "a.go"), "")
	if got := Find(filepath.Join(repo, "pkg")); got != "" {
		t.Fatalf("must not climb past the repository root: %s", got)
	}
	write(t, filepath.Join(repo, "AGENTS.md"), "inner")
	if got := Find(filepath.Join(repo, "pkg")); got != filepath.Join(repo, "AGENTS.md") {
		t.Fatal(got)
	}
}

func TestLargeFileIsCut(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	write(t, filepath.Join(proj, "AGENTS.md"), strings.Repeat("a", maxBytes+100))
	_ = Trust(home, proj)
	if r := Load(home, proj); !strings.Contains(r.Text, "[cut:") || len(r.Text) > maxBytes+400 {
		t.Fatalf("len=%d", len(r.Text))
	}
}

func TestTrustRefusesMalformedList(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "trusted.json")
	body := []byte(`{"not":"a list"}`)
	if e := os.WriteFile(path, body, 0o600); e != nil {
		t.Fatal(e)
	}
	if e := Trust(home, t.TempDir()); e == nil {
		t.Fatal("trust silently replaced malformed list")
	}
	if e := Untrust(home, t.TempDir()); e == nil {
		t.Fatal("untrust silently replaced malformed list")
	}
	b, _ := os.ReadFile(path)
	if string(b) != string(body) {
		t.Fatal("invalid trust file overwritten")
	}
}
