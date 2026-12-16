package desktop

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	terminalplugin "larik/internal/desktop/plugins/terminal"
	"larik/internal/desktop/rex"
)

func TestQuitDetachesButClosePaneEndsSession(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", filepath.Join(t.TempDir(), "desktop"))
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
			t.Fatalf("session server did not start: %v", err)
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
			t.Error("session server did not stop")
		}
	}()
	newPane := func() (*App, *Pane) {
		t.Helper()
		info, err := client.Create(rex.CreateOptions{Dir: t.TempDir(), Command: []string{"sh", "-c", "sleep 30"}, Env: os.Environ(), Cols: 80, Rows: 24})
		if err != nil {
			t.Fatal(err)
		}
		p := &Pane{ID: 2, SID: info.ID, info: info, instance: &terminalplugin.State{}}
		tab := &Tab{ID: 1, Focus: p, Root: &Node{ID: 3, Pane: p}}
		p.Tab, p.Node = tab, tab.Root
		return &App{client: client, tabs: []*Tab{tab}}, p
	}
	quitting, detached := newPane()
	quitting.detachPanes()
	if !detached.closed {
		t.Fatal("quit did not close the pane view")
	}
	if sessions, err := client.List(); err != nil || !hasLiveSession(sessions, detached.SID) {
		t.Fatalf("quit ended the terminal session: %+v, %v", sessions, err)
	}
	closing, closed := newPane()
	closing.closePane(closed, closeExit)
	deadline = time.Now().Add(3 * time.Second)
	for {
		sessions, err := client.List()
		if err != nil {
			t.Fatal(err)
		}
		if !hasLiveSession(sessions, closed.SID) {
			if !hasLiveSession(sessions, detached.SID) {
				t.Fatal("closing another pane ended a detached terminal")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("closed terminal session is still running: %+v", sessions)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func hasLiveSession(sessions []rex.SessionInfo, id string) bool {
	for _, session := range sessions {
		if session.ID == id && !session.Exited {
			return true
		}
	}
	return false
}
