package files

import (
	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/pane"
)

func Plugin() pane.Plugin {
	return pane.Plugin{Kind: "files", Name: "Files", Detail: "Browse this folder and preview files", Glyph: "folder-open", Shortcut: "F", Key: ui.KeyF, Actions: []string{"list", "preview"}, ControlLane: pane.ControlWorker, Settings: pane.SettingsSection{Order: 5, Group: "Browser & Files", Keywords: "files hidden ignored wrap preview"}}
}
