package database

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	database "larik/internal/desktop/plugins/database/data"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type IconButton func(id string, icon *ui.SVG, tip string, disabled bool, onClick func())

type ResultsOptions struct {
	State            *State
	PaneOpacity      float32
	HasSharedFailure bool
	Export           func()
	LoadRows         func()
	LoadMore         func()
	OpenStructure    func()
	// Commit writes staged edits, Discard drops them, and Preview returns
	// the SQL a commit would run.
	Commit, Discard func()
	Preview         func() (string, error)
}

type InspectorOptions struct {
	State                        *State
	BackIcon, CopyIcon, EditIcon *ui.SVG
	IconButton                   IconButton
}

// gridRowHeight is the height of each row of the results grid.
const gridRowHeight = 24

func quietDatabaseButton(theme *ui.Theme, id, label, tip string, active, disabled bool) ui.Element {
	b := ui.ButtonBase().Key(id).Style(style.Height(28), style.Padding(0, 8), style.Radius(6)).Role(ui.RoleButton).
		Label(tip).Tooltip(tip).Disabled(disabled)
	if !disabled {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		b.Cursor(style.CursorPointer)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if active {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			b.Background(theme.Accent.Alpha(0.14))
		} else if b.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			b.Background(theme.SurfaceHover)
		}
	}
	b.Children(func() {
		color := theme.Text
		if active {
			color = theme.Accent
		} else if disabled {
			color = theme.TextMuted
		}
		// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(label).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true))
	})
	return b
}

func SelectedTSV(v *ResultView, headers bool) string {
	if v.Selection.Len() == 0 {
		return ""
	}
	return TSV(v.Result, v.Grid.SelectedColumns(), v.Selection.Has, headers)
}

func fitResultColumns(v *ResultView) {
	if v.Grid.Columns.Widths == nil {
		v.Grid.Columns.Widths = map[string]float32{}
	}
	for i, name := range v.Result.Columns {
		chars := utf8.RuneCountInString(name)
		for _, row := range v.Result.Rows {
			if i < len(row) && row[i] != nil {
				chars = max(chars, utf8.RuneCountInString(FormatValue(row[i])))
			}
		}
		v.Grid.Columns.Widths[name] = float32(max(90, min(360, chars*7+28)))
	}
}

