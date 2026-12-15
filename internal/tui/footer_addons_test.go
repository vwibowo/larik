package tui

import (
	"encoding/json"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"larik/internal/app"
	"larik/internal/tools"
)

func TestFooterShowsTheSessionsToolAddons(t *testing.T) {
	m := testModel(t)
	m.width = 120
	if got := plain(m.statusLine()); strings.Contains(got, "tools") {
		t.Errorf("a model without a session of its own shows add-ons: %q", got)
	}

	m.sess = &app.Session{}
	if got := plain(m.statusLine()); !strings.Contains(got, "tools none") {
		t.Errorf("a session with only the core tools should say so: %q", got)
	}

	m.sess = &app.Session{ToolAddons: tools.Addons{"lsp", "mcp"}}
	if got := plain(m.statusLine()); !strings.Contains(got, "tools lsp,mcp") || !strings.Contains(got, "ollama") {
		t.Errorf("wide footer: %q", got)
	}

	// Narrower, the provider goes before the add-ons do.
	m.width = 30
	got := plain(m.statusLine())
	if !strings.Contains(got, "tools lsp,mcp") || strings.Contains(got, "ollama") || lipgloss.Width(got) > 30 {
		t.Errorf("footer at 30 columns should keep the add-ons and drop the provider: %q", got)
	}
	m.width = 20
	if got := plain(m.statusLine()); strings.Contains(got, "tools") || strings.Contains(got, "\n") || lipgloss.Width(got) > 20 {
		t.Errorf("narrow footer should drop the add-ons and fit one line: %q", got)
	}
}

func TestStatusPayloadHasToolAddons(t *testing.T) {
	m := testModel(t)
	addons := func() []string {
		var in statusInput
		if err := json.Unmarshal([]byte(m.statusPayload()), &in); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(m.statusPayload(), `"tool_addons":[`) {
			t.Errorf("tool_addons should be a list, even empty: %s", m.statusPayload())
		}
		return in.Larik.ToolAddons
	}
	if got := addons(); len(got) != 0 {
		t.Errorf("without a session: %v", got)
	}
	m.sess = &app.Session{ToolAddons: tools.Addons{"lsp", "skills"}}
	if got := addons(); strings.Join(got, ",") != "lsp,skills" {
		t.Errorf("tool_addons = %v", got)
	}
}
