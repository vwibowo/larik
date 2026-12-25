package database

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	database "larik/internal/desktop/plugins/database/data"

	"larik/internal/desktop/pane"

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
	color := theme.Text
	switch {
	case active:
		color = theme.Accent
	case disabled:
		color = theme.TextMuted
	}
	b := ui.ButtonBase().Key(id).Style(style.Height(28), style.Padding(0, 8), style.Radius(6),
		style.When(active, style.Background(theme.Accent.Alpha(0.14))),
		style.When(!disabled, style.Cursor(style.CursorPointer)),
		style.When(!disabled && !active, style.Hover(style.Background(theme.SurfaceHover)))).
		Role(ui.RoleButton).Label(tip).Tooltip(tip).Disabled(disabled)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(color), style.SingleLine(true))
	})
	return b
}

// SelectedTSV is the chosen cells of columns as tab-separated text.
func SelectedTSV(v *ResultView, columns []string, headers bool) string {
	v.ready()
	if v.Selection.PeekLen() == 0 {
		return ""
	}
	return TSV(v.Result, columns, v.Selection.PeekHas, headers)
}

func fitResultColumns(v *ResultView) {
	widths := v.ColumnWidths()
	for i, name := range v.Result.Columns {
		chars := utf8.RuneCountInString(name)
		for _, row := range v.Result.Rows {
			if i < len(row) && row[i] != nil {
				chars = max(chars, utf8.RuneCountInString(FormatValue(row[i])))
			}
		}
		widths[name] = float32(max(90, min(360, chars*7+28)))
	}
	v.SetColumnWidths(widths)
}

// selectedRows returns the chosen rows, or the current row.
func selectedRows(v *ResultView, n int) []int {
	v.ready()
	var rows []int
	for _, row := range v.Selection.PeekKeys() {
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
	v.ready()
	if i := columnIndex(v.Result, v.Cells.Peek().Cursor); i >= 0 {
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
	d := opts.State
	rev := d.Rev
	muted := style.TextColor(theme.TextMuted)
	border := style.Of(style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0))
	active := pane.Field(rev, func() int { return d.ActiveResult }, func(i int) {
		d.ActiveResult = i
		if i == QueryResult {
			d.EditorCollapsed = false
		}
	})
	ui.Column().Style(style.Grow(1), style.MinHeight(100)).Children(func() {
		ui.Row().Style(style.Height(30), style.Gap(5), style.Padding(0, 10), style.Align(style.Center), border).Children(func() {
			ui.Tabs(active, "Table data", "Query results").Key("db-result-tabs").Label("Database results")
			label := pane.Live(rev, func() string {
				v := d.CurrentResult()
				if v.Source == "" {
					return ""
				}
				if d.ActiveResult == QueryResult {
					return v.Source
				}
				return "Table: " + v.Source
			})
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1), style.SingleLine(true)).Tooltip(label)
		})
		ui.Row().Style(style.Height(30), style.Gap(6), style.Padding(0, 10), style.Align(style.Center), border).Children(func() {
			resultsToolbar(theme, d, opts)
		})
		ui.Show(pane.Bool(rev, func() bool { return d.Pending != nil }), func() {
			ui.Row().Style(style.Gap(8), style.Padding(6, 14), style.Align(style.Center), border, style.Background(theme.Danger.Alpha(0.06))).Children(func() {
				ui.Text(pane.Live(rev, func() string {
					return fmt.Sprintf("%d uncommitted table changes would be lost.", d.Edits.Count())
				})).Style(style.FontSize(12), style.Grow(1))
				ui.Button("Keep editing").Key("db-pending-keep").OnClick(func() {
					d.Pending = nil
					rev.Bump()
				})
				ui.Button("Discard changes").Key("db-pending-discard").Style(style.TextColor(theme.Danger)).OnClick(func() {
					action := d.Pending
					d.Pending, d.Edits = nil, Edits{}
					if action != nil {
						action()
					}
					rev.Bump()
				})
			})
		})
		ui.Show(pane.Bool(rev, func() bool { return d.ActiveResult == DataResult && d.Edits.Error != "" }), func() {
			ui.Text(pane.Live(rev, func() string { return d.Edits.Error })).Style(style.FontSize(12), style.TextColor(theme.Danger), style.Padding(6, 14))
		})
		ui.Show(pane.Bool(rev, func() bool {
			return d.ActiveResult == DataResult && d.Edits.Review && d.Edits.Count() > 0 && opts.Preview != nil
		}), func() {
			preview := pane.Live(rev, func() string {
				text, err := opts.Preview()
				if err != nil {
					return err.Error()
				}
				return text
			})
			ui.Column().Style(style.MaxHeight(180), border).Children(func() {
				ui.ScrollView().Style(style.Grow(1)).Children(func() {
					ui.Text(preview).Style(style.FontSize(11), style.Font("monospace"), style.Padding(8, 14)).Selectable()
				})
			})
		})
		ui.Show(pane.Bool(rev, func() bool { return d.ActiveResult == DataResult && d.FilterOpen }), func() {
			filterBar(theme, d, opts)
		})
		// The body: a message, or the grid, made anew as the result's
		// columns change.
		type body struct {
			result  int
			columns string
			message string
			notice  bool
		}
		ui.DynamicOn(pane.Live(rev, func() body {
			v := d.CurrentResult()
			b := body{result: d.ActiveResult, columns: strings.Join(v.Result.Columns, "\x00")}
			if len(v.Result.Columns) > 0 {
				b.columns = fmt.Sprintf("%p\x00%s", v, b.columns)
				return b
			}
			b.message = "Select a table to browse its rows."
			if d.ActiveResult != DataResult {
				b.message = "Run a SQL query to see its results."
				if d.ReadOnly {
					b.message = "Run a read-only SQL query to see its results."
				}
				if v.Notice != "" && v.Status == "" {
					b.message, b.notice = v.Notice, true
				}
			}
			return b
		}), func(b body) {
			if b.message != "" {
				color := muted
				if b.notice {
					color = style.TextColor(theme.Text)
				}
				ui.Text(b.message).Style(style.Grow(1), style.Padding(16), color)
				return
			}
			drawGrid(theme, d, d.CurrentResult(), b.result == DataResult, opts)
		})
		ui.Show(pane.Bool(rev, func() bool { return noUniqueKey(d) && d.Narrow }), func() {
			ui.Text("No unique key; pages may shift").Style(style.FontSize(11), muted, style.Padding(4, 14))
		})
		ui.Row().Style(style.Height(32), style.Gap(8), style.Padding(4, 14), style.Align(style.Center), style.BorderColor(theme.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			resultsStatus(theme, d, opts)
		})
	})
}

