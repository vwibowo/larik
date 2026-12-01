package tui

import (
	tea "charm.land/bubbletea/v2"
	"larik/internal/desktop/rexapp"
)

func (m *model) openDatabase() tea.Cmd {
	dir := "."
	if m.opts.App != nil {
		dir = m.opts.App.Cwd
	}
	return func() tea.Msg {
		if err := rexapp.OpenDatabase(dir); err != nil {
			return outputMsg("database pane: " + err.Error())
		}
		return outputMsg("Database pane opened")
	}
}
