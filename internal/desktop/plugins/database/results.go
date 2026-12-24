package database

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	database "larik/internal/desktop/plugins/database/data"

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

func quietDatabaseButton(c *ui.Context, theme *ui.Theme, id, label, tip string, active, disabled bool) ui.Element {
	b := ui.ButtonBase(c.Key(id)).Height(28).Padding(0, 8).Radius(6).Role(ui.RoleButton).
		Label(tip).Tooltip(tip).Disabled(disabled)
	if !disabled {
		b.Cursor(ui.CursorPointer)
		if active {
			b.Background(theme.Accent.Alpha(0.14))
		} else if b.Hovered() {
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
		ui.Text(c, label).FontSize(12).TextColor(color).SingleLine()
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

func Results(c *ui.Context, theme *ui.Theme, opts ResultsOptions) {
	d := opts.State
	v := d.CurrentResult()
	r := v.Result
	ui.Column(c).Grow(1).MinHeight(100).Children(func() {
		ui.Row(c).Height(35).Gap(5).Padding(4, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
			if ui.Tabs(c.Key("db-result-tabs"), &d.ActiveResult, "Table data", "Query results").Label("Database results").Changed() && d.ActiveResult == QueryResult {
				d.EditorCollapsed = false
			}
			if v.Source != "" {
				label := "Table: " + v.Source
				if d.ActiveResult == QueryResult {
					label = v.Source
				}
				ui.Text(c, label).FontSize(12).Bold().Grow(1).SingleLine().Tooltip(label)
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
		ui.Row(c).Height(34).Gap(8).Padding(2, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
			if data && d.Table != "" {
				filter := "Filter rows"
				if d.Filter.FilterColumn != "" {
					filter = "Filter rows · 1"
				}
				if quietDatabaseButton(c, theme, "db-filter-toggle", filter, "Filter table rows", d.FilterOpen || d.Filter.FilterColumn != "", false).Clicked() {
					d.FilterOpen = !d.FilterOpen
				}
			}
			if data && editable {
				if quietDatabaseButton(c, theme, "db-add-row", "Add row", "Add a row to this table", false, e.Saving).Clicked() {
					row := e.AddRow(len(r.Rows))
					v.SelectedRow = row
					v.Selection.Clear()
					BeginEdit(d, row, cursorColumn(v))
				}
				rows := selectedRows(v, n)
				if quietDatabaseButton(c, theme, "db-delete-rows", "Delete", "Mark the selected rows for deletion (⌫)", false, len(rows) == 0 || e.Saving).Clicked() {
					e.Delete(len(r.Rows), rows)
				}
			} else if data && readOnlyReason != "" {
				ui.Text(c, readOnlyReason).FontSize(11).TextColor(theme.TextMuted).SingleLine()
			}
			ui.Box(c).Grow(1)
			if data && e.Count() > 0 {
				count := e.Count()
				label := fmt.Sprintf("%d changes", count)
				if count == 1 {
					label = "1 change"
				}
				ui.Text(c, label).FontSize(11).Bold().TextColor(theme.Accent).SingleLine()
				if quietDatabaseButton(c, theme, "db-review-edits", "Review SQL", "Show the SQL a commit runs", e.Review, false).Clicked() {
					e.Review = !e.Review
				}
				if quietDatabaseButton(c, theme, "db-discard-edits", "Discard", "Discard staged changes", false, e.Saving).Clicked() && opts.Discard != nil {
					opts.Discard()
				}
				commit := "Commit"
				if e.Saving {
					commit = "Saving…"
				}
				if ui.Button(c.Key("db-commit-edits"), commit).Background(theme.Accent).TextColor(theme.AccentText).
					Tooltip("Write the changes in one transaction (⌘S)").Disabled(e.Saving).Clicked() && opts.Commit != nil {
					finishEdit(d)
					opts.Commit()
				}
			}
			quietDatabaseButton(c, theme, "db-table-actions", "More", "Table and result actions", false, false).PopoverMenuButton(func(m *ui.Menu) {
				if data && d.Table != "" {
					if m.Item("Open structure").Chosen() && opts.OpenStructure != nil {
						opts.OpenStructure()
					}
					if m.Item("Fit columns to loaded rows").Disabled(len(r.Columns) == 0).Chosen() {
						fitResultColumns(v)
					}
					if m.Item("Copy table name").Chosen() {
						c.Services().WriteClipboard(v.Source)
					}
					m.Separator()
				}
				if m.Item("View row details").Disabled(!d.HasSelectedRow()).Chosen() {
					d.ShowDetails = true
					if d.Compact {
						d.Region = DetailsRegion
					}
				}
				if len(r.Columns) > 0 {
					for _, item := range []struct {
						label   string
						headers bool
					}{{"Copy selection", false}, {"Copy with headers", true}} {
						if m.Item(item.label).Disabled(v.Selection.Len() == 0).Chosen() {
							if selected := SelectedTSV(v, item.headers); selected != "" {
								c.Services().WriteClipboard(selected)
							}
						}
					}
					if m.Item("Export loaded rows as CSV").Chosen() && opts.Export != nil {
						opts.Export()
					}
				}
			})
		})
		if d.Pending != nil {
			ui.Row(c).Gap(8).Padding(6, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Background(theme.Danger.Alpha(0.06)).Children(func() {
				ui.Text(c, fmt.Sprintf("%d uncommitted table changes would be lost.", d.Edits.Count())).FontSize(12).Grow(1)
				if ui.Button(c.Key("db-pending-keep"), "Keep editing").Clicked() {
					d.Pending = nil
				}
				if ui.Button(c.Key("db-pending-discard"), "Discard changes").TextColor(theme.Danger).Clicked() {
					action := d.Pending
					d.Pending, d.Edits = nil, Edits{}
					action()
				}
			})
		}
		if data && e.Error != "" {
			ui.Text(c, e.Error).FontSize(12).TextColor(theme.Danger).Padding(6, 14)
		}
		if data && e.Review && e.Count() > 0 && opts.Preview != nil {
			preview, err := opts.Preview()
			if err != nil {
				preview = err.Error()
			}
			ui.Column(c).MaxHeight(180).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
				ui.Scroll(c).Grow(1).Children(func() {
					ui.Text(c, preview).FontSize(11).Font("monospace").Selectable().Padding(8, 14)
				})
			})
		}
		if data && d.FilterOpen {
			object, ok := FindObject(d.Tables, d.Schema, d.Table)
			if ok {
				columns := []string{"Choose column"}
				for _, column := range object.Columns {
					columns = append(columns, column.Name)
				}
				if d.FilterColumn == "" {
					d.FilterColumn = columns[0]
				}
				selectors := func() {
					ui.Select(c.Key("db-filter-column"), &d.FilterColumn, columns).Width(180).Label("Filter column")
					operator := "Equals"
					if d.FilterNull {
						operator = "Is null"
					}
					if ui.Select(c.Key("db-filter-operator"), &operator, []string{"Equals", "Is null"}).Width(105).Label("Filter operator").Changed() {
						d.FilterNull = operator == "Is null"
					}
				}
				apply := func() {
					if !d.FilterNull {
						ui.TextInput(c.Key("db-filter-value"), &d.FilterValue).Grow(1).MinWidth(90).Placeholder("Value").Label("Filter value")
					}
					if ui.Button(c.Key("db-filter-apply"), "Apply").Disabled(d.RowsLoad.Busy || d.FilterColumn == "" || d.FilterColumn == columns[0]).Clicked() {
						filter := database.RowOptions{FilterColumn: d.FilterColumn, FilterValue: d.FilterValue, FilterNull: d.FilterNull}
						d.Guard(func() {
							d.Filter = filter
							v.Offset = 0
							opts.LoadRows()
						})
					}
					if d.Filter.FilterColumn != "" && quietDatabaseButton(c, theme, "db-filter-clear", "Clear", "Clear table filter", false, d.RowsLoad.Busy).Clicked() {
						d.Guard(func() {
							d.Filter = database.RowOptions{}
							v.Offset = 0
							opts.LoadRows()
						})
					}
				}
				if d.Narrow {
					ui.Column(c).Gap(4).Padding(4, 14).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
						ui.Row(c).Height(32).Gap(8).AlignItems(ui.Center).Children(selectors)
						ui.Row(c).Height(32).Gap(8).AlignItems(ui.Center).Children(apply)
					})
				} else {
					ui.Row(c).Height(40).Gap(8).Padding(4, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
						selectors()
						apply()
					})
				}
			}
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
			ui.Text(c, message).Grow(1).Padding(16).TextColor(muted)
		} else {
			drawGrid(c, theme, d, v, e, n, data, editable, opts)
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
			ui.Text(c, "No unique key; pages may shift").FontSize(11).TextColor(theme.TextMuted).Padding(4, 14)
		}
		ui.Row(c).Height(32).Gap(8).Padding(4, 14).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(theme.Border).Children(func() {
			hasSharedFailure := opts.HasSharedFailure
			if v.Status != "" || d.Status != "" {
				status := v.Status
				if d.Status != "" {
					status = d.Status
				}
				if !hasSharedFailure {
					color := theme.Danger
					if d.Loading() || d.SchemaLoad.Busy || strings.HasPrefix(status, "Exported ") || strings.HasPrefix(status, "Copied ") || status == "Query cancelled" {
						color = theme.TextMuted
					}
					ui.Text(c, status).FontSize(11).TextColor(color).Grow(1).SingleLine()
				}
			} else {
				label := fmt.Sprintf("%d rows · %s", len(r.Rows), Timing(v.Elapsed))
				if data && len(r.Rows) > 0 {
					label = fmt.Sprintf("Rows %d–%d · %s", v.Offset+1, v.Offset+len(r.Rows), Timing(v.Elapsed))
				}
				if r.Truncated {
					if data && r.NextOffset > 0 {
						label += " · More rows available"
					} else {
						label += " · Truncated at row or 1 MiB limit"
					}
				}
				if r.ValuesTruncated {
					label += " · Some values shortened"
				}
				if v.Notice != "" && (data || len(r.Columns) > 0) {
					label = v.Notice + " · " + label
				}
				ui.Text(c, label).FontSize(11).TextColor(theme.TextMuted).Grow(1).SingleLine()
			}
			if !data && v.Query != "" && r.Truncated && v.Limit < database.MaxRows {
				if ui.Button(c.Key("db-load-more"), "Load more").Disabled(d.QueryLoad.Busy).Tooltip(fmt.Sprintf("Run the query again for up to %d rows", min(database.MaxRows, v.Limit+database.DefaultRows))).Clicked() && opts.LoadMore != nil {
					opts.LoadMore()
				}
			}
			if data {
				if noUniqueKey && !d.Narrow {
					ui.Text(c, "No unique key; pages may shift").FontSize(11).TextColor(theme.TextMuted).Tooltip("Rows without a primary key have no stable page order")
				}
				if d.PageSize <= 0 {
					d.PageSize = database.DefaultRows
				}
				pageSize := fmt.Sprint(d.PageSize)
				if !d.Narrow {
					ui.Text(c, "Rows per page").FontSize(11).TextColor(theme.TextMuted)
				}
				if ui.Select(c.Key("db-page-size"), &pageSize, []string{"25", "50", "100", "250", "500"}).Width(72).Label("Rows per page").Changed() {
					size := d.PageSize
					fmt.Sscan(pageSize, &size)
					d.Guard(func() {
						d.PageSize = size
						v.Offset = 0
						opts.LoadRows()
					})
				}
				if ui.Button(c.Key("db-prev"), "Previous").Disabled(d.RowsLoad.Busy || v.Offset == 0).Clicked() {
					d.Guard(func() {
						v.Offset = max(0, v.Offset-d.PageSize)
						opts.LoadRows()
					})
				}
				if ui.Button(c.Key("db-next"), "Next").Disabled(d.RowsLoad.Busy || r.NextOffset == 0).Clicked() {
					next := r.NextOffset
					d.Guard(func() {
						v.Offset = next
						opts.LoadRows()
					})
				}
			}
		})
	})
}