// noUniqueKey tells whether the table browsed has no primary key, so its
// pages have no stable order.
func noUniqueKey(d *State) bool {
	if d.ActiveResult != DataResult {
		return false
	}
	object, ok := FindObject(d.Tables, d.Schema, d.Table)
	if !ok || !database.IsEditable(object.Type) {
		return false
	}
	for _, column := range object.Columns {
		if column.PrimaryKey {
			return false
		}
	}
	return true
}

// resultsToolbar is the row of the results' actions, made anew as what it
// shows changes.
func resultsToolbar(theme *ui.Theme, d *State, opts ResultsOptions) {
	rev := d.Rev
	c := ui.Current()
	type toolbar struct {
		data, table, filterOn, editable, saving, noRows, hasRows, hasColumns, selected, hasSelection, review bool
		filters, changes                                                                                     int
		readOnly                                                                                             string
	}
	ui.DynamicOn(pane.Live(rev, func() toolbar {
		v := d.CurrentResult()
		data := d.ActiveResult == DataResult
		t := toolbar{data: data, table: d.Table != "", filterOn: d.FilterOpen || len(d.Filter.Filters) > 0, filters: len(d.Filter.Filters),
			hasRows: len(v.Result.Rows) > 0, hasColumns: len(v.Result.Columns) > 0, selected: d.HasSelectedRow(), hasSelection: v.Selection.Len() > 0}
		if data {
			t.editable, t.readOnly = Editability(d)
			e := &d.Edits
			t.saving, t.review, t.changes = e.Saving, e.Review, e.Count()
			n := len(v.Result.Rows)
			if t.editable {
				n = e.Rows(n)
			}
			t.noRows = len(selectedRows(v, n)) == 0
		}
		return t
	}), func(t toolbar) {
		v := d.CurrentResult()
		r := v.Result
		e := &d.Edits
		if t.data && t.table {
			filter := "Filter rows"
			if t.filters > 0 {
				filter = fmt.Sprintf("Filter rows · %d", t.filters)
			}
			quietDatabaseButton(theme, "db-filter-toggle", filter, "Filter table rows", t.filterOn, false).OnClick(func() {
				d.FilterOpen = !d.FilterOpen
				if d.FilterOpen && len(d.FilterDrafts) == 0 {
					d.FilterDrafts = []database.Filter{{Op: database.OpEquals}}
				}
				rev.Bump()
			})
		}
		if t.data && t.editable {
			quietDatabaseButton(theme, "db-add-row", "Add row", "Add a row to this table", false, t.saving).OnClick(func() {
				row := e.AddRow(len(r.Rows))
				v.SelectedRow = row
				v.ClearSelection()
				BeginEdit(d, row, cursorColumn(v))
				rev.Bump()
			})
			quietDatabaseButton(theme, "db-delete-rows", "Delete", "Mark the selected rows for deletion (⌫)", false, t.noRows || t.saving).OnClick(func() {
				e.Delete(len(r.Rows), selectedRows(v, e.Rows(len(r.Rows))))
				rev.Bump()
			})
		} else if t.data && t.readOnly != "" {
			ui.Text(t.readOnly).Style(style.FontSize(11), style.TextColor(theme.TextMuted), style.SingleLine(true))
		}
		ui.Box().Style(style.Grow(1))
		if t.data && t.changes > 0 {
			label := fmt.Sprintf("%d changes", t.changes)
			if t.changes == 1 {
				label = "1 change"
			}
			ui.Text(label).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(theme.Accent), style.SingleLine(true))
			quietDatabaseButton(theme, "db-review-edits", "Review SQL", "Show the SQL a commit runs", t.review, false).OnClick(func() {
				e.Review = !e.Review
				rev.Bump()
			})
			quietDatabaseButton(theme, "db-discard-edits", "Discard", "Discard staged changes", false, t.saving).OnClick(func() {
				if opts.Discard != nil {
					opts.Discard()
				}
				rev.Bump()
			})
			commit := "Commit"
			if t.saving {
				commit = "Saving…"
			}
			ui.Button(commit).Key("db-commit-edits").Style(style.Background(theme.Accent), style.TextColor(theme.AccentText)).
				Tooltip("Write the changes in one transaction (⌘S)").Disabled(t.saving).OnClick(func() {
				if opts.Commit != nil {
					finishEdit(d)
					opts.Commit()
				}
				rev.Bump()
			})
		}
		quietDatabaseButton(theme, "db-table-actions", "More", "Table and result actions", false, false).PopoverMenuButton(func(m *ui.Menu) {
			v := d.CurrentResult()
			r := v.Result
			if d.ActiveResult == DataResult && d.Table != "" {
				m.Item("Open structure").OnClick(func() {
					if opts.OpenStructure != nil {
						opts.OpenStructure()
					}
					rev.Bump()
				})
				m.Item("Fit columns to loaded rows").Disabled(len(r.Columns) == 0).OnClick(func() {
					fitResultColumns(v)
				})
				m.Item("Copy table name").OnClick(func() {
					c.WriteClipboard(v.Source)
				})
				m.Item("Copy rows as INSERT").Disabled(len(r.Rows) == 0).OnClick(func() {
					CopyRowsAsSQL(d, c.WriteClipboard, false)
					rev.Bump()
				})
				m.Item("Copy rows as UPDATE").Disabled(len(r.Rows) == 0).OnClick(func() {
					CopyRowsAsSQL(d, c.WriteClipboard, true)
					rev.Bump()
				})
				m.Separator()
			}
			m.Item("View row details").Disabled(!d.HasSelectedRow()).OnClick(func() {
				d.ShowDetails = true
				if d.Compact {
					d.Region = DetailsRegion
				}
				rev.Bump()
			})
			if len(r.Columns) > 0 {
				for _, item := range []struct {
					label   string
					headers bool
				}{{"Copy selection", false}, {"Copy with headers", true}} {
					m.Item(item.label).Disabled(v.Selection.PeekLen() == 0).OnClick(func() {
						if selected := SelectedTSV(v, v.SelectedColumns(), item.headers); selected != "" {
							c.WriteClipboard(selected)
						}
					})
				}
				m.Item("Export loaded rows as CSV").OnClick(func() {
					if opts.Export != nil {
						opts.Export()
					}
					rev.Bump()
				})
			}
		})
	})
}

