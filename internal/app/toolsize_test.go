package app

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"larik/internal/llm"
	"larik/internal/status"
	"larik/internal/tools"
)

// TestToolDefinitionBudget caps the built-in tool definitions (descriptions
// plus compacted schemas, as sent), which go with every request ahead of
// the conversation; see agent.TestPromptSizeBudget. LSP tools are left out:
// they appear only when a language server is installed. If a change needs
// more room, raise the limit in the same change and say why.
func TestToolDefinitionBudget(t *testing.T) {
	t.Setenv(status.TabEnv, "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, err := Setup(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	const limit = 12500
	total := 0
	for _, sp := range a.loadTools(context.Background(), tools.Addons{tools.AddonRawOutput, tools.AddonMemory, tools.AddonSubagents, tools.AddonNotebook, tools.AddonWeb}, func(string) {}).Specs() {
		if sp.Name == "lsp" || sp.Name == "apply_code_action" {
			continue
		}
		var schema bytes.Buffer
		if err := json.Compact(&schema, sp.Schema); err != nil {
			t.Fatalf("%s schema: %v", sp.Name, err)
		}
		size := len(sp.Description) + schema.Len()
		t.Logf("%-16s %5d bytes", sp.Name, size)
		total += size
	}
	if total > limit {
		t.Errorf("built-in tool definitions are %d bytes, over the %d-byte budget: trim them, or raise the limit on purpose", total, limit)
	}
}

func TestClassicDesktopToolsRemoved(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv(status.TabEnv, "legacy-tab")
	a, err := Setup(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, spec := range a.loadTools(context.Background(), nil, func(string) {}).Specs() {
		if strings.HasPrefix(spec.Name, "desktop_") {
			t.Fatalf("classic tool still registered: %s", spec.Name)
		}
	}
}

// TestDefaultToolBudget caps what the model sees before a task in a
// session with no add-ons: the runtime prompt (agent.TestPromptSizeBudget)
// and these four tool definitions. Keeping it small is FreeHand's rule,
// "minimal for the model": change it only with `larik bench` evidence,
// and raise the limit in the same change.
func TestDefaultToolBudget(t *testing.T) {
	t.Setenv(status.TabEnv, "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a, err := Setup(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	const limit = 2600 // 2,371 bytes now, bash description field included
	total := 0
	var names []string
	for _, sp := range agentCoreSpecs(a) {
		var schema bytes.Buffer
		if err := json.Compact(&schema, sp.Schema); err != nil {
			t.Fatalf("%s schema: %v", sp.Name, err)
		}
		size := len(sp.Name) + len(sp.Description) + schema.Len()
		t.Logf("%-10s %5d bytes", sp.Name, size)
		total += size
		names = append(names, sp.Name)
	}
	if got := strings.Join(names, ","); got != "ask_user,bash,context,task" {
		t.Errorf("default tools = %s; a new default tool needs bench evidence", got)
	}
	t.Logf("total      %5d bytes", total)
	if total > limit {
		t.Errorf("default tool definitions are %d bytes, over the %d-byte budget: trim them, or raise the limit on purpose", total, limit)
	}
}

func agentCoreSpecs(a *App) []llm.ToolSpec {
	specs := a.loadTools(context.Background(), nil, func(string) {}).Specs()
	sort.Slice(specs, func(i, j int) bool { return specs[i].Name < specs[j].Name })
	return specs
}
