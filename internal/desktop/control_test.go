package desktop

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDatabaseControl(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "control.sock")
	t.Setenv("LARIK_DESKTOP_CONTROL", socket)
	if err := OpenDatabase(dir); err == nil || !strings.Contains(err.Error(), "start it") {
		t.Fatalf("closed app: %v", err)
	}
	opened := make(chan string, 1)
	closeControl, err := listenControl(socket, func(path string) error { opened <- path; return nil })
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(socket)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket permissions: %v %v", info, err)
	}
	if err := OpenDatabase(dir); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(dir)
	if got := <-opened; got != want {
		t.Fatalf("opened %q", got)
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(conn).Encode(controlRequest{Op: "other", Dir: dir})
	var response controlResponse
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if response.Error == "" {
		t.Fatal("unexpected control operation was accepted")
	}
	closeControl()
	if err := OpenDatabase(dir); err == nil || !strings.Contains(err.Error(), "start it") {
		t.Fatalf("closed app: %v", err)
	}
}

func TestDatabaseControlFillsEmptyThenSplits(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	prefs = defaultSettings()
	a := &App{}
	a.newTab(dir)
	first := a.tab().Focus
	if err := a.openDatabaseControlled(dir); err != nil {
		t.Fatal(err)
	}
	if a.tab().Focus != first || first.databaseState() == nil {
		t.Fatal("did not fill focused empty pane")
	}
	if err := a.openDatabaseControlled(dir); err != nil {
		t.Fatal(err)
	}
	if a.tab().Focus == first || a.tab().Focus.databaseState() == nil || len(a.tab().panes()) != 2 {
		t.Fatal("did not split beside focused pane")
	}
}

func TestAgentControlSocketJSON(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	t.Setenv("LARIK_DESKTOP_CONTROL", socket)
	if _, err := Control(ControlRequest{Op: "list", Agent: "test"}); err == nil || !strings.Contains(err.Error(), "start it") {
		t.Fatalf("closed window: %v", err)
	}
	closeControl, err := listenControlHandler(socket, func(request controlRequest) controlResponse {
		if request.Op != "list" || request.Agent != "test" || request.Token != "secret" {
			return controlResponse{Error: "bad request"}
		}
		return controlResponse{Data: map[string]any{"tabs": 2}}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeControl()
	response, err := Control(ControlRequest{Op: "list", Agent: "test", Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	data := response.Data.(map[string]any)
	if data["tabs"] != float64(2) {
		t.Fatalf("unexpected response: %#v", response)
	}
}