// resultsStatus is the row under the grid: the status, the row counts and
// the pages, made anew as they change.
func resultsStatus(theme *ui.Theme, d *State, opts ResultsOptions) {
	rev := d.Rev
	muted := style.TextColor(theme.TextMuted)
	type status struct {
		text, label, pages, page string
		quiet, loadMore, data    bool
		noKey, narrow            bool
		pageCount                int
		queryBusy, rowsBusy      bool
		busy                     bool
		first, last              bool
		pageSize                 int
	}
	pageInput := pane.Field(rev, func() string { return d.PageInput }, func(v string) { d.PageInput = v })
	ui.DynamicOn(pane.Live(rev, func() status {
		v := d.CurrentResult()
		r := v.Result
		data := d.ActiveResult == DataResult
		st := status{data: data, noKey: noUniqueKey(d), narrow: d.Narrow, queryBusy: d.QueryLoad.Busy, rowsBusy: d.RowsLoad.Busy,
			first: v.Offset == 0, last: r.NextOffset == 0, pageSize: d.PageSize}
		if v.Status != "" || d.Status != "" {
			st.text = v.Status
			if d.Status != "" {
				st.text = d.Status
			}
			if opts.HasSharedFailure {
				st.text = ""
			}
			st.busy = d.Loading() || d.SchemaLoad.Busy
			st.quiet = st.busy || strings.HasPrefix(st.text, "Exported ") || strings.HasPrefix(st.text, "Copied ") || strings.HasPrefix(st.text, "Pasted ") || st.text == "Query cancelled"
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
			st.label = label
		}
		st.loadMore = !data && v.Query != "" && r.Truncated && v.Limit < database.MaxRows
		if data {
			st.pageCount = pageCount(d)
			st.pages = FormatCount(int64(st.pageCount), d.CountExact)
			st.page = fmt.Sprint(v.Offset/max(1, d.PageSize) + 1)
		}
		return st
	}), func(st status) {
		v := d.CurrentResult()
		switch {
		case st.text != "":
			color := style.TextColor(theme.Danger)
			if st.quiet {
				color = muted
			}
			if st.busy {
				pane.Spinner(11)
			}
			ui.Text(st.text).Style(style.FontSize(11), color, style.Grow(1), style.SingleLine(true))
		case st.label != "":
			ui.Text(st.label).Style(style.FontSize(11), muted, style.Grow(1), style.SingleLine(true))
		default:
			ui.Box().Style(style.Grow(1))
		}
		if st.loadMore {
			ui.Button("Load more").Key("db-load-more").Disabled(st.queryBusy).
				Tooltip(fmt.Sprintf("Run the query again for up to %d rows", min(database.MaxRows, v.Limit+database.DefaultRows))).OnClick(func() {
				if opts.LoadMore != nil {
					opts.LoadMore()
				}
				rev.Bump()
			})
		}
		if !st.data {
			return
		}
		if st.noKey && !st.narrow {
			ui.Text("No unique key; pages may shift").Style(style.FontSize(11), muted).Tooltip("Rows without a primary key have no stable page order")
		}
		if d.PageSize <= 0 {
			d.PageSize = database.DefaultRows
		}
		if !st.narrow {
			ui.Text("Rows per page").Style(style.FontSize(11), muted)
		}
		pageSize := ui.NewSignal(fmt.Sprint(d.PageSize))
		ui.Select(pageSize, []string{"25", "50", "100", "250", "500"}).Key("db-page-size").Style(style.Width(72)).Label("Rows per page").OnChange(func() {
			size := d.PageSize
			fmt.Sscan(pageSize.Peek(), &size)
			d.Guard(func() {
				d.PageSize = size
				v.Offset = 0
				opts.LoadRows()
			})
			rev.Bump()
		})
		if pages := st.pageCount; pages > 1 {
			if !st.narrow {
				ui.Text("Page").Style(style.FontSize(11), muted)
			}
			page := ui.TextInput(pageInput).Placeholder(st.page)
			page.Key("db-page").Style(style.Width(56)).Label("Page number")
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
				rev.Bump()
			})
			ui.Text("of "+st.pages).Style(style.FontSize(11), muted, style.SingleLine(true))
		}
		ui.Button("Previous").Key("db-prev").Disabled(st.rowsBusy || st.first).OnClick(func() {
			d.Guard(func() {
				v.Offset = max(0, v.Offset-d.PageSize)
				opts.LoadRows()
			})
			rev.Bump()
		})
		ui.Button("Next").Key("db-next").Disabled(st.rowsBusy || st.last).OnClick(func() {
			next := v.Result.NextOffset
			d.Guard(func() {
				v.Offset = next
				opts.LoadRows()
			})
			rev.Bump()
		})
	})
}

