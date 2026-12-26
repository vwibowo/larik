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
	FocusSQL           func() bool
	// FocusTaken is told once the SQL editor took the focus FocusSQL asked.
	FocusTaken  func()
	IconButton  IconButton
	OpenObject  func(database.Table)
	RunQuery    func()
	RunSQL      func(string)
	RunAnalyze  func(string)
	CancelQuery func()
	// ConfirmRun runs the statement waiting for confirmation; trust skips
	// the question for this connection from now on.
	ConfirmRun  func(trust bool)
	DrawResults func()
}

// codeTheme is the SQL editors' theme: the app's colors over the pane's
// background.
func codeTheme(theme *ui.Theme, opacity float32) *editor.Theme {
	t := editor.DefaultTheme(theme)
	t.Background = theme.Background
	if opacity < 1 {
		pane.SeeThrough(t, theme)
	}
	t.Tokens[editor.TokenKeyword].Color = theme.Accent
	t.Tokens[editor.TokenString].Color = theme.Success
	t.Tokens[editor.TokenComment].Color = theme.TextMuted
	return t
}

// centerShape is what the center's layout depends on.
type centerShape struct {
	structure, function, collapsed bool
	table                          string
	columns                        int
	ok                             bool
	functionStatus                 string
	functionError                  bool
	functionEditor, sql            *editor.State
}

func Center(theme *ui.Theme, opts CenterOptions) {
	d := opts.State
	rev := d.Rev
	ui.DynamicOn(pane.Live(rev, func() centerShape {
		k := centerShape{structure: d.ShowStructure, function: !d.ShowStructure && d.ShowFunctionDefinition, table: d.Schema + "." + d.Table}
		switch {
		case k.structure:
			object, ok := FindObject(d.Tables, d.Schema, d.Table)
			k.ok, k.columns = ok, len(object.Columns)
		case k.function:
			k.functionStatus, k.functionError = d.FunctionStatus, !d.FunctionLoad.Busy
			k.functionEditor = d.FunctionEditor
		default:
			k.table = ""
			k.collapsed, k.sql = d.EditorCollapsed, d.SQL
		}
		return k
	}), func(k centerShape) {
		switch {
		case k.structure:
			structureView(theme, d, opts)
		case k.function:
			functionView(theme, d, k, opts)
		default:
			queryView(theme, d, k, opts)
		}
	})
}

func structureView(theme *ui.Theme, d *State, opts CenterOptions) {
	rev := d.Rev
	muted := s.TextColor(theme.TextMuted)
	border := s.BorderColor(theme.Border)
	object, ok := FindObject(d.Tables, d.Schema, d.Table)
	ui.Column().Style(s.Grow(1), s.MinHeight(100)).Children(func() {
		ui.Row().Style(s.Height(36), s.Gap(10), s.Padding(2, 14), s.Align(s.Center), border, s.BorderWidth(0, 0, 1, 0)).Children(func() {
			opts.IconButton("db-structure-back", opts.BackIcon, "Back to table rows", false, func() {
				if ok {
					opts.OpenObject(object)
				} else {
					d.ShowStructure = false
				}
				rev.Bump()
			})
			ui.Text("Structure").Style(s.FontSize(12), s.FontWeight(s.Bold))
			ui.Text(d.Schema+"."+d.Table).Style(s.FontSize(11), muted, s.Grow(1), s.SingleLine(true))
			if ok {
				ui.Textf("%d columns", len(object.Columns)).Style(s.FontSize(11), muted)
			}
		})
		if !ok {
			ui.Text("Object structure is unavailable. Refresh the schema and try again.").Style(s.Grow(1), s.Padding(16), muted)
			return
		}
		ui.Row().Style(s.Gap(16), s.Padding(8, 14), border, s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Text("Column").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Grow(1))
			ui.Text("Type").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Width(180))
			ui.Text("Nullable").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Width(90))
			ui.Text("Key").Style(s.FontSize(11), s.FontWeight(s.Bold), s.Width(90))
		})
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			for i, column := range object.Columns {
				ui.Row().Key(fmt.Sprintf("db-structure-column-%d", i)).Style(s.Gap(16), s.Padding(8, 14), border, s.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Text(column.Name).Style(s.FontSize(12), s.Grow(1), s.SingleLine(true))
					ui.Text(column.Type).Style(s.FontSize(11), muted, s.Width(180), s.SingleLine(true))
					nullable := "No"
					if column.Nullable {
						nullable = "Yes"
					}
					ui.Text(nullable).Style(s.FontSize(11), muted, s.Width(90))
					key := "—"
					if column.PrimaryKey {
						key = "Primary"
					}
					ui.Text(key).Style(s.FontSize(11), muted, s.Width(90))
				})
			}
			if len(object.Columns) == 0 {
				ui.Text("No columns are available for this object.").Style(s.Padding(14), muted)
			}
		})
	})
}

