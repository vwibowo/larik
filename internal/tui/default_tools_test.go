package tui

import (
	"encoding/json"
	"slices"
	"testing"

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
