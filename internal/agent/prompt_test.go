package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMinimalContextDropsGlobalInstructions(t *testing.T) {
	cwd, configDir := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(configDir, "AGENTS.md"), []byte("global rule"), 0o644)
	os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("project rule"), 0o644)

	full := ContextSections(cwd, configDir, true)
	if !strings.Contains(full, "global rule") || !strings.Contains(full, "project rule") {
		t.Fatalf("ContextSections should include both files:\n%s", full)
	}

	minimal := MinimalContextSections(cwd, true)
	if strings.Contains(minimal, "global rule") {
		t.Errorf("MinimalContextSections should drop the global file:\n%s", minimal)
	}
	if !strings.Contains(minimal, "project rule") {
		t.Errorf("MinimalContextSections should keep the project's own file:\n%s", minimal)
	}
	if !strings.Contains(minimal, "<env>") {
		t.Errorf("MinimalContextSections should still include the env block:\n%s", minimal)
	}
}

func TestUntrustedFolderKeepsProjectInstructionsOut(t *testing.T) {
	cwd, configDir := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(configDir, "AGENTS.md"), []byte("global rule"), 0o644)
	os.WriteFile(filepath.Join(cwd, "CLAUDE.md"), []byte("project rule"), 0o644)
	for name, got := range map[string]string{
		"prompt":  BuildPrompt(cwd, "", configDir, false),
		"context": ContextSections(cwd, configDir, false),
		"minimal": MinimalContextSections(cwd, false),
	} {
		if strings.Contains(got, "project rule") {
			t.Errorf("%s: untrusted project file reached the prompt:\n%s", name, got)
		}
	}
	if got := BuildPrompt(cwd, "", configDir, false); !strings.Contains(got, "global rule") {
		t.Errorf("the user's own file should always load:\n%s", got)
	}
	if got := BuildPrompt(cwd, "", configDir, true); !strings.Contains(got, "project rule") {
		t.Errorf("trusted project file missing:\n%s", got)
	}
	if got := ProjectInstructionFiles(cwd, ""); len(got) != 1 || filepath.Base(got[0]) != "CLAUDE.md" {
		t.Errorf("ProjectInstructionFiles = %v", got)
	}
}

func TestInstructionsNoteOnlyWithInstructionFiles(t *testing.T) {
	cwd, configDir := t.TempDir(), t.TempDir()
	if got := ContextSections(cwd, configDir, true); strings.Contains(got, instructionsNote) {
		t.Errorf("no instruction files, but the note is there:\n%s", got)
	}
	os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("project rule"), 0o644)
	os.WriteFile(filepath.Join(configDir, "AGENTS.md"), []byte("global rule"), 0o644)
	for name, got := range map[string]string{"full": ContextSections(cwd, configDir, true), "minimal": MinimalContextSections(cwd, true)} {
		if strings.Count(got, instructionsNote) != 1 || strings.Index(got, instructionsNote) > strings.Index(got, "<instructions") {
			t.Errorf("%s: want the note once, before the instruction files:\n%s", name, got)
		}
	}
}

// TestPromptSizeBudget caps the fixed prompt text sent with every request
// (the plan-mode note with every prompt in plan mode). Growing it costs
// tokens on every turn of every session, so it should be a decision: if a
// change needs more room, raise the limit in the same change and say why
// in its message. Sizes are bytes, about four per token.
func TestPromptSizeBudget(t *testing.T) {
	for _, c := range []struct {
		name  string
		text  string
		limit int
	}{
		{"FreeHand runtime prompt", freehandPrompt, 650},
		{"planModeNote with run_code and web tools", planModeNote + planCodeClause + planWebClause + "web_fetch, web_search and browser_navigate", 500},
		{"planSubagentNote with run_code and web tools", planSubagentNote + planCodeClause + planWebClause + "web_fetch, web_search and browser_navigate", 450},
		{"instructionsNote", instructionsNote, 200},
	} {
		if len(c.text) > c.limit {
			t.Errorf("%s is %d bytes, over its %d-byte budget: trim it, or raise the limit on purpose", c.name, len(c.text), c.limit)
		}
	}
}
