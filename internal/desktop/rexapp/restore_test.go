package rexapp

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"larik/internal/desktop/rexapp/internal/rex"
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
	a.tab().Focus.database.SQL.Buffer.Set("SELECT 1")
	wantTabID := a.tab().ID
	wantPaneIDs := []int{a.tab().panes()[0].ID, a.tab().panes()[1].ID}
	raw, err := json.Marshal(a.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetLayout(raw); err != nil {
		t.Fatal(err)
	}
	restored := &App{client: client}
	if !restored.restore() {
		t.Fatal("layout was not restored")
	}
	panes := restored.tab().panes()
	if len(panes) != 2 || panes[0].database == nil || panes[1].database == nil {
		t.Fatalf("database panes were not restored: %d", len(panes))
	}
	if restored.tab().ID != wantTabID || panes[0].ID != wantPaneIDs[0] || panes[1].ID != wantPaneIDs[1] {
		t.Fatalf("control IDs changed on restore: tab %d, panes %d and %d", restored.tab().ID, panes[0].ID, panes[1].ID)
	}
	if got := restored.tab().Focus.database.SQL.Buffer.String(); got != "SELECT 1" {
		t.Fatalf("SQL draft was not restored: %q", got)
	}
	if !restored.tab().Focus.database.EditorCollapsed {
		t.Fatal("new saved layouts should restore the editor collapsed")
	}
	legacy := restored.newEmptyPane(dir)
	restored.startDatabaseSaved(legacy, &savedDatabase{Version: 1, EditorHeight: 200, ShowBrowser: true})
	if legacy.database == nil || !legacy.database.EditorCollapsed {
		t.Fatal("older layouts with an empty SQL draft should collapse the editor")
	}
	legacyZero := restored.newEmptyPane(dir)
	restored.startDatabaseSaved(legacyZero, &savedDatabase{SQL: "SELECT 1"})
	if legacyZero.database == nil || legacyZero.database.EditorCollapsed {
		t.Fatal("oldest layouts should keep their expanded SQL editor")
	}
	if _, err := os.Stat(filepath.Join(rex.Dir(), "layout.json")); err != nil {
		t.Fatal(err)
	}
}