// drawGrid draws the result table. On an editable table page, Enter or a
// double click edits the current cell, ⌫ marks rows for deletion, and ⌘Z
// undoes the last staged change.
func drawGrid(c *ui.Context, theme *ui.Theme, d *State, v *ResultView, e *Edits, n int, data, editable bool, opts ResultsOptions) {
	r := v.Result
	loaded := len(r.Rows)
	cols := make([]ui.TableColumn, len(r.Columns)+1)
	cols[0] = ui.TableColumn{ID: "_row", Title: "#", Width: 46, Fixed: true, RowHeader: true}
	for i, name := range r.Columns {
		align := ui.Start
		for _, row := range r.Rows {
			if i >= len(row) || row[i] == nil {
				continue
			}
			switch row[i].(type) {
			case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
				align = ui.End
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
	gridTheme.Spacing = 5
	gridTheme.SurfaceHover = theme.Text.Alpha(0.08)
	if opts.PaneOpacity < 1 {
		gridTheme.Background = theme.Background.Alpha(0)
		gridTheme.InverseText = theme.Background
	}
	editing := false
	ui.Themed(c, &gridTheme).Grow(1).MinWidth(0).Children(func() {
		grid := ui.Table(c.Key(fmt.Sprintf("db-grid-%d", d.ActiveResult)), &v.Grid, cols, n, func(row, col int) {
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
				ui.Text(c, label).FontSize(11).TextColor(color).SingleLine()
				return
			}
			col--
			cell := database.Cell{Row: row, Col: col}
			if e.Active != nil && *e.Active == cell {
				editing = true
				in := ui.TextInputBase(c.Key("db-cell-input"), &e.Draft).FontSize(12).Grow(1).MinWidth(0).Label("Edit " + r.Columns[col])
				if e.Focus {
					in.Focus()
					e.Focus = false
				}
				in.OnShortcut(0, ui.KeyEscape, func() { e.Active, v.FocusGrid = nil, true })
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
			text := ui.Text(c, value).FontSize(12).SingleLine().Tooltip(value)
			switch {
			case v.Grid.CellSelected(row, col+1):
				text.TextColor(theme.AccentText)
			case deleted || muted:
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
				text.Background(color).Radius(3).Padding(0, 3)
			}
		}).Grow(1)
		grid.OnShortcut(ui.Cmd, ui.KeyC, func() {
			if selected := SelectedTSV(v, false); selected != "" {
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
				if m.Item("Edit " + name).Disabled(!canEdit).Chosen() {
					BeginEdit(d, row, col)
				}
				if m.Item("Set to NULL").Disabled(!canEdit).Chosen() {
					e.Set(loaded, cell, database.CellValue{Null: true})
				}
				_, staged := e.Staged(loaded, cell)
				if row >= loaded {
					if m.Item("Use column default").Disabled(!valid || !staged).Chosen() {
						e.UseDefault(loaded, cell)
					}
				} else if m.Item("Revert cell").Disabled(!valid || !staged || e.Deleted[row]).Chosen() {
					e.UseDefault(loaded, cell)
				}
				m.Separator()
				if m.Item("Add row").Disabled(e.Saving).Chosen() {
					added := e.AddRow(loaded)
					v.SelectedRow = added
					BeginEdit(d, added, col)
				}
				rows := selectedRows(v, n)
				if m.Item("Delete rows").Disabled(len(rows) == 0 || e.Saving).Chosen() {
					e.Delete(loaded, rows)
				}
				if valid && row < loaded && e.Deleted[row] && m.Item("Restore row").Chosen() {
					e.Restore(row)
				}
				if m.Item("Undo").Disabled(len(e.history) == 0).Chosen() {
					e.Undo()
				}
				m.Separator()
				if m.Item("Copy selection").Disabled(v.Selection.Len() == 0).Chosen() {
					if selected := SelectedTSV(v, false); selected != "" {
						c.Services().WriteClipboard(selected)
					}
				}
			})
		}
		if v.FocusGrid && !editing && v.Grid.Focus(c) {
			v.FocusGrid = false
		}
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

func Inspector(c *ui.Context, theme *ui.Theme, opts InspectorOptions) {
	d := opts.State
	v := d.CurrentResult()
	ui.Column(c).Grow(1).MinWidth(0).BorderWidth(0, 0, 0, 1).BorderColor(theme.Border).Children(func() {
		ui.Row(c).Height(38).Padding(8, 14).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Details").FontSize(12).Bold().Grow(1)
			if d.Compact {
				opts.IconButton("db-details-back", opts.BackIcon, "Back to results", false, func() { d.Region = ResultsRegion })
			}
		})
		if !d.HasSelectedRow() {
			ui.Text(c, "Select a row to inspect its fields.").Padding(12).TextColor(theme.TextMuted)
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
		ui.Scroll(c).Grow(1).Children(func() {
			for i, name := range v.Result.Columns {
				value, _ := Display(v.Result, e, row, i)
				cell := database.Cell{Row: row, Col: i}
				_, staged := e.Staged(loaded, cell)
				canEdit := false
				if editable && opts.EditIcon != nil {
					canEdit, _ = CellEditable(v.Result, e, row, i)
				}
				field := ui.Column(c.Key(fmt.Sprintf("db-field-%d", i))).Padding(8, 12).Gap(3).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border)
				if staged {
					field.Background(theme.Accent.Alpha(0.08))
				}
				field.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, name).FontSize(10).TextColor(theme.TextMuted).Grow(1)
						if canEdit && d.InspectorField != i {
							opts.IconButton(fmt.Sprintf("db-edit-field-%d", i), opts.EditIcon, "Edit "+name, false, func() {
								text, muted := Display(v.Result, e, row, i)
								if muted {
									text = ""
								}
								d.InspectorField, d.InspectorDraft = i, text
							})
						}
						opts.IconButton(fmt.Sprintf("db-copy-field-%d", i), opts.CopyIcon, "Copy "+name, false, func() { c.Services().WriteClipboard(value) })
					})
					if d.InspectorField != i || !canEdit {
						ui.Text(c, value).FontSize(12).Tooltip(value).Selectable()
						return
					}
					ui.TextArea(c.Key(fmt.Sprintf("db-field-input-%d", i)), &d.InspectorDraft).FontSize(12).MinHeight(60).FillWidth().Label("New value for " + name)
					ui.Row(c).Gap(6).Justify(ui.End).Children(func() {
						if ui.Button(c.Key(fmt.Sprintf("db-field-cancel-%d", i)), "Cancel").Clicked() {
							d.InspectorField = -1
						}
						if ui.Button(c.Key(fmt.Sprintf("db-field-null-%d", i)), "Set NULL").Clicked() {
							e.Set(loaded, cell, database.CellValue{Null: true})
							d.InspectorField = -1
						}
						if ui.Button(c.Key(fmt.Sprintf("db-field-apply-%d", i)), "Apply").Background(theme.Accent).TextColor(theme.AccentText).Clicked() {
							e.Set(loaded, cell, database.CellValue{Text: d.InspectorDraft})
							d.InspectorField = -1
						}
					})
				})
			}
		})
	})
}
