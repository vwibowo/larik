package database

import (
	"fmt"
	"strings"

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

func Center(c *ui.Context, theme *ui.Theme, opts CenterOptions) {
	d := opts.State
	if d.ShowStructure {
		object, ok := FindObject(d.Tables, d.Schema, d.Table)
		ui.Column(c).Grow(1).MinHeight(100).Children(func() {
			ui.Row(c).Height(36).Gap(10).Padding(2, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
				opts.IconButton("db-structure-back", opts.BackIcon, "Back to table rows", false, func() {
					if ok {
						opts.OpenObject(object)
					} else {
						d.ShowStructure = false
					}
				})
				ui.Text(c, "Structure").FontSize(12).Bold()
				ui.Text(c, d.Schema+"."+d.Table).FontSize(11).TextColor(theme.TextMuted).Grow(1).SingleLine()
				if ok {
					ui.Text(c, fmt.Sprintf("%d columns", len(object.Columns))).FontSize(11).TextColor(theme.TextMuted)
				}
			})
			if !ok {
				ui.Text(c, "Object structure is unavailable. Refresh the schema and try again.").Grow(1).Padding(16).TextColor(theme.TextMuted)
				return
			}
			ui.Row(c).Gap(16).Padding(8, 14).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
				ui.Text(c, "Column").FontSize(11).Bold().Grow(1)
				ui.Text(c, "Type").FontSize(11).Bold().Width(180)
				ui.Text(c, "Nullable").FontSize(11).Bold().Width(90)
				ui.Text(c, "Key").FontSize(11).Bold().Width(90)
			})
			ui.Scroll(c).Grow(1).Children(func() {
				for i, column := range object.Columns {
					ui.Row(c.Key(fmt.Sprintf("db-structure-column-%d", i))).Gap(16).Padding(8, 14).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
						ui.Text(c, column.Name).FontSize(12).Grow(1).SingleLine()
						ui.Text(c, column.Type).FontSize(11).TextColor(theme.TextMuted).Width(180).SingleLine()
						nullable := "No"
						if column.Nullable {
							nullable = "Yes"
						}
						ui.Text(c, nullable).FontSize(11).TextColor(theme.TextMuted).Width(90)
						key := "—"
						if column.PrimaryKey {
							key = "Primary"
						}
						ui.Text(c, key).FontSize(11).TextColor(theme.TextMuted).Width(90)
					})
				}
				if len(object.Columns) == 0 {
					ui.Text(c, "No columns are available for this object.").Padding(14).TextColor(theme.TextMuted)
				}
			})
		})
		return
	}
	if d.ShowFunctionDefinition {
		ui.Column(c).Grow(1).MinHeight(100).Children(func() {
			ui.Row(c).Height(36).Gap(10).Padding(2, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
				opts.IconButton("db-function-back", opts.BackIcon, "Back to SQL query", false, func() {
					d.ShowFunctionDefinition = false
				})
				ui.Text(c, "ƒ").FontSize(16).TextColor(theme.Accent)
				ui.Text(c, "Function definition").FontSize(12).Bold()
				ui.Text(c, d.Schema+"."+d.Table).FontSize(11).TextColor(theme.TextMuted).Grow(1).SingleLine()
				if d.FunctionEditor != nil {
					opts.IconButton("db-copy-function", opts.CopyIcon, "Copy function definition", false, func() {
						c.Services().WriteClipboard(d.FunctionEditor.Buffer.String())
					})
				}
			})
			if d.FunctionStatus != "" {
				color := theme.Danger
				if d.FunctionLoad.Busy {
					color = theme.TextMuted
				}
				ui.Text(c, d.FunctionStatus).Grow(1).Padding(16).TextColor(color)
				return
			}
			if d.FunctionEditor == nil {
				ui.Text(c, "Function definition is unavailable.").Grow(1).Padding(16).TextColor(theme.TextMuted)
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
			editor.View(c.Key("db-function-definition"), d.FunctionEditor).Grow(1).MinWidth(0).MinHeight(0)
		})
		return
	}
	queryHeader := func() {
		ui.Row(c).Height(38).Gap(8).Padding(3, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
			toggle := "▾  SQL editor"
			if d.EditorCollapsed {
				toggle = "▸  SQL editor"
			}
			if quietDatabaseButton(c, theme, "db-editor-toggle", toggle, "Show or hide SQL editor", false, false).Clicked() {
				d.EditorCollapsed = !d.EditorCollapsed
			}
			ui.Box(c).Grow(1)
			quietDatabaseButton(c, theme, "db-query-actions", "More", "SQL actions and recent queries", false, false).PopoverMenuButton(func(m *ui.Menu) {
				busy := d.QueryLoad.Busy
				if m.Item("Run full query").Disabled(busy).Chosen() {
					opts.RunQuery()
				}
				selected := strings.TrimSpace(d.SQL.SelectedText())
				if m.Item("Run selection").Disabled(selected == "" || busy).Chosen() {
					opts.RunSQL(selected)
				}
				if m.Item("Analyze selection").Disabled(selected == "" || busy).Chosen() {
					opts.RunAnalyze(selected)
				}
				m.Separator()
				m.Item("Recent queries").Disabled(true)
				for i, query := range d.History[d.Profile] {
					label := strings.ReplaceAll(strings.TrimSpace(query), "\n", " ")
					if len(label) > 72 {
						label = label[:72] + "…"
					}
					if m.Item(fmt.Sprintf("%d. %s", i+1, label)).Chosen() {
						d.SQL.Buffer.Set(query)
						d.SelectResult(QueryResult)
					}
				}
				if m.Item("Clear recent queries").Disabled(len(d.History[d.Profile]) == 0).Chosen() {
					delete(d.History, d.Profile)
				}
			})
			if d.QueryLoad.Busy && d.QueryCancel != nil {
				if ui.Button(c.Key("db-cancel-query"), "Cancel").Tooltip("Stop the running query").Clicked() && opts.CancelQuery != nil {
					opts.CancelQuery()
				}
			} else if !d.EditorCollapsed {
				if ui.Button(c.Key("db-run"), "Run query").Background(theme.Accent).TextColor(theme.AccentText).
					Tooltip("Run query (" + opts.RunShortcut + ")").Clicked() {
					opts.RunQuery()
				}
			}
		})
	}
	if d.EditorCollapsed {
		ui.Column(c).Grow(1).MinHeight(0).Children(func() {
			queryHeader()
			opts.DrawResults()
		})
		return
	}
	ui.SplitVertical(c, &d.EditorHeight, func() {
		ui.Column(c).Grow(1).MinHeight(100).Children(func() {
			queryHeader()
			confirmBanner(c, theme, d, opts)
			if status := d.Results[QueryResult].Status; status != "" {
				color := theme.Danger
				if d.QueryLoad.Busy || status == "Query cancelled" {
					color = theme.TextMuted
				}
				ui.Text(c, status).FontSize(12).TextColor(color).Padding(4, 14)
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
				if m.Item("Run Query").Chosen() {
					query := selected
					if query == "" {
						query = d.SQL.Buffer.String()
					}
					opts.RunSQL(query)
				}
				if m.Item("Run Analyze").Disabled(selected == "").Chosen() {
					opts.RunAnalyze(selected)
				}
				m.Separator()
				m.EditItems()
			})
		})
	}, func() { opts.DrawResults() }).Grow(1)
}

