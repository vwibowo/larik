package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	database "larik/internal/desktop/plugins/database/data"
)

func notesTable() database.Table {
	return database.Table{Schema: "main", Name: "notes", Type: "table", Columns: []database.Column{
		{Name: "id", Type: "INTEGER", PrimaryKey: true}, {Name: "body", Type: "TEXT", Nullable: true}, {Name: "score", Type: "REAL", Nullable: true},
	}}
}

func editableState() *State {
	d := NewState()
	d.Profile, d.Driver, d.Schema, d.Table = "local", "sqlite", "main", "notes"
	d.Tables = []database.Table{notesTable()}
	v := &d.Results[DataResult]
	v.Source = "main.notes"
	v.Result = database.Result{Columns: []string{"id", "body", "score"}, Rows: [][]any{{int64(1), "hello", 1.5}, {int64(2), "world", nil}}}
	return d
}

func TestEditsBuildChanges(t *testing.T) {
	d := editableState()
	defer d.Close()
	r := d.Results[DataResult].Result
	r.Inexact = map[database.Cell]bool{{Row: 0, Col: 2}: true}
	e := &d.Edits
	e.Set(2, database.Cell{Row: 0, Col: 1}, database.CellValue{Text: "hi"})
	e.Set(2, database.Cell{Row: 0, Col: 2}, database.CellValue{Null: true})
	e.Delete(2, []int{1})
	row := e.AddRow(2)
	e.Set(2, database.Cell{Row: row, Col: 1}, database.CellValue{Text: "new"})
	if e.Count() != 3 {
		t.Fatalf("Count() = %d", e.Count())
	}
	changes, err := e.Changes(notesTable(), r)
	if err != nil || len(changes) != 3 {
		t.Fatalf("Changes: %+v %v", changes, err)
	}
	if changes[0].Kind != database.ChangeDelete || changes[0].Key["id"] != int64(2) {
		t.Errorf("delete: %+v", changes[0])
	}
	up := changes[1]
	if up.Kind != database.ChangeUpdate || up.Values["body"].Text != "hi" || !up.Values["score"].Null || up.Original["body"] != "hello" {
		t.Errorf("update: %+v", up)
	}
	if _, ok := up.Original["score"]; ok {
		t.Error("an inexact float was used to detect conflicts")
	}
	if changes[2].Kind != database.ChangeInsert || changes[2].Values["body"].Text != "new" || len(changes[2].Values) != 1 {
		t.Errorf("insert: %+v", changes[2])
	}
	e.Undo()
	if len(e.Added[0]) != 0 {
		t.Fatal("undo did not revert the last value")
	}
	// A shortened key cannot identify its row.
	r.Clipped = map[database.Cell]bool{{Row: 0, Col: 0}: true}
	if _, err := e.Changes(notesTable(), r); err == nil {
		t.Fatal("clipped key accepted")
	}
	if ok, _ := CellEditable(r, e, 0, 0); ok {
		t.Fatal("clipped cell editable")
	}
}

func TestEditability(t *testing.T) {
	d := editableState()
	defer d.Close()
	if ok, why := Editability(d); !ok {
		t.Fatalf("table not editable: %s", why)
	}
	d.ReadOnly = true
	if ok, why := Editability(d); ok || why != "Read-only connection" {
		t.Fatalf("read only: %v %q", ok, why)
	}
	d.ReadOnly = false
	d.Tables[0].Columns[0].PrimaryKey = false
	if ok, why := Editability(d); ok || !strings.Contains(why, "primary key") {
		t.Fatalf("no key: %v %q", ok, why)
	}
	d.Tables[0].Columns[0].PrimaryKey = true
	d.Tables[0].Type = "VIEW"
	if ok, _ := Editability(d); ok {
		t.Fatal("view editable")
	}
}

// queue runs background work only when told to, so tests can finish loads
// in any order.
type queue struct{ work, updates []func() }

func (q *queue) runtime(d *State, m *database.Manager) Runtime {
	return Runtime{State: d, Manager: func() *database.Manager { return m },
		Profile: func(string) (database.ConnectionConfig, bool) {
			return database.ConnectionConfig{Driver: "sqlite"}, true
		},
		Work: func(fn func()) { q.work = append(q.work, fn) }, Update: func(fn func()) { q.updates = append(q.updates, fn) },
		Alive: func() bool { return true }, CopyText: func(string) {}}
}

func (q *queue) finish(i int) {
	q.work[i]()
	for len(q.updates) > 0 {
		fn := q.updates[0]
		q.updates = q.updates[1:]
		fn()
	}
}

func sqliteManager(t *testing.T) (*database.Manager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notes.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE notes(id INTEGER PRIMARY KEY, body TEXT, score REAL); INSERT INTO notes(body, score) VALUES ('hello', 1.5), ('world', NULL)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	m, err := database.New(map[string]database.ConnectionConfig{"local": {Driver: "sqlite", Path: path}}, "/")
	if err != nil {
		t.Fatal(err)
	}
	return m, path
}

func TestQueryDoesNotStrandLoadingRows(t *testing.T) {
	m, _ := sqliteManager(t)
	d := editableState()
	defer d.Close()
	q := &queue{}
	r := q.runtime(d, m)
	r.LoadRows(false)
	r.RunSQL("SELECT 1", "SQL query", func(ctx context.Context, profile, query string) (database.Result, func(), error) {
		res, err := m.Query(ctx, profile, query, 10, false)
		return res, nil, err
	})
	q.finish(1) // the query finishes first
	q.finish(0)
	v := &d.Results[DataResult]
	if v.Status != "" || d.RowsLoad.Busy || len(v.Result.Rows) != 2 {
		t.Fatalf("rows stranded: status=%q busy=%v rows=%d", v.Status, d.RowsLoad.Busy, len(v.Result.Rows))
	}
	if d.QueryLoad.Busy || len(d.Results[QueryResult].Result.Rows) != 1 {
		t.Fatal("query result lost")
	}
}

