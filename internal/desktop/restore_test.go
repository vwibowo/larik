package desktop

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"larik/internal/desktop/rex"
)

func TestDatabasePanesRestoreWithLayout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", filepath.Join(dir, "desktop"))
	prefs = defaultSettings()
	done := make(chan error, 1)
	go func() { done <- rex.Serve() }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := net.Dial("unix", rex.SocketPath())
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	client, err := rex.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		client.Shutdown()
		client.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
	}()
	a := &App{client: client}
	a.newTab(dir)
	if err := a.openDatabaseControlled(dir); err != nil {
		t.Fatal(err)
	}
	if err := a.openDatabaseControlled(dir); err != nil {
		t.Fatal(err)
	}
	a.tab().Focus.databaseState().SQL.Buffer.Set("SELECT 1")
	wantTabID := a.tab().ID
	wantPaneIDs := []int{a.tab().panes()[0].ID, a.tab().panes()[1].ID}
	raw, err := json.Marshal(a.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var layout savedLayout
	if err := json.Unmarshal(raw, &layout); err != nil {
		t.Fatal(err)
	}
	for _, node := range []*savedNode{layout.Tabs[0].Root.A, layout.Tabs[0].Root.B} {
		if node.Kind != "database" || len(node.Data) == 0 || node.Database != nil {
			t.Fatalf("database state must be stored as plugin data: %+v", node)
		}
	}
	if err := client.SetLayout(raw); err != nil {
		t.Fatal(err)
	}
	restored := &App{client: client}
	if !restored.restore() {
		t.Fatal("layout was not restored")
	}
	panes := restored.tab().panes()
	if len(panes) != 2 || panes[0].databaseState() == nil || panes[1].databaseState() == nil {
		t.Fatalf("database panes were not restored: %d", len(panes))
	}
	if restored.tab().ID != wantTabID || panes[0].ID != wantPaneIDs[0] || panes[1].ID != wantPaneIDs[1] {
		t.Fatalf("control IDs changed on restore: tab %d, panes %d and %d", restored.tab().ID, panes[0].ID, panes[1].ID)
	}
	if got := restored.tab().Focus.databaseState().SQL.Buffer.String(); got != "SELECT 1" {
		t.Fatalf("SQL draft was not restored: %q", got)
	}
	if !restored.tab().Focus.databaseState().EditorCollapsed {
		t.Fatal("new saved layouts should restore the editor collapsed")
	}
	legacy := restored.newEmptyPane(dir)
	restored.startDatabaseSaved(legacy, &savedDatabase{Version: 1, EditorHeight: 200, ShowBrowser: true})
	if legacy.databaseState() == nil || !legacy.databaseState().EditorCollapsed {
		t.Fatal("older layouts with an empty SQL draft should collapse the editor")
	}
	legacyZero := restored.newEmptyPane(dir)
	restored.startDatabaseSaved(legacyZero, &savedDatabase{SQL: "SELECT 1"})
	if legacyZero.databaseState() == nil || legacyZero.databaseState().EditorCollapsed {
		t.Fatal("oldest layouts should keep their expanded SQL editor")
	}
	if _, err := os.Stat(filepath.Join(rex.Dir(), "layout.json")); err != nil {
		t.Fatal(err)
	}
	oldV2 := savedLayout{SchemaVersion: 2, Tabs: []savedTab{{ID: 70, Root: &savedNode{
		PaneID: 71, Kind: "database", Dir: dir, Database: &savedDatabase{Version: 2, SQL: "SELECT 2"},
	}}}}
	raw, err = json.Marshal(oldV2)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetLayout(raw); err != nil {
		t.Fatal(err)
	}
	compat := &App{client: client}
	if !compat.restore() || compat.tab().Focus.databaseState() == nil || compat.tab().Focus.databaseState().SQL.Buffer.String() != "SELECT 2" {
		t.Fatal("earlier version 2 pane state did not restore")
	}
	unknown := savedLayout{SchemaVersion: 2, Tabs: []savedTab{{ID: 90, Root: &savedNode{PaneID: 91, Kind: "future-pane", Dir: dir, Data: json.RawMessage(`{"draft":"keep"}`)}}}}
	raw, err = json.Marshal(unknown)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetLayout(raw); err != nil {
		t.Fatal(err)
	}
	missing := &App{client: client}
	if !missing.restore() || missing.tab().Focus.unavailableKind != "future-pane" {
		t.Fatal("unknown pane kind did not restore as a placeholder")
	}
	got := missing.snapshot().Tabs[0].Root
	if got.Kind != "future-pane" || string(got.Data) != `{"draft":"keep"}` {
		t.Fatalf("placeholder lost saved state: %+v", got)
	}
}
