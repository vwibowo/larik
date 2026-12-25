package desktop

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	databasepane "larik/internal/desktop/plugins/database"
	database "larik/internal/desktop/plugins/database/data"
)

// The pane's main actions, each followed by frames: a view bound to state an
// action replaced, as a result's selection once was, fails the frame after.

// settle runs what the pane's work posted and draws, until done holds.
func settle(t *testing.T, a *App, tt *ui.Tester, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		a.runPosted()
		tt.Frame()
		if done() {
			tt.Frame()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: timed out", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func sqliteFile(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestDatabaseActionsKeepDrawing(t *testing.T) {
	sidebarTestPrefs(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.db"), filepath.Join(dir, "second.db")
	sqliteFile(t, first, "create table t(id integer primary key, name text)", "insert into t(name) values ('a'), ('b')",
		"create view v as select name from t")
	sqliteFile(t, second, "create table u(id integer primary key)")

	d := databasepane.NewState()
	defer d.Close()
	p := &Pane{instance: d}
	a, _ := focusTestApp(p)
	a.dbStore = &databaseStore{path: filepath.Join(dir, "connections.json"), profiles: map[string]database.ConnectionConfig{}}
	a.ensureDatabaseEditor(p)
	tt := ui.NewTester(a.view, 1100, 700)
	tt.Frame()
	data := func() *databasepane.ResultView { return &d.Results[databasepane.DataResult] }
	loaded := func() bool { return len(d.Tables) > 0 && d.Status == "" }

	save := func(name, path string) {
		t.Helper()
		databasepane.BeginProfile(d, "", a.dbStore)
		tt.Frame()
		d.DraftName, d.DraftDriver, d.DraftValue = name, "sqlite", path
		a.databaseSaveProfile(p)
		settle(t, a, tt, "save "+name, loaded)
	}
	save("first", first)

	// Browse a table, choose rows, stage edits and drop them.
	var table database.Table
	for _, object := range d.Tables {
		if object.Name == "t" {
			table = object
		}
	}
	a.databaseRuntime(p).OpenObject(table)
	settle(t, a, tt, "open t", func() bool { return len(data().Result.Rows) == 2 })
	data().Selection.Add(0)
	data().Selection.Add(1)
	tt.Frame()
	d.Edits.Set(2, database.Cell{Row: 0, Col: 1}, database.CellValue{Text: "changed"})
	row := d.Edits.AddRow(2)
	d.Edits.Set(2, database.Cell{Row: row, Col: 1}, database.CellValue{Text: "new"})
	d.Edits.Delete(2, []int{1})
	a.changed()
	tt.Frame()
	d.Edits.Review = true
	a.changed()
	tt.Frame()
	a.databaseRuntime(p).Discard()
	a.changed()
	tt.Frame()

	// The structure of the table, a view, then a query of its own.
	d.ShowStructure = true
	a.changed()
	tt.Frame()
	d.ShowStructure = false
	for _, object := range d.Tables {
		if object.Name == "v" {
			a.databaseRuntime(p).OpenObject(object)
		}
	}
	settle(t, a, tt, "open v", func() bool { return len(data().Result.Columns) == 1 })
	d.SQL.Buffer.Set("select id, name from t order by id")
	a.databaseRunQuery(p)
	settle(t, a, tt, "query", func() bool { return len(d.Results[databasepane.QueryResult].Result.Rows) == 2 })
	d.Results[databasepane.QueryResult].Selection.Add(1)
	tt.Frame()

	// Another connection, back, a rename, and a deletion, each while the
	// results show.
	save("second", second)
	a.databaseSwitchProfile(p, "first")
	settle(t, a, tt, "switch to first", loaded)
	databasepane.BeginProfile(d, "first", a.dbStore)
	tt.Frame()
	d.DraftName = "renamed"
	a.databaseSaveProfile(p)
	settle(t, a, tt, "rename", loaded)
	if d.Profile != "renamed" {
		t.Fatalf("after rename: profile %q status %q", d.Profile, d.Status)
	}
	a.databaseDeleteProfile(p, "renamed")
	a.changed()
	tt.Frame()
	tt.Frame()
	for i := range d.Results {
		if v := &d.Results[i]; v.Selection == nil || v.Cells == nil || v.Layout == nil {
			t.Fatalf("result %d lost its signals", i)
		}
	}
}

func TestFilesActionsKeepDrawing(t *testing.T) {
	sidebarTestPrefs(t)
	stubFilesChoice(t, 0)
	root := t.TempDir()
	write := func(name, text string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	txt, md := write("a.txt", "alpha\n"), write("notes.md", "# Notes\n\n- one\n")
	write("sub/b.go", "package b\n")
	write(".hidden", "x\n")

	a := &App{}
	p := a.newTab(root).Focus
	a.startFiles(p)
	// A refresh makes the pane's state anew: f follows it.
	f := p.filesState()
	tt := ui.NewTester(a.view, 1100, 700)
	frame := func() { a.changed(); tt.Frame(); tt.Frame(); f = p.filesState() }
	frame()

	// Preview, edit, the changes, save, then edits discarded.
	a.selectFile(p, txt, false)
	frame()
	a.toggleFilesEdit(p)
	frame()
	f.Preview.Code.Buffer.Set("alpha\nbeta\n")
	frame()
	f.Preview.ShowChanges = true
	frame()
	a.saveFilesEdits(p, false, nil, nil)
	frame()
	f.Preview.Code.Buffer.Set("gamma\n")
	frame()
	a.discardFilesEdits(p)
	frame()
	a.toggleFilesEdit(p)
	frame()

	// Markdown rendered and as source, another file while one shows, a
	// folder, and back to nothing.
	a.selectFile(p, md, false)
	frame()
	f.MarkdownSource = true
	frame()
	f.MarkdownSource = false
	a.selectFile(p, filepath.Join(root, "sub", "b.go"), false)
	frame()
	a.selectFile(p, filepath.Join(root, "sub"), true)
	frame()
	a.selectFile(p, "", false)
	frame()

	// Search, hidden files, a change on disk, a narrow pane, a refresh.
	f.Query = "b.go"
	a.searchFiles(p)
	frame()
	f.Query = ""
	a.searchFiles(p)
	frame()
	f.ShowHidden = true
	a.refreshFiles(p)
	frame()
	a.selectFile(p, txt, false)
	frame()
	write("a.txt", "changed on disk\n")
	a.reloadFilesPreview(p)
	frame()
	tt.Resize(400, 700)
	frame()
	a.selectFile(p, md, false)
	frame()
	tt.Resize(1100, 700)
	frame()
	a.refreshFiles(p)
	frame()
	if f.Selected != md || f.Preview.Path != md || !tt.HasText("Notes") {
		t.Fatalf("after the actions: selected %q preview %q, shown %v", f.Selected, f.Preview.Path, tt.Texts())
	}
}
