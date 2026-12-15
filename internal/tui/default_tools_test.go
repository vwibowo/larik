package tui

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"larik/internal/app"
	"larik/internal/tools"
)

func TestConfigSetsDefaultTools(t *testing.T) {
	m := testModel(t)
	m.sess = &app.Session{ToolAddons: tools.Addons{}}
	saved := func() []string {
		var file struct {
			DefaultTools []string `json:"default_tools"`
		}
		json.Unmarshal([]byte(savedConfig(t, m)), &file)
		return file.DefaultTools
	}

	m.command("/config default_tools=mcp, lsp")
	if got := m.opts.Config.DefaultTools; !slices.Equal(got, []string{"lsp", "mcp"}) {
		t.Errorf("config = %v", got)
	}
	if got := saved(); !slices.Equal(got, []string{"lsp", "mcp"}) {
		t.Errorf("saved = %v\n%s", got, savedConfig(t, m))
	}
	if len(m.sess.ToolAddons) != 0 {
		t.Errorf("the running session's add-ons changed: %v", m.sess.ToolAddons)
	}

	m.command("/config default_tools=lsp,browser")
	if got := m.opts.Config.DefaultTools; !slices.Equal(got, []string{"lsp", "mcp"}) {
		t.Errorf("an unknown add-on replaced the setting: %v", got)
	}

	m.command("/config default_tools=none")
	if m.opts.Config.DefaultTools != nil || saved() != nil {
		t.Errorf("none should remove the setting: %v, saved %v", m.opts.Config.DefaultTools, saved())
	}
}

func TestDefaultToolsPanelTogglesEachAddon(t *testing.T) {
	m := testModel(t)
	m.width, m.height = 120, 40
	m.command("/config default_tools")
	if m.settings == nil || m.settings.editing != "default_tools" || m.settings.values == nil {
		t.Fatal("/config default_tools should open its list of add-ons")
	}
	view := plain(m.settingsView())
	for _, want := range []string{"Language servers (lsp)", "definitions, references", "MCP servers (mcp)", "Raw output (raw_output)", "off", "enter or space"} {
		if !strings.Contains(view, want) {
			t.Errorf("panel lacks %q:\n%s", want, view)
		}
	}

	// Space turns the first (lsp) on; down and enter turns mcp on.
	m.handleSettingsKey(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m.handleSettingsKey(press(tea.KeyDown))
	m.handleSettingsKey(press(tea.KeyEnter))
	if got := m.opts.Config.DefaultTools; !slices.Equal(got, []string{"lsp", "mcp"}) {
		t.Fatalf("after two toggles: %v", got)
	}
	if m.settings.values == nil {
		t.Fatal("the list should stay open while toggling")
	}
	if it, _ := m.settings.values.selected(); it.value != "mcp" {
		t.Errorf("the cursor should stay on mcp, is on %v", it.value)
	}
	view = plain(m.settingsView())
	if strings.Count(view, "✓ on") != 2 || !strings.Contains(view, "for new sessions") {
		t.Errorf("panel after toggles:\n%s", view)
	}

	// Enter again turns mcp back off; the saved file follows.
	m.handleSettingsKey(press(tea.KeyEnter))
	if got := m.opts.Config.DefaultTools; !slices.Equal(got, []string{"lsp"}) {
		t.Errorf("after turning mcp off: %v", got)
	}
	if !strings.Contains(savedConfig(t, m), `"lsp"`) || strings.Contains(savedConfig(t, m), `"mcp"`) {
		t.Errorf("saved:\n%s", savedConfig(t, m))
	}

	// Esc goes back to the settings list, which shows the set.
	m.handleSettingsKey(press(tea.KeyEscape))
	if m.settings.values != nil {
		t.Fatal("esc should close the add-on list")
	}
	selectSetting(t, m, "default_tools")
	if it, _ := m.settings.list.selected(); it.detail != "lsp" {
		t.Errorf("settings row detail = %q", it.detail)
	}
}
