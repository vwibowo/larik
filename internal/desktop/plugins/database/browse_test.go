package database

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	database "larik/internal/desktop/plugins/database/data"
)

func TestPasteStagesBlockAndAddsRows(t *testing.T) {
	d := editableState()
	defer d.Close()
	r := d.Results[DataResult].Result
	r.Clipped = map[database.Cell]bool{{Row: 1, Col: 2}: true}
	staged, skipped := d.Edits.Paste(r, database.Cell{Row: 1, Col: 1}, ParseTSV("a\tb\tc\nNULL\t\"x\ty\"\n"))
	if staged != 3 || skipped != 2 {
		t.Fatalf("staged %d skipped %d", staged, skipped)
	}
	if v, _ := d.Edits.Staged(2, database.Cell{Row: 1, Col: 1}); v.Text != "a" {
		t.Errorf("first cell %+v", v)
	}
	if len(d.Edits.Added) != 1 || !d.Edits.Added[0][1].Null || d.Edits.Added[0][2].Text != "x\ty" {
		t.Errorf("new row %+v", d.Edits.Added)
	}
	if !d.Edits.Undo() || d.Edits.Count() != 0 {
		t.Error("paste was not one undo step")
	}
}

func TestGridPasteAndCopyAsSQL(t *testing.T) {
	d := editableState()
	defer d.Close()
	tt := ui.NewTester(func() {
		c := ui.Current()
		Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() {}, Commit: func() {}, Discard: func() {}})
	}, 1100, 550)
	if err := tt.Click("hello"); err != nil {
		t.Fatal(err)
	}
	tt.SetClipboard("pasted\t9")
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if v, ok := d.Edits.Staged(2, database.Cell{Row: 0, Col: 1}); !ok || v.Text != "pasted" || !strings.HasPrefix(d.Status, "Pasted 2 cells") {
		t.Fatalf("paste: %+v %v status %q", v, ok, d.Status)
	}
	var copied string
	CopyRowsAsSQL(d, func(s string) { copied = s }, false)
	if copied != `INSERT INTO "main"."notes" ("id", "body", "score") VALUES (1, 'hello', 1.5);` {
		t.Fatalf("copied %q (%s)", copied, d.Status)
	}
	CopyRowsAsSQL(d, func(s string) { copied = s }, true)
	if copied != `UPDATE "main"."notes" SET "body" = 'hello', "score" = 1.5 WHERE "id" = 1;` {
		t.Fatalf("copied %q", copied)
	}
}

func TestFilterBarAppliesConditions(t *testing.T) {
	d := editableState()
	defer d.Close()
	d.FilterOpen = true
	d.FilterDrafts = []database.Filter{{Column: "body", Op: database.OpContains, Value: "wor"}, {Op: database.OpNotNull}}
	loads := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() { loads++ }})
	}, 1100, 550)
	if err := tt.Click("Apply"); err != nil {
		t.Fatal(err)
	}
	if loads != 0 {
		t.Fatal("applied a condition without a column")
	}
	d.FilterDrafts[1].Column = "score"
	d.Rev.Bump()
	tt.Frame()
	if err := tt.Click("Apply"); err != nil {
		t.Fatal(err)
	}
	if loads != 1 || len(d.Filter.Filters) != 2 || d.Filter.Filters[1].Op != database.OpNotNull || !tt.HasText("Filter rows · 2") {
		t.Fatalf("applied %+v, loads %d", d.Filter.Filters, loads)
	}
	// The applied filters do not follow later edits to the drafts.
	d.FilterDrafts[0].Value = "changed"
	if d.Filter.Filters[0].Value != "wor" {
		t.Fatal("drafts share storage with applied filters")
	}
}

func TestPageJump(t *testing.T) {
	d := editableState()
	defer d.Close()
	d.PageSize, d.CountKey, d.RowCount, d.CountExact = 100, "k", 1234, true
	d.Results[DataResult].Result.NextOffset = 100
	loads := 0
	tt := ui.NewTester(func() {
		c := ui.Current()
		Results(c.Theme(), ResultsOptions{State: d, LoadRows: func() { loads++ }})
	}, 1100, 550)
	if !tt.HasText("of 13") || !tt.HasText("Rows 1–2 of 1,234 · —") {
		t.Fatalf("footer: %q", tt.Texts())
	}
	if err := tt.Click("Page number"); err != nil {
		t.Fatal(err)
	}
	tt.Type("99")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if loads != 1 || d.Results[DataResult].Offset != 1200 {
		t.Fatalf("jump: loads %d offset %d", loads, d.Results[DataResult].Offset)
	}
}

func TestFormatCount(t *testing.T) {
	for _, tt := range []struct {
		n     int64
		exact bool
		want  string
	}{{0, true, "0"}, {999, true, "999"}, {1234567, true, "1,234,567"}, {12345, false, "~12K"}, {2_500_000, false, "~2.5M"}} {
		if got := FormatCount(tt.n, tt.exact); got != tt.want {
			t.Errorf("FormatCount(%d, %v) = %q, want %q", tt.n, tt.exact, got, tt.want)
		}
	}
}
