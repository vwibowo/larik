package database

import (
	"encoding/csv"
	"fmt"
	"maps"
	"sort"
	"strings"

	database "larik/internal/desktop/plugins/database/data"
)

// Edits are the changes staged in the data grid. Rows are indexes into the
// loaded page; rows at or past its length are new rows, in Added order.
// Nothing reaches the database until the user commits.
type Edits struct {
	Cells   map[database.Cell]database.CellValue
	Deleted map[int]bool
	// Added holds new rows: column index to value. Columns left out take
	// the database default.
	Added   []map[int]database.CellValue
	history []editsData

	// Active is the cell being typed into, and Draft its text.
	Active *database.Cell
	Draft  string
	// Focus asks the cell input to take the keyboard focus.
	Focus bool
	// Review shows the statements a commit would run.
	Review bool
	Saving bool
	Error  string

	wasFocused   bool // the cell input has had the focus
	justFinished bool // Enter in the cell input this frame
}

type editsData struct {
	cells   map[database.Cell]database.CellValue
	deleted map[int]bool
	added   []map[int]database.CellValue
}

func (e *Edits) save() {
	added := make([]map[int]database.CellValue, len(e.Added))
	for i, row := range e.Added {
		added[i] = maps.Clone(row)
	}
	e.history = append(e.history, editsData{maps.Clone(e.Cells), maps.Clone(e.Deleted), added})
	if len(e.history) > 200 {
		e.history = e.history[1:]
	}
	e.Error = ""
}

// Undo reverts the last staged change.
func (e *Edits) Undo() bool {
	if len(e.history) == 0 {
		return false
	}
	last := e.history[len(e.history)-1]
	e.history = e.history[:len(e.history)-1]
	e.Cells, e.Deleted, e.Added = last.cells, last.deleted, last.added
	e.Active, e.Error = nil, ""
	return true
}

// Count is the number of rows with staged changes.
func (e *Edits) Count() int {
	rows := map[int]bool{}
	for cell := range e.Cells {
		if !e.Deleted[cell.Row] {
			rows[cell.Row] = true
		}
	}
	return len(rows) + len(e.Deleted) + len(e.Added)
}

// Rows is the number of grid rows: the loaded page and the new rows.
func (e *Edits) Rows(loaded int) int { return loaded + len(e.Added) }

// Set stages a value for a cell.
func (e *Edits) Set(loaded int, cell database.Cell, v database.CellValue) {
	e.save()
	if cell.Row >= loaded {
		if i := cell.Row - loaded; i < len(e.Added) {
			e.Added[i][cell.Col] = v
		}
		return
	}
	if e.Cells == nil {
		e.Cells = map[database.Cell]database.CellValue{}
	}
	e.Cells[cell] = v
}

// UseDefault drops a new row's value for a column, so the database
// default applies, or reverts an existing row's cell.
func (e *Edits) UseDefault(loaded int, cell database.Cell) {
	e.save()
	if cell.Row >= loaded {
		if i := cell.Row - loaded; i < len(e.Added) {
			delete(e.Added[i], cell.Col)
		}
		return
	}
	delete(e.Cells, cell)
}

// AddRow stages a new row and returns its grid index.
func (e *Edits) AddRow(loaded int) int {
	e.save()
	e.Added = append(e.Added, map[int]database.CellValue{})
	return loaded + len(e.Added) - 1
}

// Delete stages the removal of rows; new rows are dropped at once.
func (e *Edits) Delete(loaded int, rows []int) {
	if len(rows) == 0 {
		return
	}
	e.save()
	sort.Sort(sort.Reverse(sort.IntSlice(rows)))
	for _, row := range rows {
		if row >= loaded {
			if i := row - loaded; i < len(e.Added) {
				e.Added = append(e.Added[:i], e.Added[i+1:]...)
			}
			continue
		}
		if e.Deleted == nil {
			e.Deleted = map[int]bool{}
		}
		e.Deleted[row] = true
	}
	if e.Active != nil && (e.Deleted[e.Active.Row] || e.Active.Row >= loaded+len(e.Added)) {
		e.Active = nil
	}
}

// Restore removes a row's staged deletion and edits.
func (e *Edits) Restore(row int) {
	e.save()
	delete(e.Deleted, row)
	for cell := range e.Cells {
		if cell.Row == row {
			delete(e.Cells, cell)
		}
	}
}

// Staged returns the staged value of a cell, if any.
func (e *Edits) Staged(loaded int, cell database.Cell) (database.CellValue, bool) {
	if cell.Row >= loaded {
		i := cell.Row - loaded
		if i >= len(e.Added) {
			return database.CellValue{}, false
		}
		v, ok := e.Added[i][cell.Col]
		if !ok {
			return database.CellValue{Default: true}, true
		}
		return v, true
	}
	v, ok := e.Cells[cell]
	return v, ok
}

// Display returns the text a cell shows and whether it is muted.
func Display(r database.Result, e *Edits, row, col int) (string, bool) {
	if v, ok := e.Staged(len(r.Rows), database.Cell{Row: row, Col: col}); ok {
		switch {
		case v.Default:
			return "DEFAULT", true
		case v.Null:
			return "NULL", true
		}
		return v.Text, false
	}
	if row < len(r.Rows) && col < len(r.Rows[row]) && r.Rows[row][col] != nil {
		return FormatValue(r.Rows[row][col]), false
	}
	return "NULL", true
}

