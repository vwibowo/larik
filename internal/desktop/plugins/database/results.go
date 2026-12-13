package database

import (
	"fmt"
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
	OpenStructure    func()
}

type InspectorOptions struct {
	State              *State
	BackIcon, CopyIcon *ui.SVG
	IconButton         IconButton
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
				chars = max(chars, utf8.RuneCountInString(fmt.Sprint(row[i])))
			}
		}
		v.Grid.Columns.Widths[name] = float32(max(90, min(360, chars*7+28)))
	}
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
		ui.Row(c).Height(34).Gap(8).Padding(2, 14).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
			if d.ActiveResult == DataResult && d.Table != "" {
				filter := "Filter rows"
				if d.Filter.FilterColumn != "" {
					filter = "Filter rows · 1"
				}
				if quietDatabaseButton(c, theme, "db-filter-toggle", filter, "Filter table rows", d.FilterOpen || d.Filter.FilterColumn != "", false).Clicked() {
					d.FilterOpen = !d.FilterOpen
				}
			}
			ui.Box(c).Grow(1)
			quietDatabaseButton(c, theme, "db-table-actions", "More", "Table and result actions", false, false).PopoverMenuButton(func(m *ui.Menu) {
				if d.ActiveResult == DataResult && d.Table != "" {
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
		if d.ActiveResult == DataResult && d.FilterOpen {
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
					if ui.Button(c.Key("db-filter-apply"), "Apply").Disabled(d.Loading || d.FilterColumn == "" || d.FilterColumn == columns[0]).Clicked() {
						d.Filter = database.RowOptions{FilterColumn: d.FilterColumn, FilterValue: d.FilterValue, FilterNull: d.FilterNull}
						v.Offset = 0
						opts.LoadRows()
					}
					if d.Filter.FilterColumn != "" && quietDatabaseButton(c, theme, "db-filter-clear", "Clear", "Clear table filter", false, d.Loading).Clicked() {
						d.Filter = database.RowOptions{}
						v.Offset = 0
						opts.LoadRows()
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
			switch d.ActiveResult {
			case QueryResult:
				message = "Run a read-only SQL query to see its results."
			}
			ui.Text(c, message).Grow(1).Padding(16).TextColor(theme.TextMuted)
		} else {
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
				if d.ActiveResult == DataResult {
					id = name
				}
				cols[i+1] = ui.TableColumn{ID: id, Title: name, Width: 190, MinWidth: 90, Align: align, Sortable: d.ActiveResult == DataResult}
			}
			v.Grid.Selected = &v.SelectedRow
			v.Grid.Selection = &v.Selection
			v.Grid.CellSelect = true
			if d.ActiveResult == DataResult {
				v.Grid.Sort = &d.Sort
			} else {
				v.Grid.Sort = nil
			}
			v.Grid.Label = func(row int) string { return fmt.Sprintf("Row %d", v.Offset+row+1) }
			gridTheme := *theme
			gridTheme.Spacing = 5
			gridTheme.SurfaceHover = theme.Text.Alpha(0.08)
			if opts.PaneOpacity < 1 {
				gridTheme.Background = theme.Background.Alpha(0)
				gridTheme.InverseText = theme.Background
			}
			ui.Themed(c, &gridTheme).Grow(1).MinWidth(0).Children(func() {
				grid := ui.Table(c.Key(fmt.Sprintf("db-grid-%d", d.ActiveResult)), &v.Grid, cols, len(r.Rows), func(row, col int) {
					if col == 0 {
						ui.Text(c, fmt.Sprint(v.Offset+row+1)).FontSize(11).TextColor(theme.TextMuted).SingleLine()
						return
					}
					col--
					value := "NULL"
					muted := true
					if col < len(r.Rows[row]) && r.Rows[row][col] != nil {
						value, muted = fmt.Sprint(r.Rows[row][col]), false
					}
					cell := ui.Text(c, value).FontSize(12).SingleLine().Tooltip(value)
					if v.Grid.CellSelected(row, col+1) {
						cell.TextColor(theme.AccentText)
					} else if muted {
						cell.TextColor(theme.TextMuted)
					}
				}).Grow(1)
				grid.OnShortcut(ui.Cmd, ui.KeyC, func() {
					if selected := SelectedTSV(v, false); selected != "" {
						c.Services().WriteClipboard(selected)
					}
				})
				if v.FocusGrid && v.Grid.Focus(c) {
					v.FocusGrid = false
				}
				if grid.Submitted() && d.HasSelectedRow() {
					v.FocusGrid = !d.Compact
					d.ShowDetails = true
					if d.Compact {
						d.Region = DetailsRegion
					}
				}
				if d.ActiveResult == DataResult && d.Sort != d.LoadedSort && !d.Loading {
					d.LoadedSort = d.Sort
					v.Offset = 0
					opts.LoadRows()
				}
			})
		}
		noUniqueKey := false
		if d.ActiveResult == DataResult {
			if object, ok := FindObject(d.Tables, d.Schema, d.Table); ok {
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
					if d.Loading || strings.HasPrefix(status, "Exported ") {
						color = theme.TextMuted
					}
					ui.Text(c, status).FontSize(11).TextColor(color).Grow(1).SingleLine()
				}
			} else {
				label := fmt.Sprintf("%d rows · %s", len(r.Rows), Timing(v.Elapsed))
				if d.ActiveResult == DataResult && len(r.Rows) > 0 {
					label = fmt.Sprintf("Rows %d–%d · %s", v.Offset+1, v.Offset+len(r.Rows), Timing(v.Elapsed))
				}
				if r.Truncated {
					if d.ActiveResult == DataResult && r.NextOffset > 0 {
						label += " · More rows available"
					} else {
						label += " · Truncated at row or 1 MiB limit"
					}
				}
				if r.ValuesTruncated {
					label += " · Some values shortened"
				}
				ui.Text(c, label).FontSize(11).TextColor(theme.TextMuted).Grow(1).SingleLine()
			}
			if d.ActiveResult == DataResult {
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
					fmt.Sscan(pageSize, &d.PageSize)
					v.Offset = 0
					opts.LoadRows()
				}
				if ui.Button(c.Key("db-prev"), "Previous").Disabled(d.Loading || v.Offset == 0).Clicked() {
					v.Offset = max(0, v.Offset-d.PageSize)
					opts.LoadRows()
				}
				if ui.Button(c.Key("db-next"), "Next").Disabled(d.Loading || r.NextOffset == 0).Clicked() {
					v.Offset = r.NextOffset
					opts.LoadRows()
				}
			}
		})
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
		row := v.Result.Rows[v.SelectedRow]
		ui.Scroll(c).Grow(1).Children(func() {
			for i, name := range v.Result.Columns {
				value := "NULL"
				if i < len(row) && row[i] != nil {
					value = fmt.Sprint(row[i])
				}
				ui.Column(c.Key(fmt.Sprintf("db-field-%d", i))).Padding(8, 12).Gap(3).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, name).FontSize(10).TextColor(theme.TextMuted).Grow(1)
						opts.IconButton(fmt.Sprintf("db-copy-field-%d", i), opts.CopyIcon, "Copy "+name, false, func() { c.Services().WriteClipboard(value) })
					})
					ui.Text(c, value).FontSize(12).Tooltip(value).Selectable()
				})
			}
		})
	})
}