// selectedRows returns the chosen rows, or the current row.
func selectedRows(v *ResultView, n int) []int {
	var rows []int
	for row := range v.Selection.All() {
		if row >= 0 && row < n {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 && v.SelectedRow >= 0 && v.SelectedRow < n {
		rows = append(rows, v.SelectedRow)
	}
	slices.Sort(rows)
	return rows
}

// CopyRowsAsSQL puts the selected rows of the table page on the clipboard
// as INSERT or UPDATE statements.
func CopyRowsAsSQL(d *State, write func(string), update bool) {
	v := &d.Results[DataResult]
	object, ok := FindObject(d.Tables, d.Schema, d.Table)
	if !ok {
		return
	}
	rows := selectedRows(v, len(v.Result.Rows))
	if len(rows) == 0 {
		d.Status = "Select rows to copy"
		return
	}
	text, err := database.CopyStatements(d.Driver, object, v.Result, rows, update)
	if err != nil {
		d.Status = err.Error()
		return
	}
	write(text)
	kind := "INSERT"
	if update {
		kind = "UPDATE"
	}
	d.Status = fmt.Sprintf("Copied %d rows as %s", len(rows), kind)
	if len(rows) == 1 {
		d.Status = "Copied 1 row as " + kind
	}
}

// PasteCells stages tab-separated text from the current cell.
func PasteCells(d *State, text string) {
	v, e := &d.Results[DataResult], &d.Edits
	block := ParseTSV(text)
	if len(block) == 0 {
		return
	}
	row := max(v.SelectedRow, 0)
	staged, skipped := e.Paste(v.Result, database.Cell{Row: row, Col: cursorColumn(v)}, block)
	switch {
	case skipped > 0:
		d.Status = fmt.Sprintf("Pasted %d cells; skipped %d that can't be edited", staged, skipped)
	default:
		d.Status = fmt.Sprintf("Pasted %d cells", staged)
	}
}

// cursorColumn returns the result column the grid's cell cursor is on.
func cursorColumn(v *ResultView) int {
	if i := columnIndex(v.Result, v.Grid.Cells.Cursor); i >= 0 {
		return i
	}
	return 0
}

// BeginEdit starts typing into a cell of the data grid.
func BeginEdit(d *State, row, col int) {
	v, e := &d.Results[DataResult], &d.Edits
	if ok, why := CellEditable(v.Result, e, row, col); !ok {
		e.Error = why
		return
	}
	text, muted := Display(v.Result, e, row, col)
	if muted {
		text = ""
	}
	e.Active, e.Draft, e.Focus, e.wasFocused, e.Error = &database.Cell{Row: row, Col: col}, text, true, false, ""
}

// finishEdit stages the typed value when it differs from what the cell shows.
func finishEdit(d *State) {
	v, e := &d.Results[DataResult], &d.Edits
	if e.Active == nil {
		return
	}
	cell := *e.Active
	e.Active = nil
	text, muted := Display(v.Result, e, cell.Row, cell.Col)
	if muted && e.Draft == "" || !muted && e.Draft == text {
		return
	}
	e.Set(len(v.Result.Rows), cell, database.CellValue{Text: e.Draft})
	v.FocusGrid = true
}

func Results(theme *ui.Theme, opts ResultsOptions) {
	c := ui.Current()
	d := opts.State
	v := d.CurrentResult()
	r := v.Result
	ui.Column().Style(style.Grow(1), style.MinHeight(100)).Children(func() {
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Height(30), style.Gap(5), style.Padding(0, 10), style.Align(style.Center), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): ui.Tabs takes a signal in 1.0, not a pointer: keep d.ActiveResult in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Tabs(&d.ActiveResult, "Table data", "Query results").Key("db-result-tabs").Label("Database results").Changed() && d.ActiveResult == QueryResult {
				d.EditorCollapsed = false
			}
			if v.Source != "" {
				label := "Table: " + v.Source
				if d.ActiveResult == QueryResult {
					label = v.Source
				}
				ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1), style.SingleLine(true)).Tooltip(label)
			}
		})
		v = d.CurrentResult()
		r = v.Result
		data := d.ActiveResult == DataResult
		e := &d.Edits
		if !data {
			e = &Edits{}
		}
		editable, readOnlyReason := false, ""
		if data {
			editable, readOnlyReason = Editability(d)
		}
		n := len(r.Rows)
		if data && editable {
			n = e.Rows(len(r.Rows))
		}
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Height(30), style.Gap(6), style.Padding(0, 10), style.Align(style.Center), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			if data && d.Table != "" {
				filter := "Filter rows"
				if n := len(d.Filter.Filters); n > 0 {
					filter = fmt.Sprintf("Filter rows · %d", n)
				}
				// TODO(mygo 1.0): this handler changes d.FilterOpen, d.FilterDrafts, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				quietDatabaseButton(theme, "db-filter-toggle", filter, "Filter table rows", d.FilterOpen || len(d.Filter.Filters) > 0, false).OnClick(func() {
					d.FilterOpen = !d.FilterOpen
					if d.FilterOpen && len(d.FilterDrafts) == 0 {
						d.FilterDrafts = []database.Filter{{Op: database.OpEquals}}
					}
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if data && editable {
				// TODO(mygo 1.0): this handler changes v.SelectedRow, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				quietDatabaseButton(theme, "db-add-row", "Add row", "Add a row to this table", false, e.Saving).OnClick(func() {
					row := e.AddRow(len(r.Rows))
					v.SelectedRow = row
					v.Selection.Clear()
					BeginEdit(d, row, cursorColumn(v))
				})
				rows := selectedRows(v, n)
				quietDatabaseButton(theme, "db-delete-rows", "Delete", "Mark the selected rows for deletion (⌫)", false, len(rows) == 0 || e.Saving).OnClick(func() {
					e.Delete(len(r.Rows), rows)
				})
			} else if data && readOnlyReason != "" {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(readOnlyReason).Style(style.FontSize(11), style.TextColor(theme.TextMuted), style.SingleLine(true))
			}
			ui.Box().Style(style.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if data && e.Count() > 0 {
				count := e.Count()
				label := fmt.Sprintf("%d changes", count)
				if count == 1 {
					label = "1 change"
				}
				// TODO(mygo 1.0): .TextColor(theme.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(theme.Accent), style.SingleLine(true))
				// TODO(mygo 1.0): this handler changes e.Review, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				quietDatabaseButton(theme, "db-review-edits", "Review SQL", "Show the SQL a commit runs", e.Review, false).OnClick(func() {
					e.Review = !e.Review
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if quietDatabaseButton(theme, "db-discard-edits", "Discard", "Discard staged changes", false, e.Saving).Clicked() && opts.Discard != nil {
					opts.Discard()
				}
				commit := "Commit"
				if e.Saving {
					commit = "Saving…"
				}
				// TODO(mygo 1.0): .Background(theme.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if ui.Button(commit).Key("db-commit-edits").Style(style.Background(theme.Accent), style.TextColor(theme.AccentText)).
					Tooltip("Write the changes in one transaction (⌘S)").Disabled(e.Saving).Clicked() && opts.Commit != nil {
					finishEdit(d)
					opts.Commit()
				}
			}
			quietDatabaseButton(theme, "db-table-actions", "More", "Table and result actions", false, false).PopoverMenuButton(func(m *ui.Menu) {
				if data && d.Table != "" {
					// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
					if m.Item("Open structure").Chosen() && opts.OpenStructure != nil {
						opts.OpenStructure()
					}
					m.Item("Fit columns to loaded rows").Disabled(len(r.Columns) == 0).OnClick(func() {
						fitResultColumns(v)
					})
					m.Item("Copy table name").OnClick(func() {
						// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
						c.Services().WriteClipboard(v.Source)
					})
					m.Item("Copy rows as INSERT").Disabled(len(r.Rows) == 0).OnClick(func() {
						CopyRowsAsSQL(d, c.Services().WriteClipboard, false)
					})
					m.Item("Copy rows as UPDATE").Disabled(len(r.Rows) == 0).OnClick(func() {
						CopyRowsAsSQL(d, c.Services().WriteClipboard, true)
					})
					m.Separator()
				}
				// TODO(mygo 1.0): this handler changes d.ShowDetails, d.Region, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				m.Item("View row details").Disabled(!d.HasSelectedRow()).OnClick(func() {
					d.ShowDetails = true
					if d.Compact {
						d.Region = DetailsRegion
					}
				})
				if len(r.Columns) > 0 {
					for _, item := range []struct {
						label   string
						headers bool
					}{{"Copy selection", false}, {"Copy with headers", true}} {
						m.Item(item.label).Disabled(v.Selection.Len() == 0).OnClick(func() {
							if selected := SelectedTSV(v, item.headers); selected != "" {
								c.Services().WriteClipboard(selected)
							}
						})
					}
					// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
					if m.Item("Export loaded rows as CSV").Chosen() && opts.Export != nil {
						opts.Export()
					}
				}
			})
		})
		if d.Pending != nil {
			// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(theme.Danger.Alpha(0.06)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Gap(8), style.Padding(6, 14), style.Align(style.Center), style.BorderColor(theme.Border), style.Background(theme.Danger.Alpha(0.06)), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Textf("%d uncommitted table changes would be lost.", d.Edits.Count()).Style(style.FontSize(12), style.Grow(1))
				// TODO(mygo 1.0): this handler changes d.Pending, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button("Keep editing").Key("db-pending-keep").OnClick(func() {
					d.Pending = nil
				})
				// TODO(mygo 1.0): this handler changes d.Edits, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Button("Discard changes").Key("db-pending-discard").Style(style.TextColor(theme.Danger)).OnClick(func() {
					action := d.Pending
					d.Pending, d.Edits = nil, Edits{}
					action()
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if data && e.Error != "" {
			// TODO(mygo 1.0): .TextColor(theme.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(e.Error).Style(style.FontSize(12), style.TextColor(theme.Danger), style.Padding(6, 14))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if data && e.Review && e.Count() > 0 && opts.Preview != nil {
			preview, err := opts.Preview()
			if err != nil {
				preview = err.Error()
			}
			// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.MaxHeight(180), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.ScrollView().Style(style.Grow(1)).Children(func() {
					ui.Text(preview).Style(style.FontSize(11), style.Font("monospace"), style.Padding(8, 14)).Selectable()
				})
			})
		}
		if data && d.FilterOpen {
			filterBar(theme, d, opts)
		}
		if len(r.Columns) == 0 {
			message := "Select a table to browse its rows."
			muted := theme.TextMuted
			if !data {
				message = "Run a SQL query to see its results."
				if d.ReadOnly {
					message = "Run a read-only SQL query to see its results."
				}
				if v.Notice != "" && v.Status == "" {
					message, muted = v.Notice, theme.Text
				}
			}
			// TODO(mygo 1.0): .TextColor(muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(message).Style(style.Grow(1), style.Padding(16), style.TextColor(muted))
		} else {
			drawGrid(theme, d, v, e, n, data, editable, opts)
		}
		noUniqueKey := false
		if data {
			if object, ok := FindObject(d.Tables, d.Schema, d.Table); ok && database.IsEditable(object.Type) {
				noUniqueKey = true
				for _, column := range object.Columns {
					if column.PrimaryKey {
						noUniqueKey = false
						break
					}
				}
			}
		}
		if noUniqueKey && d.Narrow {
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("No unique key; pages may shift").Style(style.FontSize(11), style.TextColor(theme.TextMuted), style.Padding(4, 14))
		}
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Height(32), style.Gap(8), style.Padding(4, 14), style.Align(style.Center), style.BorderColor(theme.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			hasSharedFailure := opts.HasSharedFailure
			if v.Status != "" || d.Status != "" {
				status := v.Status
				if d.Status != "" {
					status = d.Status
				}
				if !hasSharedFailure {
					color := theme.Danger
					if d.Loading() || d.SchemaLoad.Busy || strings.HasPrefix(status, "Exported ") || strings.HasPrefix(status, "Copied ") || strings.HasPrefix(status, "Pasted ") || status == "Query cancelled" {
						color = theme.TextMuted
					}
					// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(status).Style(style.FontSize(11), style.TextColor(color), style.Grow(1), style.SingleLine(true))
				}
			} else {
				label := fmt.Sprintf("%d rows · %s", len(r.Rows), Timing(v.Elapsed))
				if data && len(r.Rows) > 0 {
					label = fmt.Sprintf("Rows %d–%d", v.Offset+1, v.Offset+len(r.Rows))
					if d.CountKey != "" && d.RowCount >= 0 {
						label += " of " + FormatCount(d.RowCount, d.CountExact)
					}
					label += " · " + Timing(v.Elapsed)
				}
				if r.Truncated {
					switch {
					case !data || r.NextOffset == 0:
						label += " · Truncated at row or 1 MiB limit"
					case pageCount(d) == 0:
						label += " · More rows available"
					}
				}
				if r.ValuesTruncated {
					label += " · Some values shortened"
				}
				if v.Notice != "" && (data || len(r.Columns) > 0) {
					label = v.Notice + " · " + label
				}
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(style.FontSize(11), style.TextColor(theme.TextMuted), style.Grow(1), style.SingleLine(true))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !data && v.Query != "" && r.Truncated && v.Limit < database.MaxRows {
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if ui.Button("Load more").Key("db-load-more").Disabled(d.QueryLoad.Busy).Tooltip(fmt.Sprintf("Run the query again for up to %d rows", min(database.MaxRows, v.Limit+database.DefaultRows))).Clicked() && opts.LoadMore != nil {
					opts.LoadMore()
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if data {
				if noUniqueKey && !d.Narrow {
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("No unique key; pages may shift").Style(style.FontSize(11), style.TextColor(theme.TextMuted)).Tooltip("Rows without a primary key have no stable page order")
				}
				if d.PageSize <= 0 {
					d.PageSize = database.DefaultRows
				}
				pageSize := fmt.Sprint(d.PageSize)
				if !d.Narrow {
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Rows per page").Style(style.FontSize(11), style.TextColor(theme.TextMuted))
				}
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep pageSize in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.Select(&pageSize, []string{"25", "50", "100", "250", "500"}).Key("db-page-size").Style(style.Width(72)).Label("Rows per page").Changed() {
					size := d.PageSize
					fmt.Sscan(pageSize, &size)
					d.Guard(func() {
						d.PageSize = size
						v.Offset = 0
						opts.LoadRows()
					})
				}
				if pages := pageCount(d); pages > 1 {
					if !d.Narrow {
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Page").Style(style.FontSize(11), style.TextColor(theme.TextMuted))
					}
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.PageInput in a *ui.Signal and pass it
					page := ui.TextInput(&d.PageInput).Placeholder(fmt.Sprint(v.Offset/max(1, d.PageSize) + 1)).Key("db-page").Style(style.Width(56)).Label("Page number")
					// TODO(mygo 1.0): this handler changes d.PageInput, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					page.OnSubmit(func() {
						var n int
						if _, err := fmt.Sscan(strings.TrimSpace(d.PageInput), &n); err != nil || n < 1 {
							d.PageInput = ""
						} else {
							offset := min((min(n, pages)-1)*d.PageSize, database.MaxOffset)
							d.PageInput = ""
							d.Guard(func() {
								v.Offset = offset
								opts.LoadRows()
							})
						}
					})
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("of "+FormatCount(int64(pages), d.CountExact)).Style(style.FontSize(11), style.TextColor(theme.TextMuted), style.SingleLine(true))
				}
				ui.Button("Previous").Key("db-prev").Disabled(d.RowsLoad.Busy || v.Offset == 0).OnClick(func() {
					d.Guard(func() {
						v.Offset = max(0, v.Offset-d.PageSize)
						opts.LoadRows()
					})
				})
				ui.Button("Next").Key("db-next").Disabled(d.RowsLoad.Busy || r.NextOffset == 0).OnClick(func() {
					next := r.NextOffset
					d.Guard(func() {
						v.Offset = next
						opts.LoadRows()
					})
				})
			}
		})
	})
}