func TestCommitWritesAndReloads(t *testing.T) {
	m, path := sqliteManager(t)
	d := editableState()
	defer d.Close()
	q := &queue{}
	r := q.runtime(d, m)
	if _, err := m.Schema(context.Background(), "local", false); err != nil {
		t.Fatal(err)
	}
	r.LoadRows(false)
	q.finish(0)
	q.finish(1) // row count
	if d.RowCount != 2 || !d.CountExact {
		t.Fatalf("row count %d exact %v", d.RowCount, d.CountExact)
	}
	d.Edits.Set(2, database.Cell{Row: 0, Col: 1}, database.CellValue{Text: "changed"})
	d.Edits.Delete(2, []int{1})
	r.Commit()
	q.finish(2) // commit
	q.finish(3) // reload
	q.finish(4) // recount
	if d.RowCount != 1 {
		t.Fatalf("recount after commit: %d", d.RowCount)
	}
	if d.Edits.Count() != 0 || d.Edits.Error != "" || len(d.Results[DataResult].Result.Rows) != 1 || d.Results[DataResult].Result.Rows[0][1] != "changed" {
		t.Fatalf("after commit: edits=%d err=%q rows=%v", d.Edits.Count(), d.Edits.Error, d.Results[DataResult].Result.Rows)
	}
	db, _ := sql.Open("sqlite", path)
	defer db.Close()
	var body string
	if err := db.QueryRow(`SELECT group_concat(body) FROM notes`).Scan(&body); err != nil || body != "changed" {
		t.Fatalf("database holds %q, %v", body, err)
	}
}

func TestDestructiveSQLAsksFirst(t *testing.T) {
	m, path := sqliteManager(t)
	d := editableState()
	defer d.Close()
	q := &queue{}
	r := q.runtime(d, m)
	r.Execute("DELETE FROM notes")
	if d.ConfirmSQL != "DELETE FROM notes" || len(q.work) != 0 {
		t.Fatalf("ran without asking: %q", d.ConfirmSQL)
	}
	r.ExecuteConfirmed(d.ConfirmSQL, 10)
	q.finish(0)
	if d.ConfirmSQL != "" || !strings.Contains(d.Results[QueryResult].Notice, "2 rows affected") {
		t.Fatalf("notice %q", d.Results[QueryResult].Notice)
	}
	db, _ := sql.Open("sqlite", path)
	defer db.Close()
	var n int
	db.QueryRow(`SELECT count(*) FROM notes`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows left", n)
	}
}

func TestGridEditingFlow(t *testing.T) {
	d := editableState()
	defer d.Close()
	loads, commits := 0, 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() { loads++ }, Commit: func() { commits++ },
			Discard: func() { d.Edits = Edits{} }, Preview: func() (string, error) { return "UPDATE …", nil }})
	}, 1100, 550)
	if err := tt.Click("hello"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if d.Edits.Active == nil || d.Edits.Draft != "hello" || !tt.Focused("Edit body") {
		t.Fatalf("Enter did not edit the cell: active=%v draft=%q", d.Edits.Active, d.Edits.Draft)
	}
	for range len("hello") {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Type("hi there")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if v, ok := d.Edits.Staged(2, database.Cell{Row: 0, Col: 1}); !ok || v.Text != "hi there" || d.Edits.Active != nil {
		t.Fatalf("value not staged: %+v %v active=%v", v, ok, d.Edits.Active)
	}
	if !tt.HasText("1 change") || !tt.HasText("hi there") {
		t.Fatalf("staged change not shown: %q", tt.Texts())
	}
	// Changing the page with staged edits asks first.
	d.Results[DataResult].Result.NextOffset = 2
	d.Rev.Bump()
	tt.Frame()
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if loads != 0 || d.Pending == nil || !tt.HasText("Keep editing") {
		t.Fatalf("page changed over staged edits: loads=%d", loads)
	}
	if err := tt.Click("Keep editing"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Commit"); err != nil {
		t.Fatal(err)
	}
	if commits != 1 {
		t.Fatalf("commits = %d", commits)
	}
	if err := tt.Click("world"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if !d.Edits.Deleted[1] {
		t.Fatal("⌫ did not mark the row for deletion")
	}
	if err := tt.Click("Next"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Discard changes"); err != nil {
		t.Fatal(err)
	}
	if loads != 1 || d.Edits.Count() != 0 {
		t.Fatalf("discard and continue: loads=%d edits=%d", loads, d.Edits.Count())
	}
}

func TestReadOnlyGridHasNoEditControls(t *testing.T) {
	d := editableState()
	defer d.Close()
	d.ReadOnly = true
	tt := ui.NewTester(func() {
		c := ui.Current()
		Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() {}})
	}, 1100, 550)
	if tt.HasText("Add row") || !tt.HasText("Read-only connection") {
		t.Fatalf("read-only grid: %q", tt.Texts())
	}
	if err := tt.Click("hello"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if d.Edits.Active != nil {
		t.Fatal("read-only cell entered editing")
	}
}
