package terminal

import (
	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/pane"
)

func Plugin() pane.Plugin {
	return pane.Plugin{Kind: "terminal", Name: "Terminal", Detail: "Your shell, or a dev server", Glyph: "terminal", Shortcut: "T", Key: ui.KeyT, Default: true, Actions: []string{"read", "send", "status", "wait"}, Settings: pane.SettingsSection{Order: 2, Group: "Terminal", Keywords: "terminal font text size copy selection scroll speed agent resume restore"}}
}
