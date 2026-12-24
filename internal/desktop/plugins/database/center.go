package database

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"larik/internal/desktop/pane"
	database "larik/internal/desktop/plugins/database/data"
)

type CenterOptions struct {
	State              *State
	PaneOpacity        float32
	BackIcon, CopyIcon *ui.SVG
	RunShortcut        string
	FocusSQL           bool
	IconButton         IconButton
	OpenObject         func(database.Table)
	RunQuery           func()
	RunSQL             func(string)
	RunAnalyze         func(string)
	CancelQuery        func()
	// ConfirmRun runs the statement waiting for confirmation; trust skips
	// the question for this connection from now on.
	ConfirmRun  func(trust bool)
	DrawResults func()
}

func Center(theme *ui.Theme, opts CenterOptions) {
	c := ui.Current()
	d := opts.State
	if d.ShowStructure {
		object, ok := FindObject(d.Tables, d.Schema, d.Table)
		ui.Column().Style(s.Grow(1), s.MinHeight(100)).Children(func() {
			// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Height(36), s.Gap(10), s.Padding(2, 14), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				opts.IconButton("db-structure-back", opts.BackIcon, "Back to table rows", false, func() {
					if ok {
						opts.OpenObject(object)
					} else {
						d.ShowStructure = false
					}
				})
				ui.Text("Structure").Style(s.FontSize(12), s.FontWeight(s.Bold))
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(d.Schema+"."+d.Table).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Grow(1), s.SingleLine(true))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ok {
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%d columns", len(object.Columns)).Style(s.FontSize(11), s.TextColor(theme.TextMuted))
				}
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !ok {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Object structure is unavailable. Refresh the schema and try again.").Style(s.Grow(1), s.Padding(16), s.TextColor(theme.TextMuted))
				return
			}
			// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Gap(16), s.Padding(8, 14), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text("Column").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Grow(1))
				ui.Text("Type").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Width(180))
				ui.Text("Nullable").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Width(90))
				ui.Text("Key").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Width(90))
			})
			ui.ScrollView().Style(s.Grow(1)).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, column := range object.Columns {
					// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Row().Key(fmt.Sprintf("db-structure-column-%d", i)).Style(s.Gap(16), s.Padding(8, 14), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
						ui.Text(column.Name).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true))
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(column.Type).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Width(180), s.SingleLine(true))
						nullable := "No"
						if column.Nullable {
							nullable = "Yes"
						}
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(nullable).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Width(90))
						key := "—"
						if column.PrimaryKey {
							key = "Primary"
						}
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(key).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Width(90))
					})
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(object.Columns) == 0 {
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("No columns are available for this object.").Style(s.Padding(14), s.TextColor(theme.TextMuted))
				}
			})
		})
		return
	}
	if d.ShowFunctionDefinition {
		ui.Column().Style(s.Grow(1), s.MinHeight(100)).Children(func() {
			// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(s.Height(36), s.Gap(10), s.Padding(2, 14), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				opts.IconButton("db-function-back", opts.BackIcon, "Back to SQL query", false, func() {
					d.ShowFunctionDefinition = false
				})
				// TODO(mygo 1.0): .TextColor(theme.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("ƒ").Style(s.FontSize(16), s.TextColor(theme.Accent))
				ui.Text("Function definition").Style(s.FontSize(12), s.FontWeight(s.Bold))
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(d.Schema+"."+d.Table).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Grow(1), s.SingleLine(true))
				if d.FunctionEditor != nil {
					opts.IconButton("db-copy-function", opts.CopyIcon, "Copy function definition", false, func() {
						// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
						c.Services().WriteClipboard(d.FunctionEditor.Buffer.String())
					})
				}
			})
			if d.FunctionStatus != "" {
				color := theme.Danger
				if d.FunctionLoad.Busy {
					color = theme.TextMuted
				}
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(d.FunctionStatus).Style(s.Grow(1), s.Padding(16), s.TextColor(color))
				return
			}
			if d.FunctionEditor == nil {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Function definition is unavailable.").Style(s.Grow(1), s.Padding(16), s.TextColor(theme.TextMuted))
				return
			}
			codeTheme := editor.DefaultTheme(theme)
			codeTheme.Background = theme.Background
			if opts.PaneOpacity < 1 {
				codeTheme.Background = theme.Background.Alpha(0)
			}
			codeTheme.Tokens[editor.TokenKeyword].Color = theme.Accent
			codeTheme.Tokens[editor.TokenString].Color = theme.Success
			codeTheme.Tokens[editor.TokenComment].Color = theme.TextMuted
			d.FunctionEditor.Theme = codeTheme
			pane.SolidEditorPopups(d.FunctionEditor, theme)
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			editor.View(c.Key("db-function-definition"), d.FunctionEditor).Grow(1).MinWidth(0).MinHeight(0)
		})
		return
	}
	queryHeader := func() {
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Height(38), s.Gap(8), s.Padding(3, 14), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			toggle := "▾  SQL editor"
			if d.EditorCollapsed {
				toggle = "▸  SQL editor"
			}
			// TODO(mygo 1.0): this handler changes d.EditorCollapsed, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			quietDatabaseButton(theme, "db-editor-toggle", toggle, "Show or hide SQL editor", false, false).OnClick(func() {
				d.EditorCollapsed = !d.EditorCollapsed
			})
			ui.Box().Style(s.Grow(1))
			quietDatabaseButton(theme, "db-query-actions", "More", "SQL actions and recent queries", false, false).PopoverMenuButton(func(m *ui.Menu) {
				busy := d.QueryLoad.Busy
				m.Item("Run full query").Disabled(busy).OnClick(func() {
					opts.RunQuery()
				})
				selected := strings.TrimSpace(d.SQL.SelectedText())
				m.Item("Run selection").Disabled(selected == "" || busy).OnClick(func() {
					opts.RunSQL(selected)
				})
				m.Item("Analyze selection").Disabled(selected == "" || busy).OnClick(func() {
					opts.RunAnalyze(selected)
				})
				m.Separator()
				m.Item("Recent queries").Disabled(true)
				for i, query := range d.History[d.Profile] {
					label := strings.ReplaceAll(strings.TrimSpace(query), "\n", " ")
					if len(label) > 72 {
						label = label[:72] + "…"
					}
					m.Item(fmt.Sprintf("%d. %s", i+1, label)).OnClick(func() {
						d.SQL.Buffer.Set(query)
						d.SelectResult(QueryResult)
					})
				}
				m.Item("Clear recent queries").Disabled(len(d.History[d.Profile]) == 0).OnClick(func() {
					delete(d.History, d.Profile)
				})
			})
			if d.QueryLoad.Busy && d.QueryCancel != nil {
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if ui.Button("Cancel").Key("db-cancel-query").Tooltip("Stop the running query").Clicked() && opts.CancelQuery != nil {
					opts.CancelQuery()
				}
			} else if !d.EditorCollapsed {
				// TODO(mygo 1.0): .Background(theme.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Button("Run query").Key("db-run").Style(s.Background(theme.Accent), s.TextColor(theme.AccentText)).
					Tooltip("Run query (" + opts.RunShortcut + ")").OnClick(func() {
					opts.RunQuery()
				})
			}
		})
	}
	if d.EditorCollapsed {
		ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			queryHeader()
			opts.DrawResults()
		})
		return
	}
	// TODO(mygo 1.0): ui.SplitVertical takes a signal in 1.0, not a pointer: keep d.EditorHeight in a *ui.Signal and pass it
	ui.SplitVertical(&d.EditorHeight, func() {
		ui.Column().Style(s.Grow(1), s.MinHeight(100)).Children(func() {
			queryHeader()
			confirmBanner(theme, d, opts)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if status := d.Results[QueryResult].Status; status != "" {
				color := theme.Danger
				if d.QueryLoad.Busy || status == "Query cancelled" {
					color = theme.TextMuted
				}
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(status).Style(s.FontSize(12), s.TextColor(color), s.Padding(4, 14))
			}
			codeTheme := editor.DefaultTheme(theme)
			codeTheme.Background = theme.Background
			if opts.PaneOpacity < 1 {
				codeTheme.Background = theme.Background.Alpha(0)
			}
			codeTheme.Tokens[editor.TokenKeyword].Color = theme.Accent
			codeTheme.Tokens[editor.TokenString].Color = theme.Success
			codeTheme.Tokens[editor.TokenComment].Color = theme.TextMuted
			d.SQL.Theme = codeTheme
			pane.SolidEditorPopups(d.SQL, theme)
			sqlEditor := editor.View(c.Key("db-sql"), d.SQL).Grow(1).MinWidth(0).MinHeight(0)
			if opts.FocusSQL {
				sqlEditor.Focus()
			}
			sqlEditor.ContextMenu(func(m *ui.Menu) {
				selected := strings.TrimSpace(d.SQL.SelectedText())
				m.Item("Run Query").OnClick(func() {
					query := selected
					if query == "" {
						query = d.SQL.Buffer.String()
					}
					opts.RunSQL(query)
				})
				m.Item("Run Analyze").Disabled(selected == "").OnClick(func() {
					opts.RunAnalyze(selected)
				})
				m.Separator()
				m.EditItems()
			})
		})
	}, func() { opts.DrawResults() }).Style(s.Grow(1))
}