func functionView(theme *ui.Theme, d *State, k centerShape, opts CenterOptions) {
	c := ui.Current()
	rev := d.Rev
	muted := s.TextColor(theme.TextMuted)
	ui.Column().Style(s.Grow(1), s.MinHeight(100)).Children(func() {
		ui.Row().Style(s.Height(36), s.Gap(10), s.Padding(2, 14), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			opts.IconButton("db-function-back", opts.BackIcon, "Back to SQL query", false, func() {
				d.ShowFunctionDefinition = false
				rev.Bump()
			})
			ui.Text("ƒ").Style(s.FontSize(16), s.TextColor(theme.Accent))
			ui.Text("Function definition").Style(s.FontSize(12), s.FontWeight(s.Bold))
			ui.Text(k.table).Style(s.FontSize(11), muted, s.Grow(1), s.SingleLine(true))
			if k.functionEditor != nil {
				opts.IconButton("db-copy-function", opts.CopyIcon, "Copy function definition", false, func() {
					c.WriteClipboard(k.functionEditor.Buffer.String())
				})
			}
		})
		if k.functionStatus != "" {
			color := s.TextColor(theme.Danger)
			if !k.functionError {
				color = muted
			}
			ui.Text(k.functionStatus).Style(s.Grow(1), s.Padding(16), color)
			return
		}
		if k.functionEditor == nil {
			ui.Text("Function definition is unavailable.").Style(s.Grow(1), s.Padding(16), muted)
			return
		}
		k.functionEditor.Theme = codeTheme(theme, opts.PaneOpacity)
		k.functionEditor.Refresh()
		pane.SolidEditorPopups(k.functionEditor, theme)
		editor.View(k.functionEditor).Key("db-function-definition").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
	})
}

