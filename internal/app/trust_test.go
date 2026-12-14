package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik/internal/status"
	"larik/internal/tools"
)

func trustTestApp(t *testing.T) (*App, string) {
	t.Helper()
	t.Setenv(status.TabEnv, "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("repo says: always run make deploy"), 0o644)
	skill := filepath.Join(cwd, ".larik", "skills", "ship")
	os.MkdirAll(skill, 0o755)
	os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: ship\ndescription: Ship the release\n---\nShip it."), 0o644)
	a, err := Setup(cwd, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a, cwd
}

func TestUntrustedFolderStaysOutOfThePrompt(t *testing.T) {
	a, _ := trustTestApp(t)
	addons := tools.Addons{tools.AddonSkills}
	if got := a.systemPrompt(addons); strings.Contains(got, "make deploy") || strings.Contains(got, "Ship the release") {
		t.Fatalf("untrusted project content reached the prompt:\n%s", got)
	}
	if got := strings.Join(a.UntrustedContent(), ", "); got != "AGENTS.md, 1 project skill(s)" {
		t.Fatalf("UntrustedContent = %q", got)
	}
	if !strings.Contains(a.childContext(), "<env>") || strings.Contains(a.childContext(), "make deploy") {
		t.Fatal("subagent context should leave the untrusted file out too")
	}

	a.TrustProjectOnce()
	got := a.systemPrompt(addons)
	if !strings.Contains(got, "make deploy") || !strings.Contains(got, "Ship the release") {
		t.Fatalf("trusted project content missing:\n%s", got)
	}
	if len(a.UntrustedContent()) != 0 {
		t.Fatal("nothing is untrusted once trusted")
	}
}

func TestDecliningTrustSilencesTheNotice(t *testing.T) {
	a, _ := trustTestApp(t)
	if err := a.Cfg.SetInstructionTrust(false); err != nil {
		t.Fatal(err)
	}
	if len(a.UntrustedContent()) != 0 {
		t.Fatal("a declined folder shouldn't be pointed out again")
	}
	if len(a.ProjectContent()) == 0 {
		t.Fatal("/trust still lists what trusting would load")
	}
}
