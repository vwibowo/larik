package database

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	database "larik/internal/desktop/plugins/database/data"
)

func TestResultsControlsFitWideAndNarrowPanes(t *testing.T) {
	for _, width := range []int{1100, 560} {
		d := NewState()
		d.Profile, d.Schema, d.Table = "sample", "main", "measurements"
		d.Narrow = width < 600
		d.FilterOpen = true
		d.Tables = []database.Table{{Schema: "main", Name: "measurements", Columns: []database.Column{{Name: "id", PrimaryKey: true}, {Name: "value"}}}}
		d.Results[DataResult].Source = "main.measurements"
		d.Results[DataResult].Result = database.Result{Columns: []string{"id", "value"}, Rows: [][]any{{int64(1), "first"}}}
		tt := ui.NewTester(func() {
			c := ui.Current()
			Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() {}, Export: func() {}})
		}, width, 550)
		tt.SetDark(true)
		for _, label := range []string{"Table data", "Query results", "Filter rows", "More", "Previous", "Next"} {
			r, ok := tt.Find(label)
			if !ok || r.X < 0 || r.X+r.W > float32(width)+1 {
				t.Errorf("width %d: %q bounds %#v, found %v", width, label, r, ok)
			}
		}
		if out := os.Getenv("LARIK_DB_VISUAL_OUT"); out != "" {
			f, err := os.Create(filepath.Join(out, "results-"+map[int]string{1100: "wide", 560: "narrow"}[width]+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Error(err)
			}
			f.Close()
		}
		d.Close()
	}
}

func TestResultHeaderSortReloadsFirstPage(t *testing.T) {
	d := NewState()
	d.Profile, d.Schema, d.Table = "sample", "main", "measurements"
	d.Tables = []database.Table{{Schema: "main", Name: "measurements", Columns: []database.Column{{Name: "id", PrimaryKey: true}, {Name: "value"}}}}
	d.Results[DataResult].Source = "main.measurements"
	d.Results[DataResult].Offset = 100
	d.Results[DataResult].Result = database.Result{Columns: []string{"id", "value"}, Rows: [][]any{{int64(1), "first"}}}
	loads := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() { loads++ }})
	}, 1100, 550)
	if err := tt.Click("id"); err != nil {
		t.Fatal(err)
	}
	if d.Sort.Column != "id" || d.Sort.Descending || d.Results[DataResult].Offset != 0 || loads != 1 {
		t.Fatalf("sort did not reload page one: sort=%+v offset=%d loads=%d", d.Sort, d.Results[DataResult].Offset, loads)
	}
	d.Close()
}

func TestResultMoreMenuOpensStructure(t *testing.T) {
	d := NewState()
	d.Profile, d.Schema, d.Table = "sample", "main", "measurements"
	d.Tables = []database.Table{{Schema: "main", Name: "measurements"}}
	d.Results[DataResult].Source = "main.measurements"
	opened := false
	tt := ui.NewTester(func() {
		c := ui.Current()
		Results(c.Theme(), ResultsOptions{State: d, OpenStructure: func() { opened = true }})
	}, 1100, 550)
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Open structure"); err != nil {
		t.Fatal(err)
	}
	if !opened {
		t.Fatal("structure action did not run")
	}
	d.Close()
}

func TestSQLEditorDisclosureShowsRunAction(t *testing.T) {
	d := NewState()
	d.Profile = "sample"
	d.SQL = &editor.State{Buffer: editor.NewBuffer("SELECT 1")}
	tt := ui.NewTester(func() {
		c := ui.Current()
		Center(c.Theme(), CenterOptions{State: d, RunShortcut: "⌘↩", DrawResults: func() { ui.Text("Results").Style(s.Grow(1)) }})
	}, 1100, 550)
	if err := tt.Click("▸  SQL editor"); err != nil {
		t.Fatal(err)
	}
	if d.EditorCollapsed {
		t.Fatal("SQL editor did not expand")
	}
	if _, ok := tt.Find("Run query"); !ok {
		t.Fatal("expanded editor is missing its run action")
	}
	d.Close()
}

func TestDatabasePaneUsesCompactEditorAtWideAndNarrowWidths(t *testing.T) {
	for _, width := range []int{1531, 560} {
		d := NewState()
		d.Profile, d.Schema, d.Table = "sample", "main", "measurements"
		d.SQL = &editor.State{Buffer: editor.NewBuffer("")}
		d.Tables = []database.Table{{Schema: "main", Name: "measurements", Columns: []database.Column{{Name: "id", PrimaryKey: true}, {Name: "value"}}}}
		d.Results[DataResult].Source = "main.measurements"
		d.Results[DataResult].Result = database.Result{Columns: []string{"id", "value"}, Rows: [][]any{{int64(1), "first"}}}
		tt := ui.NewTester(func() {
			c := ui.Current()
			View(c.Theme(), DatabaseView{
				ID: "layout", Narrow: &d.Narrow, Compact: &d.Compact, LegacyEditorPercent: &d.LegacyEditorPercent,
				EditorHeight: &d.EditorHeight, BrowserWidth: &d.BrowserWidth, InspectorWidth: &d.InspectorWidth,
				Region: &d.Region, Editing: func() bool { return false }, ShowBrowser: func() bool { return true },
				ShowDetails: func() bool { return false }, HasSelectedRow: d.HasSelectedRow,
				Profile: func() string { return d.Profile }, ProfileExists: func(string) bool { return true }, StoreError: func() error { return nil },
				Header: func() { ui.Text("Database: sample").Style(s.Height(44)) },
				Form:   func() {}, Empty: func() {},
				Objects: func() { Objects(c.Theme(), d, func(database.Table) {}, func(*ui.Menu, database.Table) {}) },
				Center: func() {
					Center(c.Theme(), CenterOptions{State: d, RunShortcut: "⌘↩", DrawResults: func() {
						Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() {}, Export: func() {}})
					}})
				},
				Inspector: func() {},
			})
		}, width, 778)
		tt.SetDark(true)
		query, hasQuery := tt.Find("▸  SQL editor")
		results, hasResults := tt.Find("Table data")
		if !hasQuery || !hasResults || results.Y-query.Y > 70 {
			t.Errorf("width %d: collapsed editor did not leave room for data: query %#v results %#v", width, query, results)
		}
		if out := os.Getenv("LARIK_DB_VISUAL_OUT"); out != "" {
			name := "full-narrow.png"
			if width > 600 {
				name = "full-wide.png"
			}
			f, err := os.Create(filepath.Join(out, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Error(err)
			}
			f.Close()
		}
		d.Close()
	}
}