// drawGrid draws the result table. On an editable table page, Enter or a
// double click edits the current cell, ⌫ marks rows for deletion, and ⌘Z
// undoes the last staged change.
func drawGrid(theme *ui.Theme, d *State, v *ResultView, e *Edits, n int, data, editable bool, opts ResultsOptions) {
	c := ui.Current()
	r := v.Result
	loaded := len(r.Rows)
	cols := make([]ui.TableColumn, len(r.Columns)+1)
	cols[0] = ui.TableColumn{ID: "_row", Title: "#", Width: 46, Fixed: true, RowHeader: true}
	for i, name := range r.Columns {
		align := style.Start
		for _, row := range r.Rows {
			if i >= len(row) || row[i] == nil {
				continue
			}
			switch row[i].(type) {
			case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
				align = style.End
			}
			break
		}
		id := fmt.Sprintf("%d", i)
		if data {
			id = name
		}
		cols[i+1] = ui.TableColumn{ID: id, Title: name, Width: 190, MinWidth: 90, Align: align, Sortable: data}
	}
	v.Grid.Selected = &v.SelectedRow
	v.Grid.Selection = &v.Selection
	v.Grid.CellSelect = true
	if data {
		v.Grid.Sort = &d.Sort
	} else {
		v.Grid.Sort = nil
	}
	v.Grid.Label = func(row int) string {
		if row >= loaded {
			return fmt.Sprintf("New row %d", row-loaded+1)
		}
		return fmt.Sprintf("Row %d", v.Offset+row+1)
	}
	gridTheme := *theme
	// Compact rows show more of the data: the header is 8 spacings high
	// and every row of the body is gridRowHeight.
	gridTheme.Spacing = 3.5
	v.Grid.RowHeight = gridRowHeight
	gridTheme.SurfaceHover = theme.Text.Alpha(0.08)
	if opts.PaneOpacity < 1 {
		gridTheme.Background = theme.Background.Alpha(0)
		gridTheme.InverseText = theme.Background
	}
	editing := false
	// TODO(mygo 1.0): ui.Themed takes a signal in 1.0, not a pointer: keep gridTheme in a *ui.Signal and pass it
	ui.Themed(&gridTheme).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
		// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: ui.Table(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
		grid := ui.Table(&v.Grid, cols, n, func(row, col int) {
			deleted := e.Deleted[row]
			added := row >= loaded
			if col == 0 {
				label := fmt.Sprint(v.Offset + row + 1)
				color := theme.TextMuted
				switch {
				case added:
					label, color = "+", theme.Success
				case deleted:
					label, color = "−", theme.Danger
				}
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(style.FontSize(11), style.TextColor(color), style.SingleLine(true))
				return
			}
			col--
			cell := database.Cell{Row: row, Col: col}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if e.Active != nil && *e.Active == cell {
				editing = true
				// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep e.Draft in a *ui.Signal and pass it
				in := ui.TextInputBase(&e.Draft).Key("db-cell-input").Style(style.FontSize(12), style.Grow(1), style.MinWidth(0)).Label("Edit " + r.Columns[col])
				if e.Focus {
					// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
					in.Focus()
					e.Focus = false
				}
				in.OnShortcut(0, ui.KeyEscape, func() { e.Active, v.FocusGrid = nil, true })
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
				if in.Submitted() {
					finishEdit(d)
					e.justFinished = true
				} else if in.Focused() {
					e.wasFocused = true
				} else if e.wasFocused {
					finishEdit(d) // the input lost focus
				}
				return
			}
			value, muted := Display(r, e, row, col)
			_, staged := e.Staged(loaded, cell)
			text := ui.Text(value).Style(style.FontSize(12), style.SingleLine(true)).Tooltip(value)
			switch {
			case v.Grid.CellSelected(row, col+1):
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				text.TextColor(theme.AccentText)
			case deleted || muted:
				// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
				text.TextColor(theme.TextMuted)
			}
			if data && (deleted || added || staged) {
				color := theme.Accent.Alpha(0.16)
				if deleted {
					color = theme.Danger.Alpha(0.12)
				} else if added && !staged {
					color = theme.Success.Alpha(0.08)
				} else if added {
					color = theme.Success.Alpha(0.16)
				}
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				text.Background(color).Radius(3).Padding(0, 3)
			}
		}).Key(fmt.Sprintf("db-grid-%d", d.ActiveResult)).
			Style(style.Grow(1))
		grid.OnShortcut(ui.Cmd, ui.KeyC, func() {
			if selected := SelectedTSV(v, false); selected != "" {
				// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
				c.Services().WriteClipboard(selected)
			}
		})
		if data && editable {
			remove := func() {
				if e.Active == nil && !e.Saving {
					e.Delete(loaded, selectedRows(v, n))
				}
			}
			grid.OnShortcut(0, ui.KeyBackspace, remove)
			grid.OnShortcut(0, ui.KeyDelete, remove)
			grid.OnShortcut(ui.Cmd, ui.KeyZ, func() {
				if e.Active == nil {
					e.Undo()
				}
			})
			svc := c.Services()
			grid.OnShortcut(ui.Cmd, ui.KeyV, func() {
				if e.Active == nil && !e.Saving {
					PasteCells(d, svc.ReadClipboard())
				}
			})
			grid.ContextMenu(func(m *ui.Menu) {
				row, col := v.SelectedRow, cursorColumn(v)
				valid := row >= 0 && row < n
				cell := database.Cell{Row: row, Col: col}
				canEdit := false
				if valid {
					canEdit, _ = CellEditable(r, e, row, col)
				}
				name := ""
				if col < len(r.Columns) {
					name = r.Columns[col]
				}
				m.Item("Edit " + name).Disabled(!canEdit).OnClick(func() {
					BeginEdit(d, row, col)
				})
				m.Item("Set to NULL").Disabled(!canEdit).OnClick(func() {
					e.Set(loaded, cell, database.CellValue{Null: true})
				})
				_, staged := e.Staged(loaded, cell)
				// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
				if row >= loaded {
					m.Item("Use column default").Disabled(!valid || !staged).OnClick(func() {
						e.UseDefault(loaded, cell)
					})
				} else if m.Item("Revert cell").Disabled(!valid || !staged || e.Deleted[row]).Chosen() {
					e.UseDefault(loaded, cell)
				}
				m.Separator()
				// TODO(mygo 1.0): this handler changes v.SelectedRow, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				m.Item("Add row").Disabled(e.Saving).OnClick(func() {
					added := e.AddRow(loaded)
					v.SelectedRow = added
					BeginEdit(d, added, col)
				})
				rows := selectedRows(v, n)
				m.Item("Delete rows").Disabled(len(rows) == 0 || e.Saving).OnClick(func() {
					e.Delete(loaded, rows)
				})
				// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
				if valid && row < loaded && e.Deleted[row] && m.Item("Restore row").Chosen() {
					e.Restore(row)
				}
				m.Item("Undo").Disabled(len(e.history) == 0).OnClick(func() {
					e.Undo()
				})
				m.Separator()
				m.Item("Copy selection").Disabled(v.Selection.Len() == 0).OnClick(func() {
					if selected := SelectedTSV(v, false); selected != "" {
						c.Services().WriteClipboard(selected)
					}
				})
				m.Item("Paste").Disabled(e.Saving).OnClick(func() {
					PasteCells(d, c.Services().ReadClipboard())
				})
				m.Submenu("Copy Rows As", func(sub *ui.Menu) {
					sub.Item("INSERT").OnClick(func() {
						CopyRowsAsSQL(d, c.Services().WriteClipboard, false)
					})
					sub.Item("UPDATE").OnClick(func() {
						CopyRowsAsSQL(d, c.Services().WriteClipboard, true)
					})
				})
			})
		}
		if v.FocusGrid && !editing && v.Grid.Focus() {
			v.FocusGrid = false
		}
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		if grid.Submitted() && !e.justFinished {
			switch {
			case data && editable && e.Active == nil && v.SelectedRow >= 0 && v.SelectedRow < n:
				BeginEdit(d, v.SelectedRow, cursorColumn(v))
			case d.HasSelectedRow():
				v.FocusGrid = !d.Compact
				d.ShowDetails = true
				if d.Compact {
					d.Region = DetailsRegion
				}
			}
		}
		e.justFinished = false
		if !editing && e.Active != nil && (e.Active.Row >= n || e.wasFocused) {
			// The edited row scrolled out of view or went away.
			finishEdit(d)
		}
		if data && d.Sort != d.LoadedSort && !d.RowsLoad.Busy {
			wanted := d.Sort
			if e.Count() > 0 {
				d.Sort = d.LoadedSort
			}
			d.Guard(func() {
				d.Sort, d.LoadedSort = wanted, wanted
				v.Offset = 0
				opts.LoadRows()
			})
		}
	})
}

