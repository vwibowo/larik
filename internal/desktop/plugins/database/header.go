package database

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type EmptyOptions struct {
	State        *State
	Names        []string
	DatabaseIcon *ui.SVG
	Refresh, Add func()
}

func Empty(theme *ui.Theme, opts EmptyOptions) {
	names := opts.Names
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
		// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(opts.DatabaseIcon).Style(s.FontSize(34), s.TextColor(theme.TextMuted))
		ui.Text("Choose a database connection").Style(s.FontSize(16), s.FontWeight(s.Bold))
		// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Choose a saved connection or add a new one.").Style(s.FontSize(12), s.TextColor(theme.TextMuted))
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(names) > 0 {
			if opts.State.EmptyChoice == "" {
				opts.State.EmptyChoice = names[0]
			}
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep opts.State.EmptyChoice in a *ui.Signal and pass it
			ui.Select(&opts.State.EmptyChoice, names).Key("db-empty-choice").Style(s.Width(250)).Label("Database connection")
			// TODO(mygo 1.0): this handler changes opts.State.Profile, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Open connection").Key("db-open-choice").OnClick(func() {
				opts.State.Profile = opts.State.EmptyChoice
				opts.Refresh()
			})
		} else if ui.Button("Add connection").Key("db-empty-add").Clicked() {
			opts.Add()
		}
	})
}
