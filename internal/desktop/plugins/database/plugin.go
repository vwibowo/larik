package database

import (
	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/pane"
)

func Plugin() pane.Plugin {
	return pane.Plugin{Kind: "database", Name: "Database", Detail: "Browse, query, and edit databases", Glyph: "database", Shortcut: "D", Key: ui.KeyD, Actions: []string{"profiles", "schema", "rows", "query", "draft", "results"}, ControlLane: pane.ControlWorker, Settings: pane.SettingsSection{Order: 6, Group: "Browser & Files", Keywords: "database rows page schema object sidebar"}}
}
