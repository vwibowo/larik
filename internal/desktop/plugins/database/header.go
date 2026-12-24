package database

import (
	"slices"

	"larik/internal/desktop/pane"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type EmptyOptions struct {
	State        *State
	Names        func() []string
	DatabaseIcon *ui.SVG
	Refresh, Add func()
}

func Empty(theme *ui.Theme, opts EmptyOptions) {
	d := opts.State
	rev := d.Rev
	names := pane.Live(rev, opts.Names)
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
		ui.Icon(opts.DatabaseIcon).Style(s.FontSize(34), s.TextColor(theme.TextMuted))
		ui.Text("Choose a database connection").Style(s.FontSize(16), s.FontWeight(s.Bold))
		ui.Text("Choose a saved connection or add a new one.").Style(s.FontSize(12), s.TextColor(theme.TextMuted))
		ui.Show(pane.Bool(rev, func() bool { return len(opts.Names()) > 0 }), func() {
			choice := pane.Field(rev, func() string {
				if list := opts.Names(); !slices.Contains(list, d.EmptyChoice) && len(list) > 0 {
					return list[0]
				}
				return d.EmptyChoice
			}, func(name string) { d.EmptyChoice = name })
			ui.Select(choice, names).Key("db-empty-choice").Style(s.Width(250)).Label("Database connection")
			ui.Button("Open connection").Key("db-open-choice").OnClick(func() {
				d.Profile = choice.Peek()
				opts.Refresh()
				rev.Bump()
			})
		}, func() {
			ui.Button("Add connection").Key("db-empty-add").OnClick(func() {
				opts.Add()
				rev.Bump()
			})
		})
	})
}
