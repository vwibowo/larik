package database

import "github.com/egoist/mygo/ui"

type EmptyOptions struct {
	State        *State
	Names        []string
	DatabaseIcon *ui.SVG
	Refresh, Add func()
}

func Empty(c *ui.Context, theme *ui.Theme, opts EmptyOptions) {
	names := opts.Names
	ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
		ui.Icon(c, opts.DatabaseIcon).FontSize(34).TextColor(theme.TextMuted)
		ui.Text(c, "Choose a database connection").FontSize(16).Bold()
		ui.Text(c, "Choose a saved connection or add a new one.").FontSize(12).TextColor(theme.TextMuted)
		if len(names) > 0 {
			if opts.State.EmptyChoice == "" {
				opts.State.EmptyChoice = names[0]
			}
			ui.Select(c.Key("db-empty-choice"), &opts.State.EmptyChoice, names).Width(250).Label("Database connection")
			if ui.Button(c.Key("db-open-choice"), "Open connection").Clicked() {
				opts.State.Profile = opts.State.EmptyChoice
				opts.Refresh()
			}
		} else if ui.Button(c.Key("db-empty-add"), "Add connection").Clicked() {
			opts.Add()
		}
	})
}
