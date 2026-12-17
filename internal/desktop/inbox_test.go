//go:build !windows

package desktop

import (
	"bytes"
	"image/png"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestTrayWatchesMachinesWithoutAWindow runs two session servers as this
// machine and another. With the window on neither, an agent on the other
// machine that waits and then finishes reaches the inbox and is notified
// once each time; showing that machine again hands the result to its pane.
func TestTrayWatchesMachinesWithoutAWindow(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	local, _ := startServerAt(t, filepath.Join(base, "a"))
	boxClient, _ := startServerAt(t, filepath.Join(base, "b"))

	old, oldNotify := prefs, showNotification
	t.Cleanup(func() { prefs, showNotification, remoteHome = old, oldNotify, "" })
	prefs = defaultSettings()
	var mu sync.Mutex
	var notes []string
	showNotification = func(title, body string) {
		mu.Lock()
		notes = append(notes, title+" | "+body)
		mu.Unlock()
	}
	noted := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), notes...)
	}

	helloA, _ := local.Hello()
	helloB, _ := boxClient.Hello()
	a := &App{client: local, hello: helloA}
	a.adoptLocal(local, helloA)
	box := &hostConn{m: machine{ID: "manual:me@box", Name: "Box", Target: "me@box", Manual: true}, client: boxClient, hello: helloB, state: connReady}
	a.hosts[box.m.ID] = box
	a.startWatch(box)

	// On the other machine, an agent that waits for the user in a moment,
	// then finishes, under a wrapper that reports working all along.
	a.showMachine(box)
	script := `printf '\033]7501;id=w:app=run:state=working\007'; sleep 2; printf '\033]7501;id=t:app=claude:state=blocked:kind=permission\007'; sleep 1.2; ` +
		`printf '\033]7501;id=t:app=claude:state=done:msg=YWxsIHRlc3RzIHBhc3M=\007'; sleep 30`
	a.startTerminalCommand(a.tab().Focus, 80, 24, []string{"sh", "-c", script})
	sid := a.tab().Focus.SID
	a.showMachine(a.hosts[localMachine]) // the window looks elsewhere

	until := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				items, _ := a.inbox()
				t.Fatalf("timed out waiting for %s; inbox %+v, notes %q", what, items, noted())
			}
			time.Sleep(20 * time.Millisecond)
			a.runPosted()
		}
	}
	has := func(kind trayKind) bool {
		items, _ := a.inbox()
		for _, it := range items {
			if it.kind == kind && it.sid == sid && it.machine == box.m.ID {
				return true
			}
		}
		return false
	}
	until("waiting", func() bool { return has(trayWaiting) })
	if n := noted(); len(n) != 1 || !strings.HasPrefix(n[0], "Claude Code needs you on Box") {
		t.Fatalf("notes = %q", n)
	}
	until("finished", func() bool { return has(trayUnread) && !has(trayWaiting) })
	if n := noted(); len(n) != 2 || !strings.HasPrefix(n[1], "Claude Code finished on Box") || !strings.Contains(n[1], "all tests pass") {
		t.Fatalf("notes = %q", n)
	}

	// Showing the machine again: the pane takes the result as unread.
	a.showMachine(box)
	var pane *Pane
	for _, tab := range a.tabs {
		for _, p := range tab.panes() {
			if p.SID == sid {
				pane = p
			}
		}
	}
	if pane == nil || !pane.attention {
		t.Fatalf("pane of %s not marked unread after the hand-off", sid)
	}
	if len(box.watch.unseen) != 0 {
		t.Fatalf("unseen kept after the hand-off: %v", box.watch.unseen)
	}
	time.Sleep(1200 * time.Millisecond)
	a.runPosted()
	if n := noted(); len(n) != 2 {
		t.Fatalf("notified again: %q", n)
	}
	boxClient.Kill(sid)
}

func TestTrayIconAndSignature(t *testing.T) {
	plain, dotted := trayIcon(false, false), trayIcon(true, true)
	for _, b := range [][]byte{plain, dotted} {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil || img.Bounds().Dx() != 36 || img.Bounds().Dy() != 36 {
			t.Fatalf("tray icon: %v %v", err, img.Bounds())
		}
	}
	img, _ := png.Decode(bytes.NewReader(dotted))
	if r, g, _, al := img.At(29, 7).RGBA(); al == 0 || r < g {
		t.Fatal("no orange dot on the icon that needs attention")
	}
	if bytes.Equal(plain, dotted) {
		t.Fatal("the icons with and without the dot are the same")
	}

	t.Setenv("HOME", t.TempDir())
	a := &App{tray: &trayState{}, current: localMachine}
	items := []trayItem{{machine: localMachine, sid: "s1", kind: trayWaiting, title: "Claude Code needs you", detail: "~/larik"}}
	if a.traySignature(items, 1) != a.traySignature(items, 1) {
		t.Fatal("signature changes with nothing changed")
	}
	if a.traySignature(items, 1) == a.traySignature(items, 2) || a.traySignature(items, 1) == a.traySignature(nil, 1) {
		t.Fatal("signature misses a change")
	}
	if got := trayToolTip(items, 2); got != "Larik Desktop — 1 waiting on you, 2 working" {
		t.Fatalf("tooltip = %q", got)
	}
	if menu := a.trayMenu(items, 2).Items(); len(menu) < 6 || menu[0].Label != "Waiting on You" || menu[1].Label != "Claude Code needs you" || menu[1].Subtitle != "~/larik" {
		t.Fatalf("menu = %+v", menu)
	}
}