// gridRows are the rows the grid shows, by index: the loaded rows and, on
// an editable table page, the rows added.
func gridRows(d *State, v *ResultView, data bool) []int {
	n := len(v.Result.Rows)
	if data {
		if editable, _ := Editability(d); editable {
			n = d.Edits.Rows(n)
		}
	}
	rows := make([]int, n)
	for i := range rows {
		rows[i] = i
	}
	return rows
}

// drawGrid draws the result table. On an editable table page, Enter or a
// double click edits the current cell, ⌫ marks rows for deletion, and ⌘Z
// undoes the last staged change.
func drawGrid(theme *ui.Theme, d *State, v *ResultView, data bool, opts ResultsOptions) {
	v.ready()
	c := ui.Current()
	rev := d.Rev
	r := v.Result
	edits := func() *Edits {
		if data {
			return &d.Edits
		}
		return &Edits{}
	}
	editable := func() bool {
		if !data {
			return false
		}
		ok, _ := Editability(d)
		return ok
	}
	cols := make([]ui.TableColumn, len(r.Columns)+1)
	cols[0] = ui.TableColumn{ID: "_row", Title: "#", Width: 46, Fixed: true, RowHeader: true}
	ids := make([]string, len(r.Columns))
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
		ids[i] = id
		cols[i+1] = ui.TableColumn{ID: id, Title: name, Width: 190, MinWidth: 90, Align: align, Sortable: data}
	}
	gridTheme := *theme
	// Compact rows show more of the data: the header is 8 spacings high
	// and every row of the body is gridRowHeight.
	gridTheme.Spacing = 3.5
	gridTheme.SurfaceHover = theme.Text.Alpha(0.08)
	if opts.PaneOpacity < 1 {
		gridTheme.Background = theme.Background.Alpha(0)
		gridTheme.InverseText = theme.Background
	}
	lead := pane.Field(rev, func() int { return v.SelectedRow }, func(row int) { v.SelectedRow = row })
	var grid *ui.TableElement[int, int]
	ui.Themed(&gridTheme).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
		rows := pane.Live(rev, func() []int { return gridRows(d, v, data) })
		grid = ui.Table(rows, func(row int) int { return row }, cols, func(row, col int) {
			loaded := len(v.Result.Rows)
			if col == 0 {
				ui.Text(pane.Live(rev, func() string {
					switch {
					case row >= loaded:
						return "+"
					case edits().Deleted[row]:
						return "−"
					}
					return fmt.Sprint(v.Offset + row + 1)
				})).Style(style.FontSize(11), style.SingleLine(true), pane.Attr(rev, func() style.Attr {
					switch {
					case row >= loaded:
						return style.TextColor(theme.Success)
					case edits().Deleted[row]:
						return style.TextColor(theme.Danger)
					}
					return style.TextColor(theme.TextMuted)
				}))
				return
			}
			col--
			cell := database.Cell{Row: row, Col: col}
			ui.Show(pane.Bool(rev, func() bool { e := edits(); return e.Active != nil && *e.Active == cell }), func() {
				e := &d.Edits
				draft := pane.Field(rev, func() string { return e.Draft }, func(t string) { e.Draft = t })
				in := ui.TextInputBase(draft)
				in.Key("db-cell-input").Style(style.FontSize(12), style.Grow(1), style.MinWidth(0)).Label("Edit " + v.Result.Columns[col])
				in.Focus()
				e.Focus = false
				in.OnShortcut(0, ui.KeyEscape, func() {
					e.Active, v.FocusGrid = nil, true
					rev.Bump()
				})
				in.OnSubmit(func() {
					finishEdit(d)
					e.justFinished = true
					rev.Bump()
				})
				in.OnFocus(func(focused bool) {
					if focused {
						e.wasFocused = true
					} else if e.wasFocused && e.Active != nil && *e.Active == cell {
						finishEdit(d) // the input lost focus
						rev.Bump()
					}
				})
			}, func() {
				value := pane.Live(rev, func() string { text, _ := Display(v.Result, edits(), row, col); return text })
				ui.Text(value).Style(style.FontSize(12), style.SingleLine(true), pane.Attr(rev, func() style.Attr {
					e := edits()
					loaded := len(v.Result.Rows)
					_, muted := Display(v.Result, e, row, col)
					_, staged := e.Staged(loaded, cell)
					deleted, added := e.Deleted[row], row >= loaded
					var attrs []style.Attr
					switch {
					case grid != nil && grid.CellSelected(row, col+1):
						attrs = append(attrs, style.TextColor(theme.AccentText))
					case deleted || muted:
						attrs = append(attrs, style.TextColor(theme.TextMuted))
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
						attrs = append(attrs, style.Background(color), style.Radius(3), style.Padding(0, 3))
					}
					return style.Of(attrs...)
				})).Tooltip(value)
			})
		}).SelectMany(v.Selection).Select(lead).CellSelect(v.Cells).Columns(v.Layout).RowHeight(gridRowHeight).
			RowLabel(func(row int) string {
				if loaded := len(v.Result.Rows); row >= loaded {
					return fmt.Sprintf("New row %d", row-loaded+1)
				}
				return fmt.Sprintf("Row %d", v.Offset+row+1)
			}).
			OnActivate(func(int) {
				e := edits()
				if e.justFinished {
					e.justFinished = false
					return
				}
				n := len(gridRows(d, v, data))
				switch {
				case editable() && e.Active == nil && v.SelectedRow >= 0 && v.SelectedRow < n:
					BeginEdit(d, v.SelectedRow, cursorColumn(v))
				case d.HasSelectedRow():
					v.FocusGrid = !d.Compact
					d.ShowDetails = true
					if d.Compact {
						d.Region = DetailsRegion
					}
				}
				rev.Bump()
			})
		if data {
			sort := pane.Field(rev, func() ui.SortOrder { return d.Sort }, func(o ui.SortOrder) { d.Sort = o })
			grid.Sort(sort)
		}
		grid.Style(style.Grow(1))
		grid.Rows.Key(fmt.Sprintf("db-grid-%d", d.ActiveResult))
		v.selectedColumns = grid.SelectedColumns
		grid.Rows.OnShortcut(ui.Cmd, ui.KeyC, func() {
			if selected := SelectedTSV(v, grid.SelectedColumns(), false); selected != "" {
				c.WriteClipboard(selected)
			}
		})
		if !data {
			return
		}
		e := &d.Edits
		remove := func() {
			if editable() && e.Active == nil && !e.Saving {
				e.Delete(len(v.Result.Rows), selectedRows(v, len(gridRows(d, v, data))))
				rev.Bump()
			}
		}
		grid.Rows.OnShortcut(0, ui.KeyBackspace, remove)
		grid.Rows.OnShortcut(0, ui.KeyDelete, remove)
		grid.Rows.OnShortcut(ui.Cmd, ui.KeyZ, func() {
			if editable() && e.Active == nil {
				e.Undo()
				rev.Bump()
			}
		})
		grid.Rows.OnShortcut(ui.Cmd, ui.KeyV, func() {
			if editable() && e.Active == nil && !e.Saving {
				PasteCells(d, c.Clipboard().Text())
				rev.Bump()
			}
		})
		grid.Rows.ContextMenu(func(m *ui.Menu) {
			if !editable() {
				return
			}
			loaded := len(v.Result.Rows)
			n := len(gridRows(d, v, data))
			row, col := v.SelectedRow, cursorColumn(v)
			valid := row >= 0 && row < n
			cell := database.Cell{Row: row, Col: col}
			canEdit := false
			if valid {
				canEdit, _ = CellEditable(v.Result, e, row, col)
			}
			name := ""
			if col < len(v.Result.Columns) {
				name = v.Result.Columns[col]
			}
			m.Item("Edit " + name).Disabled(!canEdit).OnClick(func() {
				BeginEdit(d, row, col)
				rev.Bump()
			})
			m.Item("Set to NULL").Disabled(!canEdit).OnClick(func() {
				e.Set(loaded, cell, database.CellValue{Null: true})
				rev.Bump()
			})
			_, staged := e.Staged(loaded, cell)
			if row >= loaded {
				m.Item("Use column default").Disabled(!valid || !staged).OnClick(func() {
					e.UseDefault(loaded, cell)
					rev.Bump()
				})
			} else {
				m.Item("Revert cell").Disabled(!valid || !staged || e.Deleted[row]).OnClick(func() {
					e.UseDefault(loaded, cell)
					rev.Bump()
				})
			}
			m.Separator()
			m.Item("Add row").Disabled(e.Saving).OnClick(func() {
				added := e.AddRow(loaded)
				v.SelectedRow = added
				BeginEdit(d, added, col)
				rev.Bump()
			})
			rows := selectedRows(v, n)
			m.Item("Delete rows").Disabled(len(rows) == 0 || e.Saving).OnClick(func() {
				e.Delete(loaded, rows)
				rev.Bump()
			})
			if valid && row < loaded && e.Deleted[row] {
				m.Item("Restore row").OnClick(func() {
					e.Restore(row)
					rev.Bump()
				})
			}
			m.Item("Undo").Disabled(len(e.history) == 0).OnClick(func() {
				e.Undo()
				rev.Bump()
			})
			m.Separator()
			m.Item("Copy selection").Disabled(v.Selection.PeekLen() == 0).OnClick(func() {
				if selected := SelectedTSV(v, grid.SelectedColumns(), false); selected != "" {
					c.WriteClipboard(selected)
				}
			})
			m.Item("Paste").Disabled(e.Saving).OnClick(func() {
				PasteCells(d, c.Clipboard().Text())
				rev.Bump()
			})
			m.Submenu("Copy Rows As", func(sub *ui.Menu) {
				sub.Item("INSERT").OnClick(func() {
					CopyRowsAsSQL(d, c.WriteClipboard, false)
					rev.Bump()
				})
				sub.Item("UPDATE").OnClick(func() {
					CopyRowsAsSQL(d, c.WriteClipboard, true)
					rev.Bump()
				})
			})
		})
	})
	// The grid takes the focus when asked to.
	ui.Watch(pane.Live(rev, func() bool { return v.FocusGrid && edits().Active == nil }), func(want, _ bool) {
		if want && grid != nil {
			grid.Rows.Focus()
			v.FocusGrid = false
		}
	})
	// An edit whose row went away is finished.
	ui.Watch(pane.Live(rev, func() bool {
		e := edits()
		return e.Active != nil && e.Active.Row >= len(gridRows(d, v, data))
	}), func(gone, _ bool) {
		if gone {
			finishEdit(d)
			rev.Bump()
		}
	})
	// A sort the user chose loads the first page sorted so, unless staged
	// edits would be lost.
	if data {
		ui.Watch(pane.Live(rev, func() ui.SortOrder {
			if d.RowsLoad.Busy {
				return d.LoadedSort
			}
			return d.Sort
		}), func(wanted, _ ui.SortOrder) {
			if wanted == d.LoadedSort {
				return
			}
			if d.Edits.Count() > 0 {
				d.Sort = d.LoadedSort
			}
			d.Guard(func() {
				d.Sort, d.LoadedSort = wanted, wanted
				v.Offset = 0
				opts.LoadRows()
			})
			rev.Bump()
		})
	}
	_ = ids
}

