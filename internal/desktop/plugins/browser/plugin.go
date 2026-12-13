package browser

import (
	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/pane"
)

func Plugin() pane.Plugin {
	return pane.Plugin{Kind: "browser", Name: "Browser", Detail: "A web page, such as what the dev server serves", Glyph: "globe", Shortcut: "B", Key: ui.KeyB, Actions: []string{"navigate", "snapshot", "click", "type"}, ControlLane: pane.ControlPage, Settings: pane.SettingsSection{Order: 4, Group: "Browser & Files", Keywords: "browser enable search engine duckduckgo google bing terminal links downloads prompt zoom cookies website data"}}
}
