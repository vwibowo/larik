package database

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	database "larik/internal/desktop/plugins/database/data"
)

func draftState(t *testing.T) (*State, *database.Manager, *queue, Runtime) {
	t.Helper()
	m, path := sqliteManager(t)
	// The pane's connection must allow agents, as the control host checks.
	if err := m.Replace(map[string]database.ConnectionConfig{"local": {Driver: "sqlite", Path: path, AgentAccess: true}}); err != nil {
		t.Fatal(err)
	}
	d := editableState()
	d.SQL = &editor.State{Buffer: editor.NewBuffer("SELECT 'mine'")}
	TrackDraft(d)
	q := &queue{}
	return d, m, q, q.runtime(d, m)
}

func TestDraftReplacesEditorAsOneUndo(t *testing.T) {
	d, _, q, r := draftState(t)
	defer d.Close()
	out, err := Draft(r, DraftRequest{SQL: "SELECT body FROM notes"})
	if err != nil || out.Executed || out.Profile != "local" {
		t.Fatalf("draft: %+v %v", out, err)
	}
	if got := d.SQL.Buffer.String(); got != "SELECT body FROM notes" {
		t.Fatalf("editor %q", got)
	}
	if d.ActiveResult != QueryResult || d.EditorCollapsed {
		t.Fatal("the draft is not shown")
	}
	if len(q.work) != 0 {
		t.Fatal("a draft without --execute ran")
	}
	d.SQL.Buffer.Undo()
	if got := d.SQL.Buffer.String(); got != "SELECT 'mine'" {
		t.Fatalf("undo left %q", got)
	}
}

func TestDraftRefusesWhileTheUserIsBusy(t *testing.T) {
	for name, set := range map[string]func(*State){
		"form":    func(d *State) { d.Editing = true },
		"running": func(d *State) { d.QueryLoad.Start() },
		"confirm": func(d *State) { d.ConfirmSQL = "DROP TABLE notes" },
		"no conn": func(d *State) { d.Profile = "" },
	} {
		d, _, _, r := draftState(t)
		set(d)
		if _, err := Draft(r, DraftRequest{SQL: "SELECT 1"}); err == nil {
			t.Errorf("%s: draft accepted", name)
		}
		if got := d.SQL.Buffer.String(); got != "SELECT 'mine'" {
			t.Errorf("%s: editor changed to %q", name, got)
		}
		d.Close()
	}
	d, _, _, r := draftState(t)
	defer d.Close()
	if _, err := Draft(r, DraftRequest{SQL: strings.Repeat("x", MaxDraftBytes+1)}); err == nil {
		t.Error("oversized draft accepted")
	}
}

func TestDraftExecuteRunsOnlyReadQueries(t *testing.T) {
	d, _, q, r := draftState(t)
	defer d.Close()
	out, err := Draft(r, DraftRequest{SQL: "SELECT body FROM notes ORDER BY id", Execute: true})
	if err != nil || !out.Executed || out.NeedsUser {
		t.Fatalf("select: %+v %v", out, err)
	}
	q.finish(0)
	v := &d.Results[QueryResult]
	if v.Status != "" || len(v.Result.Rows) != 2 || v.SQL != "SELECT body FROM notes ORDER BY id" || v.Query == "" {
		t.Fatalf("result: %+v", v)
	}
	if d.History["local"][0] != "SELECT body FROM notes ORDER BY id" {
		t.Fatal("agent query missing from recent queries")
	}
	for _, sql := range []string{"DELETE FROM notes", "SELECT 1; SELECT 2", "UPDATE notes SET body = 'x' WHERE id = 1"} {
		work := len(q.work)
		out, err := Draft(r, DraftRequest{SQL: sql, Execute: true})
		if err != nil || out.Executed || !out.NeedsUser {
			t.Fatalf("%q: %+v %v", sql, out, err)
		}
		if len(q.work) != work || d.SQL.Buffer.String() != sql {
			t.Fatalf("%q ran, or left the editor %q", sql, d.SQL.Buffer.String())
		}
	}
}