func Inspector(theme *ui.Theme, opts InspectorOptions) {
	c := ui.Current()
	d := opts.State
	rev := d.Rev
	muted := style.TextColor(theme.TextMuted)
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 0, 1)).Children(func() {
		ui.Row().Style(style.Height(38), style.Padding(8, 14), style.Align(style.Center)).Children(func() {
			ui.Text("Details").Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1))
			ui.Show(pane.Bool(rev, func() bool { return d.Compact }), func() {
				opts.IconButton("db-details-back", opts.BackIcon, "Back to results", false, func() { d.Region = ResultsRegion; rev.Bump() })
			})
		})
		// The fields, made anew as the row or the field edited changes.
		type fields struct {
			row, editing int
			result       *ResultView
			has          bool
		}
		ui.DynamicOn(pane.Live(rev, func() fields {
			v := d.CurrentResult()
			return fields{row: v.SelectedRow, editing: d.InspectorField, result: v, has: d.HasSelectedRow()}
		}), func(k fields) {
			if !k.has {
				ui.Text("Select a row to inspect its fields.").Style(style.Padding(12), muted)
				return
			}
			v := k.result
			data := d.ActiveResult == DataResult
			editable := false
			if data {
				editable, _ = Editability(d)
			}
			e := &d.Edits
			if !data {
				e = &Edits{}
			}
			row := k.row
			loaded := len(v.Result.Rows)
			ui.ScrollView().Style(style.Grow(1)).Children(func() {
				for i, name := range v.Result.Columns {
					cell := database.Cell{Row: row, Col: i}
					value := pane.Live(rev, func() string { text, _ := Display(v.Result, e, row, i); return text })
					canEdit := false
					if editable && opts.EditIcon != nil {
						canEdit, _ = CellEditable(v.Result, e, row, i)
					}
					field := ui.Column().Key(fmt.Sprintf("db-field-%d", i)).Style(style.Padding(8, 12), style.Gap(3), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0),
						pane.When(rev, func() bool { _, staged := e.Staged(loaded, cell); return staged }, style.Background(theme.Accent.Alpha(0.08))))
					field.Children(func() {
						ui.Row().Style(style.Align(style.Center)).Children(func() {
							ui.Text(name).Style(style.FontSize(10), muted, style.Grow(1))
							if canEdit && k.editing != i {
								opts.IconButton(fmt.Sprintf("db-edit-field-%d", i), opts.EditIcon, "Edit "+name, false, func() {
									text, muted := Display(v.Result, e, row, i)
									if muted {
										text = ""
									}
									d.InspectorField, d.InspectorDraft = i, text
									rev.Bump()
								})
							}
							opts.IconButton(fmt.Sprintf("db-copy-field-%d", i), opts.CopyIcon, "Copy "+name, false, func() {
								c.WriteClipboard(value())
							})
						})
						if k.editing != i || !canEdit {
							ui.Text(value).Style(style.FontSize(12)).Tooltip(value).Selectable()
							return
						}
						draft := pane.Field(rev, func() string { return d.InspectorDraft }, func(t string) { d.InspectorDraft = t })
						ui.TextArea(draft).Key(fmt.Sprintf("db-field-input-%d", i)).Style(style.FontSize(12), style.MinHeight(60), style.Width(style.Fill)).Label("New value for " + name)
						ui.Row().Style(style.Gap(6), style.Justify(style.End)).Children(func() {
							ui.Button("Cancel").Key(fmt.Sprintf("db-field-cancel-%d", i)).OnClick(func() {
								d.InspectorField = -1
								rev.Bump()
							})
							ui.Button("Set NULL").Key(fmt.Sprintf("db-field-null-%d", i)).OnClick(func() {
								e.Set(loaded, cell, database.CellValue{Null: true})
								d.InspectorField = -1
								rev.Bump()
							})
							ui.Button("Apply").Key(fmt.Sprintf("db-field-apply-%d", i)).Style(style.Background(theme.Accent), style.TextColor(theme.AccentText)).OnClick(func() {
								e.Set(loaded, cell, database.CellValue{Text: d.InspectorDraft})
								d.InspectorField = -1
								rev.Bump()
							})
						})
					})
				}
			})
		})
	})
}

