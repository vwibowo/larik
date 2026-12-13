package desktop

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"larik/internal/desktop/rex"
)

func TestFirstLaunchEndsLegacySessionsAndKeepsOldData(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	for name, data := range map[string]string{
		"settings.json":             `{"fontSize":17}`,
		"database-connections.json": `{"local":{"driver":"sqlite"}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	start := func() chan error {
		done := make(chan error, 1)
		go func() { done <- rex.Serve() }()
		deadline := time.Now().Add(3 * time.Second)
		for {
			conn, err := net.Dial("unix", rex.SocketPath())
			if err == nil {
				conn.Close()
				return done
			}
			if time.Now().After(deadline) {
				t.Fatalf("session server did not start: %v", err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	stop := func(client *rex.Client, done chan error) {
		t.Helper()
		if err := client.Shutdown(); err != nil {
			t.Fatal(err)
		}
		client.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("session server did not stop")
		}
	}
	firstDone := start()
	first, err := rex.Connect()
	if err != nil {
		t.Fatal(err)
	}
	legacy := []byte(`{"active":0,"tabs":[]}`)
	if err := first.SetLayout(legacy); err != nil {
		t.Fatal(err)
	}
	session, err := first.Create(rex.CreateOptions{Dir: dir, Command: []string{"sh", "-c", "sleep 30"}, Env: os.Environ(), Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	if session.ID == "" || session.Exited {
		t.Fatalf("legacy session was not running: %+v", session)
	}
	hello, err := first.Hello()
	if err != nil {
		t.Fatal(err)
	}
	var secondDone chan error
	restarts := 0
	restart := func(client *rex.Client, _ int) (*rex.Client, error) {
		restarts++
		stop(client, firstDone)
		secondDone = start()
		return rex.Connect()
	}
	backupPath := filepath.Join(dir, "layout.pre-plugins.json")
	if err := os.Mkdir(backupPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := transitionWithRestart(first, hello, restart); err == nil || restarts != 0 {
		t.Fatalf("unusable backup must stop before session shutdown: restarts=%d, err=%v", restarts, err)
	}
	if err := os.Remove(backupPath); err != nil {
		t.Fatal(err)
	}
	second, _, err := transitionWithRestart(first, hello, restart)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(second, secondDone)
	if restarts != 1 {
		t.Fatalf("expected one server restart, got %d", restarts)
	}
	if sessions, err := second.List(); err != nil || len(sessions) != 0 {
		t.Fatalf("old terminal sessions remain: %+v, %v", sessions, err)
	}
	backup, err := os.ReadFile(filepath.Join(dir, "layout.pre-plugins.json"))
	if err != nil || !bytes.Equal(backup, legacy) {
		t.Fatalf("old layout was not backed up: %q, %v", backup, err)
	}
	raw, err := second.Layout()
	if err != nil {
		t.Fatal(err)
	}
	var fresh savedLayout
	if err := json.Unmarshal(raw, &fresh); err != nil || fresh.SchemaVersion != 2 || len(fresh.Tabs) != 0 {
		t.Fatalf("fresh layout: %+v, %v", fresh, err)
	}
	for name, want := range map[string]string{
		"settings.json":             `{"fontSize":17}`,
		"database-connections.json": `{"local":{"driver":"sqlite"}}`,
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("old %s changed: %q, %v", name, got, err)
		}
	}
	if _, err := os.Stat(settingsPath()); !os.IsNotExist(err) {
		t.Fatalf("new settings should start empty: %v", err)
	}
	if _, err := os.Stat(databaseStorePath()); !os.IsNotExist(err) {
		t.Fatalf("new database profiles should start empty: %v", err)
	}
	if _, _, err := transitionWithRestart(second, hello, restart); err != nil || restarts != 1 {
		t.Fatalf("repeat launch restarted again: restarts=%d, err=%v", restarts, err)
	}
}