func TestAgentQueryNeedsAgentAccess(t *testing.T) {
	d, m, q, r := draftState(t)
	defer d.Close()
	_, path := sqliteManager(t)
	if err := m.Replace(map[string]database.ConnectionConfig{"local": {Driver: "sqlite", Path: path}}); err != nil {
		t.Fatal(err)
	}
	r.RunAgentQuery("SELECT 1")
	q.finish(0)
	if v := d.Results[QueryResult]; !strings.Contains(v.Status, "not available") || len(v.Result.Rows) != 0 {
		t.Fatalf("ran without agent access: %+v", v)
	}
}

func TestSnapshotCopiesAndBounds(t *testing.T) {
	d := editableState()
	defer d.Close()
	d.SQL = &editor.State{Buffer: editor.NewBuffer("SELECT 1")}
	d.Edits.Set(2, database.Cell{Row: 0, Col: 1}, database.CellValue{Text: "staged"})
	d.Results[DataResult].Selection.Add(1)
	s, err := Snapshot(d, "data", 1)
	if err != nil {
		t.Fatal(err)
	}
	if s.Result != "data" || s.Table != "notes" || len(s.Rows) != 1 || !s.Truncated || s.StagedEdits != 1 || s.Draft != "SELECT 1" {
		t.Fatalf("snapshot %+v", s)
	}
	if len(s.SelectedRows) != 0 {
		t.Fatalf("selected row 1 is cut off, got %v", s.SelectedRows)
	}
	s.Rows[0][1] = "changed"
	if d.Results[DataResult].Result.Rows[0][1] != "hello" {
		t.Fatal("snapshot shares rows with the pane")
	}
	big := strings.Repeat("x", 4000)
	v := &d.Results[QueryResult]
	v.SQL = "SELECT big"
	for range 400 {
		v.Result.Rows = append(v.Result.Rows, []any{big})
	}
	v.Result.Columns = []string{"big"}
	s, _ = Snapshot(d, "query", database.MaxRows)
	if !s.Truncated || len(s.Rows) >= 400 || s.SQL != "SELECT big" {
		t.Fatalf("1 MiB cap: %d rows, truncated %v", len(s.Rows), s.Truncated)
	}
	if _, err := Snapshot(d, "nope", 0); err == nil {
		t.Fatal("unknown result accepted")
	}
}

// The editor names the agent that drafted its text until the text changes.
func TestDraftNoteLastsUntilTheTextChanges(t *testing.T) {
	d, _, _, r := draftState(t)
	defer d.Close()
	tt := ui.NewTester(func() {
		c := ui.Current()
		Center(c.Theme(), CenterOptions{State: d, RunShortcut: "⌘↩", DrawResults: func() { ui.Text("Results").Style(style.Grow(1)) }})
	}, 1100, 550)
	if tt.HasText("Drafted by") {
		t.Fatal("note before any draft")
	}
	if _, err := Draft(r, DraftRequest{SQL: "SELECT body FROM notes", Agent: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	d.Rev.Bump()
	tt.Frame()
	if d.DraftBy != "claude-code" || !tt.HasText("Drafted by claude-code") {
		t.Fatalf("note missing; DraftBy %q", d.DraftBy)
	}
	d.SQL.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "-- checked\n"})
	tt.Frame()
	if d.DraftBy != "" || tt.HasText("Drafted by") {
		t.Fatal("note outlived an edit")
	}
	if _, err := Draft(r, DraftRequest{SQL: "SELECT 2", Agent: "codex"}); err != nil || d.DraftBy != "codex" {
		t.Fatalf("second draft: %q %v", d.DraftBy, err)
	}
	d.SQL.Buffer.Undo()
	if d.DraftBy != "" {
		t.Fatal("note outlived Undo")
	}
}
