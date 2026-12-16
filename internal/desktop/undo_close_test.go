package desktop

import (
	"net"
	"path/filepath"
	"testing"
	"time"

	"larik/internal/desktop/rex"
)

// startTestServer runs a session server in a private directory for the
// test, and connects to it.
func startTestServer(t *testing.T) *rex.Client {
	t.Helper()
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
	t.Cleanup(func() {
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
	})
	return client
}

// undoApp has one tab split into a left and a right terminal pane, each
// running sleep in its own session.
func undoApp(t *testing.T, client *rex.Client) (a *App, left, right *Pane) {
	t.Helper()
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a = &App{client: client}
	a.newTab(t.TempDir())
	left = a.tab().Focus
	a.startTerminalCommand(left, 80, 24, []string{"sh", "-c", "sleep 30"})
	a.split(false)
	right = a.tab().Focus
	a.startTerminalCommand(right, 80, 24, []string{"sh", "-c", "sleep 30"})
	a.tab().Root.Ratio = 0.3
	return a, left, right
}

func awaitSession(t *testing.T, client *rex.Client, sid string, live bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		sessions, err := client.List()
		if err != nil {
			t.Fatal(err)
		}
		if hasLiveSession(sessions, sid) == live {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s live=%v, want %v", sid, !live, live)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReopenClosedPaneComesBackWhereItWas(t *testing.T) {
	client := startTestServer(t)
	a, left, right := undoApp(t, client)
	tab := a.tab()
	leftID, sid := left.ID, left.SID

	a.closePane(left, closeUser)
	if len(tab.panes()) != 1 || tab.Root.Pane != right {
		t.Fatalf("after close the tab has %d panes", len(tab.panes()))
	}
	awaitSession(t, client, sid, true) // kept for Undo Close

	a.reopenClosed()
	panes := tab.panes()
	if len(panes) != 2 || panes[1] != right {
		t.Fatalf("after reopen the panes are %v", panes)
	}
	back := panes[0]
	if back.SID != sid || back.ID != leftID || back.closed {
		t.Errorf("reopened pane: id=%d sid=%q closed=%v, want id=%d sid=%q", back.ID, back.SID, back.closed, leftID, sid)
	}
	if tab.Root.Vertical || tab.Root.Ratio != 0.3 || tab.Root.A.Pane != back {
		t.Errorf("split: vertical=%v ratio=%v first=%v", tab.Root.Vertical, tab.Root.Ratio, tab.Root.A.Pane == back)
	}
	if tab.Focus != back || len(a.closed) != 0 {
		t.Errorf("focus=%v closed=%d", tab.Focus == back, len(a.closed))
	}
	a.reopenClosed() // nothing left: no change
	if len(tab.panes()) != 2 {
		t.Fatal("a second reopen changed the tab")
	}
}

func TestReopenClosedTabComesBackAtItsPlace(t *testing.T) {
	client := startTestServer(t)
	a, left, right := undoApp(t, client)
	tab := a.tab()
	a.newTab(t.TempDir())
	a.selectTab(0)
	tabID, sids := tab.ID, []string{left.SID, right.SID}

	a.closeTab(tab, closeUser)
	if len(a.tabs) != 1 {
		t.Fatalf("%d tabs after close", len(a.tabs))
	}
	a.reopenClosed()
	if len(a.tabs) != 2 || a.tabs[0].ID != tabID || a.active != 0 {
		t.Fatalf("tabs=%d first=%d active=%d", len(a.tabs), a.tabs[0].ID, a.active)
	}
	panes := a.tabs[0].panes()
	if len(panes) != 2 || panes[0].SID != sids[0] || panes[1].SID != sids[1] {
		t.Fatalf("panes %+v", panes)
	}
	if a.tabs[0].Root.Ratio != 0.3 {
		t.Errorf("ratio = %v", a.tabs[0].Root.Ratio)
	}
}

func TestClosedPaneEndsWhenUndoTimeIsUp(t *testing.T) {
	client := startTestServer(t)
	oldUnit := undoCloseUnit
	undoCloseUnit = 20 * time.Millisecond
	t.Cleanup(func() { undoCloseUnit = oldUnit })
	a, left, _ := undoApp(t, client)
	prefs.UndoCloseSeconds = 1

	sid := left.SID
	a.closePane(left, closeUser)
	time.Sleep(60 * time.Millisecond)
	a.runPosted()
	if len(a.closed) != 0 {
		t.Fatalf("%d items kept after the time was up", len(a.closed))
	}
	awaitSession(t, client, sid, false)
}

func TestUndoCloseOffEndsAtOnce(t *testing.T) {
	client := startTestServer(t)
	a, left, right := undoApp(t, client)
	prefs.UndoCloseSeconds = 0

	sid := left.SID
	a.closePane(left, closeUser)
	if len(a.closed) != 0 {
		t.Fatal("a terminal was kept with Undo Close off")
	}
	awaitSession(t, client, sid, false)

	// A program that exits, or a close through the control interface, is
	// never kept.
	prefs.UndoCloseSeconds = defaultUndoClose
	a.closePane(right, closeControl)
	if len(a.closed) != 0 {
		t.Fatal("a control close was kept")
	}
}

func TestClosedListDropsTheOldest(t *testing.T) {
	client := startTestServer(t)
	a, _, _ := undoApp(t, client)
	var first *Pane
	for i := 0; i <= maxClosed; i++ {
		a.split(false)
		p := a.tab().Focus
		a.startTerminalCommand(p, 80, 24, []string{"sh", "-c", "sleep 30"})
		if first == nil {
			first = p
		}
		a.closePane(p, closeUser)
	}
	if len(a.closed) != maxClosed {
		t.Fatalf("kept %d, want %d", len(a.closed), maxClosed)
	}
	awaitSession(t, client, first.SID, false)
	a.endAllClosed()
	if len(a.closed) != 0 {
		t.Fatal("endAllClosed left items")
	}
}