// confirmBanner asks before running a statement that drops objects or
// changes every row of a table.
func confirmBanner(c *ui.Context, theme *ui.Theme, d *State, opts CenterOptions) {
	if d.ConfirmSQL == "" {
		return
	}
	ui.Column(c).Margin(6, 14).Padding(10, 12).Gap(8).Border(1, theme.Danger.Alpha(0.4)).Radius(8).Background(theme.Danger.Alpha(0.06)).Children(func() {
		ui.Text(c, "This SQL "+d.ConfirmReason+". Run it?").FontSize(12).Bold()
		ui.Text(c, "It runs on "+d.Profile+" and can't be undone from Larik Desktop.").FontSize(11).TextColor(theme.TextMuted)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			trust := d.TrustDestructive[d.Profile]
			if ui.Switch(c.Key("db-confirm-trust"), &trust).Label("Don't ask again for this connection in this pane").Changed() {
				if d.TrustDestructive == nil {
					d.TrustDestructive = map[string]bool{}
				}
				d.TrustDestructive[d.Profile] = trust
			}
			ui.Text(c, "Don't ask again for this connection").FontSize(11).TextColor(theme.TextMuted).Grow(1)
			if ui.Button(c.Key("db-confirm-cancel"), "Cancel").Clicked() {
				d.ConfirmSQL, d.ConfirmReason = "", ""
				delete(d.TrustDestructive, d.Profile)
			}
			if ui.Button(c.Key("db-confirm-run"), "Run").Background(theme.Danger).TextColor(theme.AccentText).Clicked() && opts.ConfirmRun != nil {
				opts.ConfirmRun(d.TrustDestructive[d.Profile])
			}
		})
	})
}
