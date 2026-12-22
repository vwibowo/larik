package desktop

import (
	"strings"
	"testing"
)

func TestExternalAgentSkillIsDiscoverable(t *testing.T) {
	text, err := externalAgentSkill("codex")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "--agent codex workspace list") {
		t.Fatal("generated skill does not use its agent identity")
	}
	if !strings.HasPrefix(text, "---\nname: larik-desktop\ndescription: ") {
		t.Fatalf("generated skill has no name and description header:\n%s", text)
	}
	if _, err := externalAgentSkill("bad\nname"); err == nil {
		t.Fatal("unsafe agent name was accepted")
	}
}
