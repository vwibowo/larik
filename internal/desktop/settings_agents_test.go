package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik/internal/skills"
)

func TestExternalAgentSkillIsDiscoverable(t *testing.T) {
	text, err := externalAgentSkill("codex")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "--agent codex workspace list") {
		t.Fatal("generated skill does not use its agent identity")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "larik-desktop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	set := skills.Discover([]skills.Root{{Dir: root, Scope: "user"}})
	if skill, ok := set.Get("larik-desktop"); !ok || skill.Builtin || !skill.ModelInvocable || len(set.Warnings) > 0 {
		t.Fatalf("generated skill was not loaded: %+v, warnings: %v", skill, set.Warnings)
	}
	if _, err := externalAgentSkill("bad\nname"); err == nil {
		t.Fatal("unsafe agent name was accepted")
	}
}