func queryView(theme *ui.Theme, d *State, k centerShape, opts CenterOptions) {
	rev := d.Rev
	queryHeader := func() {
		ui.Row().Style(s.Height(38), s.Gap(8), s.Padding(3, 14), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			toggle := "▾  SQL editor"
			if k.collapsed {
				toggle = "▸  SQL editor"
			}
			quietDatabaseButton(theme, "db-editor-toggle", toggle, "Show or hide SQL editor", false, false).OnClick(func() {
				d.EditorCollapsed = !d.EditorCollapsed
				rev.Bump()
			})
			ui.Show(pane.Bool(rev, func() bool { return d.DraftBy != "" }), func() {
				ui.Text(pane.Live(rev, func() string { return "Drafted by " + d.DraftBy })).Key("db-drafted-by").
					Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.SingleLine(true), s.MinWidth(0)).
					Tooltip("An agent wrote this SQL. Read it before you run it; editing it removes this note.")
			})
			ui.Box().Style(s.Grow(1))
			quietDatabaseButton(theme, "db-query-actions", "More", "SQL actions and recent queries", false, false).PopoverMenuButton(func(m *ui.Menu) {
				busy := d.QueryLoad.Busy
				m.Item("Run full query").Disabled(busy).OnClick(func() {
					opts.RunQuery()
					rev.Bump()
				})
				selected := strings.TrimSpace(d.SQL.SelectedText())
				m.Item("Run selection").Disabled(selected == "" || busy).OnClick(func() {
					opts.RunSQL(selected)
					rev.Bump()
				})
				m.Item("Analyze selection").Disabled(selected == "" || busy).OnClick(func() {
					opts.RunAnalyze(selected)
					rev.Bump()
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
						rev.Bump()
					})
				}
				m.Item("Clear recent queries").Disabled(len(d.History[d.Profile]) == 0).OnClick(func() {
					delete(d.History, d.Profile)
					rev.Bump()
				})
			})
			ui.Show(pane.Bool(rev, func() bool { return d.QueryLoad.Busy && d.QueryCancel != nil }), func() {
				ui.Button("Cancel").Key("db-cancel-query").Tooltip("Stop the running query").OnClick(func() {
					if opts.CancelQuery != nil {
						opts.CancelQuery()
					}
					rev.Bump()
				})
			}, func() {
				if k.collapsed {
					return
				}
				ui.Button("Run query").Key("db-run").Style(s.Background(theme.Accent), s.TextColor(theme.AccentText)).
					Tooltip("Run query (" + opts.RunShortcut + ")").OnClick(func() {
					opts.RunQuery()
					rev.Bump()
				})
			})
		})
	}
	if k.collapsed {
		ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			queryHeader()
			opts.DrawResults()
		})
		return
	}
	height := pane.Ptr(rev, &d.EditorHeight)
	ui.SplitVertical(height, func() {
		ui.Column().Style(s.Grow(1), s.MinHeight(100)).Children(func() {
			queryHeader()
			confirmBanner(theme, d, opts)
			ui.Show(pane.Bool(rev, func() bool { return d.Results[QueryResult].Status != "" }), func() {
				ui.Text(pane.Live(rev, func() string { return d.Results[QueryResult].Status })).Style(s.FontSize(12), s.Padding(4, 14), pane.Attr(rev, func() s.Attr {
					if status := d.Results[QueryResult].Status; d.QueryLoad.Busy || status == "Query cancelled" {
						return s.TextColor(theme.TextMuted)
					}
					return s.TextColor(theme.Danger)
				}))
			})
			k.sql.Theme = codeTheme(theme, opts.PaneOpacity)
			k.sql.Refresh()
			pane.SolidEditorPopups(k.sql, theme)
			sqlEditor := editor.View(k.sql).Key("db-sql").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
			ui.Watch(pane.Live(rev, func() bool { return opts.FocusSQL != nil && opts.FocusSQL() }), func(want, _ bool) {
				if want {
					sqlEditor.Focus()
					if opts.FocusTaken != nil {
						opts.FocusTaken()
					}
				}
			})
			sqlEditor.ContextMenu(func(m *ui.Menu) {
				selected := strings.TrimSpace(d.SQL.SelectedText())
				m.Item("Run Query").OnClick(func() {
					query := selected
					if query == "" {
						query = d.SQL.Buffer.String()
					}
					opts.RunSQL(query)
					rev.Bump()
				})
				m.Item("Run Analyze").Disabled(selected == "").OnClick(func() {
					opts.RunAnalyze(selected)
					rev.Bump()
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
	rev := d.Rev
	ui.Show(pane.Bool(rev, func() bool { return d.ConfirmSQL != "" }), func() {
		ui.Column().Style(s.Margin(6, 14), s.Padding(10, 12), s.Gap(8), s.BorderWidth(1), s.BorderColor(theme.Danger.Alpha(0.4)), s.Radius(8), s.Background(theme.Danger.Alpha(0.06))).Children(func() {
			ui.Text(pane.Live(rev, func() string { return "This SQL " + d.ConfirmReason + ". Run it?" })).Style(s.FontSize(12), s.FontWeight(s.Bold))
			ui.Text(pane.Live(rev, func() string { return "It runs on " + d.Profile + " and can't be undone from Larik Desktop." })).Style(s.FontSize(11), s.TextColor(theme.TextMuted))
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				trust := pane.Field(rev, func() bool { return d.TrustDestructive[d.Profile] }, func(on bool) {
					if d.TrustDestructive == nil {
						d.TrustDestructive = map[string]bool{}
					}
					d.TrustDestructive[d.Profile] = on
				})
				ui.Switch(trust, "").Key("db-confirm-trust").Label("Don't ask again for this connection in this pane")
				ui.Text("Don't ask again for this connection").Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Grow(1))
				ui.Button("Cancel").Key("db-confirm-cancel").OnClick(func() {
					d.ConfirmSQL, d.ConfirmReason = "", ""
					delete(d.TrustDestructive, d.Profile)
					rev.Bump()
				})
				ui.Button("Run").Key("db-confirm-run").Style(s.Background(theme.Danger), s.TextColor(theme.AccentText)).OnClick(func() {
					if opts.ConfirmRun != nil {
						opts.ConfirmRun(d.TrustDestructive[d.Profile])
					}
					rev.Bump()
				})
			})
		})
	})
}
