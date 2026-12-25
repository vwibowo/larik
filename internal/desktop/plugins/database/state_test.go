package database

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	database "larik/internal/desktop/plugins/database/data"
)

func TestRecentQueriesStayPerConnectionAndSession(t *testing.T) {
	d := NewState()
	defer d.Close()
	if !d.EditorCollapsed || len(d.History) != 0 {
		t.Fatal("new pane should start with a compact editor and empty history")
	}
	for i := range 22 {
		d.RememberQuery("primary", fmt.Sprintf("SELECT %d", i))
	}
	d.RememberQuery("primary", "SELECT 10")
	d.RememberQuery("secondary", "SELECT 99")
	if got := d.History["primary"]; len(got) != 20 || got[0] != "SELECT 10" || got[1] != "SELECT 21" {
		t.Fatalf("recent query order and limit: %#v", got)
	}
	if got := d.History["secondary"]; len(got) != 1 || got[0] != "SELECT 99" {
		t.Fatalf("queries crossed connections: %#v", got)
	}
	d.SelectResult(QueryResult)
	if d.EditorCollapsed {
		t.Fatal("query results should reveal the editor")
	}
	d.Sort = ui.SortOrder{Column: "id", Descending: true}
	d.Filter = database.RowOptions{FilterColumn: "id", FilterValue: "1"}
	d.Results[DataResult].Offset = 50
	d.ResetBrowse()
	if d.Sort.Column != "" || d.Filter.FilterColumn != "" || d.Results[DataResult].Offset != 0 || len(d.History["primary"]) != 20 {
		t.Fatal("changing tables should reset browsing without erasing query history")
	}
}

func TestFitResultColumnsUsesLoadedValues(t *testing.T) {
	v := &ResultView{Result: database.Result{Columns: []string{"short", "timestamp"}, Rows: [][]any{{"x", "2026-12-02T22:09:57+07:00"}}}}
	fitResultColumns(v)
	if v.ColumnWidths()["short"] != 90 || v.ColumnWidths()["timestamp"] <= 170 {
		t.Fatalf("column widths: %#v", v.ColumnWidths())
	}
}

func TestClearProfileKeepsResultSignals(t *testing.T) {
	d := NewState()
	defer d.Close()
	v := d.CurrentResult()
	sel := v.Selection
	sel.Add(3)
	d.ClearProfile()
	v = d.CurrentResult()
	if v.Selection != sel || v.Selection.Len() != 0 || v.Cells == nil || v.Layout == nil || v.SelectedRow != -1 {
		t.Fatalf("after ClearProfile: selection %p (was %p) len %d cells %v layout %v row %d", v.Selection, sel, v.Selection.Len(), v.Cells != nil, v.Layout != nil, v.SelectedRow)
	}
}