func Inspector(theme *ui.Theme, opts InspectorOptions) {
	c := ui.Current()
	d := opts.State
	v := d.CurrentResult()
	// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 0, 1)).Children(func() {
		ui.Row().Style(style.Height(38), style.Padding(8, 14), style.Align(style.Center)).Children(func() {
			ui.Text("Details").Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1))
			if d.Compact {
				opts.IconButton("db-details-back", opts.BackIcon, "Back to results", false, func() { d.Region = ResultsRegion })
			}
		})
		if !d.HasSelectedRow() {
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Select a row to inspect its fields.").Style(style.Padding(12), style.TextColor(theme.TextMuted))
			return
		}
		data := d.ActiveResult == DataResult
		editable := false
		if data {
			editable, _ = Editability(d)
		}
		e := &d.Edits
		if !data {
			e = &Edits{}
		}
		row := v.SelectedRow
		loaded := len(v.Result.Rows)
		ui.ScrollView().Style(style.Grow(1)).Children(func() {
			for i, name := range v.Result.Columns {
				value, _ := Display(v.Result, e, row, i)
				cell := database.Cell{Row: row, Col: i}
				_, staged := e.Staged(loaded, cell)
				canEdit := false
				if editable && opts.EditIcon != nil {
					canEdit, _ = CellEditable(v.Result, e, row, i)
				}
				// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				field := ui.Column().Key(fmt.Sprintf("db-field-%d", i)).Style(style.Padding(8, 12), style.Gap(3), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0))
				if staged {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					field.Background(theme.Accent.Alpha(0.08))
				}
				field.Children(func() {
					ui.Row().Style(style.Align(style.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(name).Style(style.FontSize(10), style.TextColor(theme.TextMuted), style.Grow(1))
						if canEdit && d.InspectorField != i {
							opts.IconButton(fmt.Sprintf("db-edit-field-%d", i), opts.EditIcon, "Edit "+name, false, func() {
								text, muted := Display(v.Result, e, row, i)
								if muted {
									text = ""
								}
								d.InspectorField, d.InspectorDraft = i, text
							})
						}
						opts.IconButton(fmt.Sprintf("db-copy-field-%d", i), opts.CopyIcon, "Copy "+name, false, func() {
							// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
							c.Services().WriteClipboard(value)
						})
					})
					if d.InspectorField != i || !canEdit {
						ui.Text(value).Style(style.FontSize(12)).Tooltip(value).Selectable()
						return
					}
					// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep d.InspectorDraft in a *ui.Signal and pass it
					ui.TextArea(&d.InspectorDraft).Key(fmt.Sprintf("db-field-input-%d", i)).Style(style.FontSize(12), style.MinHeight(60), style.Width(style.Fill)).Label("New value for " + name)
					ui.Row().Style(style.Gap(6), style.Justify(style.End)).Children(func() {
						// TODO(mygo 1.0): this handler changes d.InspectorField, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						ui.Button("Cancel").Key(fmt.Sprintf("db-field-cancel-%d", i)).OnClick(func() {
							d.InspectorField = -1
						})
						ui.Button("Set NULL").Key(fmt.Sprintf("db-field-null-%d", i)).OnClick(func() {
							e.Set(loaded, cell, database.CellValue{Null: true})
							d.InspectorField = -1
						})
						// TODO(mygo 1.0): .Background(theme.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(theme.AccentText) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Button("Apply").Key(fmt.Sprintf("db-field-apply-%d", i)).Style(style.Background(theme.Accent), style.TextColor(theme.AccentText)).OnClick(func() {
							e.Set(loaded, cell, database.CellValue{Text: d.InspectorDraft})
							d.InspectorField = -1
						})
					})
				})
			}
		})
	})
}