// Editability says whether the loaded table page can be edited, and why not.
func Editability(d *State) (bool, string) {
	if d.ReadOnly {
		return false, "Read-only connection"
	}
	v := &d.Results[DataResult]
	if d.Table == "" || v.Source != d.Schema+"."+d.Table || len(v.Result.Columns) == 0 {
		return false, ""
	}
	object, ok := FindObject(d.Tables, d.Schema, d.Table)
	if !ok {
		return false, ""
	}
	if !database.IsEditable(object.Type) {
		return false, "Views are read only"
	}
	keys := 0
	for _, column := range object.Columns {
		if !column.PrimaryKey {
			continue
		}
		keys++
		if columnIndex(v.Result, column.Name) < 0 {
			return false, "Primary key is not in the result"
		}
	}
	if keys == 0 {
		return false, "Read only: no primary key to identify rows"
	}
	return true, ""
}

// CellEditable reports whether a cell can take a new value. Shortened text,
// blob placeholders, and hex-shown binary would write back the wrong value.
func CellEditable(r database.Result, e *Edits, row, col int) (bool, string) {
	if row >= len(r.Rows) {
		return true, ""
	}
	if e.Deleted[row] {
		return false, "Row is marked for deletion"
	}
	if r.IsClipped(row, col) {
		return false, "This value is shortened or binary and can't be edited here"
	}
	return true, ""
}

func columnIndex(r database.Result, name string) int {
	for i, column := range r.Columns {
		if column == name {
			return i
		}
	}
	return -1
}

// Changes turns staged edits into row changes for the table: deletions,
// then updates, then inserts.
func (e *Edits) Changes(object database.Table, r database.Result) ([]database.RowChange, error) {
	var keys []string
	for _, column := range object.Columns {
		if column.PrimaryKey {
			keys = append(keys, column.Name)
		}
	}
	key := func(row int) (map[string]any, error) {
		out := map[string]any{}
		for _, name := range keys {
			i := columnIndex(r, name)
			if i < 0 || row >= len(r.Rows) || i >= len(r.Rows[row]) {
				return nil, fmt.Errorf("row %d has no %s value", row+1, name)
			}
			if r.IsClipped(row, i) {
				return nil, fmt.Errorf("row %d: its %s value is too long or binary to identify the row", row+1, name)
			}
			out[name] = r.Rows[row][i]
		}
		return out, nil
	}
	var deletes, updates, inserts []database.RowChange
	rows := make([]int, 0, len(e.Deleted))
	for row := range e.Deleted {
		rows = append(rows, row)
	}
	sort.Ints(rows)
	for _, row := range rows {
		k, err := key(row)
		if err != nil {
			return nil, err
		}
		deletes = append(deletes, database.RowChange{Kind: database.ChangeDelete, Key: k})
	}
	byRow := map[int]map[int]database.CellValue{}
	for cell, v := range e.Cells {
		if e.Deleted[cell.Row] || cell.Row >= len(r.Rows) {
			continue
		}
		if byRow[cell.Row] == nil {
			byRow[cell.Row] = map[int]database.CellValue{}
		}
		byRow[cell.Row][cell.Col] = v
	}
	rows = rows[:0]
	for row := range byRow {
		rows = append(rows, row)
	}
	sort.Ints(rows)
	for _, row := range rows {
		k, err := key(row)
		if err != nil {
			return nil, err
		}
		change := database.RowChange{Kind: database.ChangeUpdate, Key: k, Original: map[string]any{}, Values: map[string]database.CellValue{}}
		for col, v := range byRow[row] {
			name := r.Columns[col]
			change.Values[name] = v
			if !r.IsClipped(row, col) && !r.IsInexact(row, col) && col < len(r.Rows[row]) {
				change.Original[name] = r.Rows[row][col]
			}
		}
		updates = append(updates, change)
	}
	for _, added := range e.Added {
		change := database.RowChange{Kind: database.ChangeInsert, Values: map[string]database.CellValue{}}
		for col, v := range added {
			if col < len(r.Columns) {
				change.Values[r.Columns[col]] = v
			}
		}
		inserts = append(inserts, change)
	}
	return append(append(deletes, updates...), inserts...), nil
}

// ParseTSV reads tab-separated text, as spreadsheets and the grid's own
// Copy write it, into rows of cells.
func ParseTSV(text string) [][]string {
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		return nil
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma, r.LazyQuotes, r.FieldsPerRecord = '\t', true, -1
	rows, err := r.ReadAll()
	if err != nil {
		// Not valid TSV quoting: split plainly.
		rows = nil
		for _, line := range strings.Split(text, "\n") {
			rows = append(rows, strings.Split(line, "\t"))
		}
	}
	return rows
}

// Paste stages a block of values from start, rightward and downward,
// adding new rows past the last one. "NULL" pastes a NULL, as Copy writes
// one. Cells that cannot be edited, or lie past the last column, are
// skipped. The whole paste is one undo step.
func (e *Edits) Paste(r database.Result, start database.Cell, block [][]string) (staged, skipped int) {
	if len(block) == 0 || start.Row < 0 || start.Col < 0 {
		return 0, 0
	}
	e.save()
	loaded := len(r.Rows)
	for i, line := range block {
		row := start.Row + i
		for row >= loaded+len(e.Added) {
			e.Added = append(e.Added, map[int]database.CellValue{})
		}
		for j, text := range line {
			col := start.Col + j
			if col >= len(r.Columns) {
				skipped++
				continue
			}
			if ok, _ := CellEditable(r, e, row, col); !ok {
				skipped++
				continue
			}
			v := database.CellValue{Text: text}
			if text == "NULL" {
				v = database.CellValue{Null: true}
			}
			if row >= loaded {
				e.Added[row-loaded][col] = v
			} else {
				if e.Cells == nil {
					e.Cells = map[database.Cell]database.CellValue{}
				}
				e.Cells[database.Cell{Row: row, Col: col}] = v
			}
			staged++
		}
	}
	return staged, skipped
}