// confirmBanner asks before running a statement that drops objects or
// changes every row of a table.
func confirmBanner(theme *ui.Theme, d *State, opts CenterOptions) {
	if d.ConfirmSQL == "" {
		return
	}
	// TODO(mygo 1.0): .Border(theme.Danger.Alpha(0.4)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(theme.Danger.Alpha(0.06)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Margin(6, 14), s.Padding(10, 12), s.Gap(8), s.BorderWidth(1), s.BorderColor(theme.Danger.Alpha(0.4)), s.Radius(8), s.Background(theme.Danger.Alpha(0.06))).Children(func() {
		ui.Text("This SQL "+d.ConfirmReason+". Run it?").Style(s.FontSize(12), s.FontWeight(s.Bold))
		// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("It runs on "+d.Profile+" and can't be undone from Larik Desktop.").Style(s.FontSize(11), s.TextColor(theme.TextMuted))
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			trust := d.TrustDestructive[d.Profile]
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep trust in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&trust).Key("db-confirm-trust").Label("Don't ask again for this connection in this pane").Changed() {
				if d.TrustDestructive == nil {
					d.TrustDestructive = map[string]bool{}
				}
				d.TrustDestructive[d.Profile] = trust
			}
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Don't ask again for this connection").Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Grow(1))
			// TODO(mygo 1.0): this handler changes d.ConfirmSQL, d.ConfirmReason, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Cancel").Key("db-confirm-cancel").OnClick(func() {
				d.ConfirmSQL, d.ConfirmReason = "", ""
				delete(d.TrustDestructive, d.Profile)
			})
			// TODO(mygo 1.0): .Background(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Button("Run").Key("db-confirm-run").Style(s.Background(theme.Danger), s.TextColor(theme.AccentText)).Clicked() && opts.ConfirmRun != nil {
				opts.ConfirmRun(d.TrustDestructive[d.Profile])
			}
		})
	})
}