// filterBar edits the conditions rows must meet: a column, an operator,
// and, unless the operator is a NULL test, a value. Apply reloads the
// first page.
func filterBar(theme *ui.Theme, d *State, opts ResultsOptions) {
	object, ok := FindObject(d.Tables, d.Schema, d.Table)
	if !ok {
		return
	}
	columns := []string{"Choose column"}
	for _, column := range object.Columns {
		columns = append(columns, column.Name)
	}
	labels := make([]string, len(database.FilterOps))
	for i, op := range database.FilterOps {
		labels[i] = op.Label
	}
	v := &d.Results[DataResult]
	apply := func(filters []database.Filter) {
		d.Guard(func() {
			d.Filter = database.RowOptions{Filters: filters}
			v.Offset = 0
			opts.LoadRows()
		})
	}
	// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Gap(4), style.Padding(4, 14), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		remove := -1
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i := range d.FilterDrafts {
			f := &d.FilterDrafts[i]
			ui.Row().Key(fmt.Sprintf("db-filter-%d", i)).Style(style.Height(32), style.Gap(8), style.Align(style.Center)).Children(func() {
				column := f.Column
				if column == "" {
					column = columns[0]
				}
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep column in a *ui.Signal and pass it
				// TODO(mygo 1.0): .Width(map[bool]float32{true: 130, false: 180}[d.Narrow]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.Select(&column, columns).Key("column").Style(style.Width(map[bool]float32{true: 130, false: 180}[d.Narrow])).Label("Filter column").Changed() {
					f.Column = map[bool]string{true: "", false: column}[column == columns[0]]
				}
				label := labels[0]
				for _, op := range database.FilterOps {
					if op.Op == f.Op {
						label = op.Label
					}
				}
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep label in a *ui.Signal and pass it
				// TODO(mygo 1.0): .Width(map[bool]float32{true: 100, false: 120}[d.Narrow]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.Select(&label, labels).Key("op").Style(style.Width(map[bool]float32{true: 100, false: 120}[d.Narrow])).Label("Filter operator").Changed() {
					for _, op := range database.FilterOps {
						if op.Label == label {
							f.Op = op.Op
						}
					}
				}
				if database.NeedsValue(f.Op) {
					placeholder := "Value"
					if f.Op == database.OpIn {
						placeholder = "a, b, c"
					}
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep f.Value in a *ui.Signal and pass it
					in := ui.TextInput(&f.Value).Placeholder(placeholder).Key("value").Style(style.Grow(1), style.MinWidth(80)).Label("Filter value")
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					if in.Submitted() && validFilters(d.FilterDrafts) {
						apply(append([]database.Filter(nil), d.FilterDrafts...))
					}
				} else {
					ui.Box().Style(style.Grow(1))
				}
				// TODO(mygo 1.0): this handler changes remove, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				quietDatabaseButton(theme, "remove", "×", "Remove condition", false, false).OnClick(func() {
					remove = i
				})
			})
		}
		if remove >= 0 {
			d.FilterDrafts = append(d.FilterDrafts[:remove], d.FilterDrafts[remove+1:]...)
		}
		ui.Row().Style(style.Height(32), style.Gap(8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): this handler changes d.FilterDrafts, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			quietDatabaseButton(theme, "db-filter-add", "+ Condition", "Add a condition rows must also meet", false, false).OnClick(func() {
				d.FilterDrafts = append(d.FilterDrafts, database.Filter{Op: database.OpEquals})
			})
			ui.Box().Style(style.Grow(1))
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if len(d.Filter.Filters) > 0 && quietDatabaseButton(theme, "db-filter-clear", "Clear", "Remove every filter", false, d.RowsLoad.Busy).Clicked() {
				d.FilterDrafts = []database.Filter{{Op: database.OpEquals}}
				apply(nil)
			}
			ui.Button("Apply").Key("db-filter-apply").Disabled(d.RowsLoad.Busy || !validFilters(d.FilterDrafts)).OnClick(func() {
				apply(append([]database.Filter(nil), d.FilterDrafts...))
			})
		})
	})
}

// validFilters reports whether every drafted condition names a column.
func validFilters(filters []database.Filter) bool {
	for _, f := range filters {
		if f.Column == "" {
			return false
		}
	}
	return true
}

// pageCount is the number of pages the counted rows fill, or 0 when the
// count is unknown.
func pageCount(d *State) int {
	if d.CountKey == "" || d.RowCount <= 0 || d.PageSize <= 0 {
		return 0
	}
	return int((d.RowCount + int64(d.PageSize) - 1) / int64(d.PageSize))
}

// FormatCount writes a row count with thousands separators, or an estimate
// rounded and marked with ~.
func FormatCount(n int64, exact bool) string {
	if !exact {
		switch {
		case n >= 1_000_000_000:
			return fmt.Sprintf("~%.1fB", float64(n)/1e9)
		case n >= 1_000_000:
			return fmt.Sprintf("~%.1fM", float64(n)/1e6)
		case n >= 1_000:
			return fmt.Sprintf("~%dK", (n+500)/1000)
		}
		return fmt.Sprintf("~%d", n)
	}
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
