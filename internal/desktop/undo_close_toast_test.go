package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	database "larik/internal/desktop/plugins/database/data"
	filesplugin "larik/internal/desktop/plugins/files"
)

func TestUndoCloseToastBringsBackThePane(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{dbStore: &databaseStore{profiles: map[string]database.ConnectionConfig{}}}
	a.newTab(t.TempDir())
	a.split(false)
	tab := a.tab()
	right := tab.panes()[1]
	f := filesplugin.NewState(t.TempDir())
	defer f.Close()
	right.empty, right.instance = false, f
	tt := ui.NewTester(a.view, 1000, 600)
	tt.Frame()
	a.closePane(right, closeUser)
	tt.Frame()
	if len(tab.panes()) != 1 {
		t.Fatalf("close left %d panes", len(tab.panes()))
	}
	if err := tt.Click("Undo"); err != nil {
		t.Fatalf("no Undo toast: %v\n%q", err, tt.Texts())
	}
	tt.Frame()
	if ps := tab.panes(); len(ps) != 2 || ps[1].ID != right.ID || len(a.closed) != 0 {
		t.Fatalf("Undo did not bring the pane back: %d panes, %d kept", len(ps), len(a.closed))
	}
	if _, ok := tt.AccessNamed("Undo"); ok {
		t.Fatal("the toast stayed after Undo")
	}
}