// filterBar edits the conditions rows must meet: a column, an operator,
// and, unless the operator is a NULL test, a value. Apply reloads the
// first page.
func filterBar(theme *ui.Theme, d *State, opts ResultsOptions) {
	rev := d.Rev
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
		rev.Bump()
	}
	// The conditions, made anew as conditions come and go or need a value
	// or not; what is typed in them stays.
	type shape struct {
		table, ops      string
		narrow, filters bool
	}
	ui.DynamicOn(pane.Live(rev, func() shape {
		ops := make([]byte, len(d.FilterDrafts))
		for i, f := range d.FilterDrafts {
			ops[i] = '0'
			if database.NeedsValue(f.Op) {
				ops[i] = '1'
			}
		}
		return shape{table: d.Schema + "." + d.Table, ops: string(ops), narrow: d.Narrow, filters: len(d.Filter.Filters) > 0}
	}), func(k shape) {
		object, ok := FindObject(d.Tables, d.Schema, d.Table)
		if !ok {
			return
		}
		columns := []string{"Choose column"}
		for _, column := range object.Columns {
			columns = append(columns, column.Name)
		}
		ui.Column().Style(style.Gap(4), style.Padding(4, 14), style.BorderColor(theme.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			for i := range k.ops {
				ui.Row().Key(fmt.Sprintf("db-filter-%d", i)).Style(style.Height(32), style.Gap(8), style.Align(style.Center)).Children(func() {
					draft := func() *database.Filter {
						if i < len(d.FilterDrafts) {
							return &d.FilterDrafts[i]
						}
						return &database.Filter{}
					}
					column := pane.Field(rev, func() string {
						if c := draft().Column; c != "" {
							return c
						}
						return columns[0]
					}, func(c string) {
						if c == columns[0] {
							c = ""
						}
						draft().Column = c
					})
					ui.Select(column, columns).Key("column").Style(style.Width(map[bool]float32{true: 130, false: 180}[k.narrow])).Label("Filter column")
					op := pane.Field(rev, func() string {
						for _, op := range database.FilterOps {
							if op.Op == draft().Op {
								return op.Label
							}
						}
						return labels[0]
					}, func(label string) {
						for _, op := range database.FilterOps {
							if op.Label == label {
								draft().Op = op.Op
							}
						}
					})
					ui.Select(op, labels).Key("op").Style(style.Width(map[bool]float32{true: 100, false: 120}[k.narrow])).Label("Filter operator")
					if k.ops[i] == '1' {
						placeholder := "Value"
						if draft().Op == database.OpIn {
							placeholder = "a, b, c"
						}
						value := pane.Field(rev, func() string { return draft().Value }, func(t string) { draft().Value = t })
						in := ui.TextInput(value).Placeholder(placeholder)
						in.Key("value").Style(style.Grow(1), style.MinWidth(80)).Label("Filter value")
						in.OnSubmit(func() {
							if validFilters(d.FilterDrafts) {
								apply(append([]database.Filter(nil), d.FilterDrafts...))
							}
						})
					} else {
						ui.Box().Style(style.Grow(1))
					}
					quietDatabaseButton(theme, "remove", "×", "Remove condition", false, false).OnClick(func() {
						if i < len(d.FilterDrafts) {
							d.FilterDrafts = append(d.FilterDrafts[:i], d.FilterDrafts[i+1:]...)
						}
						rev.Bump()
					})
				})
			}
			ui.Row().Style(style.Height(32), style.Gap(8), style.Align(style.Center)).Children(func() {
				quietDatabaseButton(theme, "db-filter-add", "+ Condition", "Add a condition rows must also meet", false, false).OnClick(func() {
					d.FilterDrafts = append(d.FilterDrafts, database.Filter{Op: database.OpEquals})
					rev.Bump()
				})
				ui.Box().Style(style.Grow(1))
				if k.filters {
					quietDatabaseButton(theme, "db-filter-clear", "Clear", "Remove every filter", false, false).Disabled(pane.Bool(rev, func() bool { return d.RowsLoad.Busy })).OnClick(func() {
						d.FilterDrafts = []database.Filter{{Op: database.OpEquals}}
						apply(nil)
					})
				}
				ui.Button("Apply").Key("db-filter-apply").Disabled(pane.Bool(rev, func() bool { return d.RowsLoad.Busy || !validFilters(d.FilterDrafts) })).OnClick(func() {
					apply(append([]database.Filter(nil), d.FilterDrafts...))
				})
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
