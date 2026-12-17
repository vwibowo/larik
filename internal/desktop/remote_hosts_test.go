//go:build !windows

package desktop

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/rex"
)

// startServerAt runs a session server keeping its state in dir, as
// another machine's would, and connects to it on its own socket.
func startServerAt(t *testing.T, dir string) (*rex.Client, func() (net.Conn, error)) {
	t.Helper()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	sock := rex.SocketPath()
	done := make(chan error, 1)
	go func() { done <- rex.Serve() }()
	dial := func() (net.Conn, error) { return net.Dial("unix", sock) }
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := dial()
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session server did not start: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	client, err := rex.ConnectWith(dial)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Shutdown()
		client.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("session server did not stop")
		}
	})
	return client, dial
}

func terminalSIDs(a *App) []string {
	var sids []string
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.SID != "" {
				sids = append(sids, p.SID)
			}
		}
	}
	return sids
}

// TestSwitchMachineKeepsEachMachinesTabs switches the window between two
// session servers, as this machine and another: each keeps its own tabs
// and running sessions, and switching back attaches to them again.
func TestSwitchMachineKeepsEachMachinesTabs(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", t.TempDir()) // no ~/.ssh/config hosts
	local, _ := startServerAt(t, filepath.Join(base, "a"))
	boxServer, dialBox := startServerAt(t, filepath.Join(base, "b"))

	old, oldConnect := prefs, connectMachine
	t.Cleanup(func() { prefs, connectMachine, remoteHome = old, oldConnect, "" })
	prefs = defaultSettings()
	prefs.Machines = validMachines([]machine{{Name: "Box", Target: "me@box"}})
	connects := 0
	connectMachine = func(m machine) (*rex.Client, *rex.Tunnel, error) {
		connects++
		c, err := rex.ConnectWith(dialBox)
		return c, nil, err
	}

	hello, err := local.Hello()
	if err != nil {
		t.Fatal(err)
	}
	a := &App{client: local, hello: hello}
	a.adoptLocal(local, hello)
	a.newTab(t.TempDir())
	a.startTerminalCommand(a.tab().Focus, 80, 24, []string{"sh", "-c", "sleep 30"})
	sidA := a.tab().Focus.SID
	if sidA == "" || a.isRemote() || !a.paneOffered("files") {
		t.Fatalf("local window: sid %q remote %v", sidA, a.isRemote())
	}

	box := "manual:me@box"
	if ms := a.machines(); len(ms) != 2 || ms[1].ID != box || ms[1].Name != "Box" {
		t.Fatalf("machines = %+v", ms)
	}
	a.switchMachine(box)
	deadline := time.Now().Add(3 * time.Second)
	for a.current != box {
		if time.Now().After(deadline) {
			state, msg := a.hostState(box)
			t.Fatalf("did not switch: state %v %s", state, msg)
		}
		time.Sleep(10 * time.Millisecond)
		a.runPosted()
	}
	if !a.isRemote() || a.paneOffered("files") || a.paneOffered("database") || !a.paneOffered("terminal") {
		t.Fatal("files and database panes are offered on another machine")
	}
	if len(a.tabs) != 1 || len(terminalSIDs(a)) != 0 {
		t.Fatalf("another machine with no layout opens one new pane, got %d tabs, sids %v", len(a.tabs), terminalSIDs(a))
	}
	if got := a.tab().Focus.startDir; got != hello.Host.Home {
		// Both servers run here, so the other machine's home is ours.
		t.Fatalf("new pane starts in %q, want the machine's home %q", got, hello.Host.Home)
	}
	a.startTerminalCommand(a.tab().Focus, 80, 24, []string{"sh", "-c", "sleep 30"})
	sidB := a.tab().Focus.SID
	if sidB == "" {
		t.Fatal("no session on the other machine")
	}
	awaitSession(t, local, sidA, true) // this machine's program runs on

	a.switchMachine(localMachine)
	if a.current != localMachine || a.isRemote() || remoteHome != "" {
		t.Fatal("did not switch back at once to a connected machine")
	}
	if got := terminalSIDs(a); !slices.Equal(got, []string{sidA}) {
		t.Fatalf("this machine's panes = %v, want %v", got, []string{sidA})
	}
	a.switchMachine(box)
	if a.current != box {
		t.Fatal("did not switch at once to a machine still connected")
	}
	if got := terminalSIDs(a); !slices.Equal(got, []string{sidB}) {
		t.Fatalf("the other machine's panes = %v, want %v", got, []string{sidB})
	}
	if connects != 1 {
		t.Fatalf("connected %d times, want once", connects)
	}

	// Disconnect from the active machine with the picker, then from the
	// background after reconnecting. Both actions leave its program running.
	tt := ui.NewTester(a.view, 1100, 800)
	for _, background := range []bool{false, true} {
		if background {
			a.switchMachine(localMachine)
		}
		client := a.hosts[box].client
		a.toggleMachines()
		tt.Frame()
		tt.Frame()
		if _, ok := tt.Find("Disconnect Box"); !ok {
			t.Fatalf("disconnect action missing (background=%v)", background)
		}
		if background {
			if err := tt.Click("Disconnect Box"); err != nil {
				t.Fatal(err)
			}
		} else {
			tt.Key(0, ui.KeyTab)
			tt.Key(0, ui.KeyEnter)
		}
		a.runPosted()
		if a.current != localMachine || !slices.Equal(terminalSIDs(a), []string{sidA}) {
			t.Fatalf("disconnect changed the local layout: %q %v", a.current, terminalSIDs(a))
		}
		if a.hostOpen != background {
			t.Fatalf("picker open=%v after disconnect (background=%v)", a.hostOpen, background)
		}
		switch state, _ := a.hostState(box); state {
		case connDisconnecting:
			a.switchMachine(box) // ignored until cleanup has finished
		case connDisconnected:
		default:
			t.Fatalf("disconnect click left state %v (background=%v)", state, background)
		}
		deadline := time.Now().Add(3 * time.Second)
		for state, _ := a.hostState(box); state != connDisconnected; state, _ = a.hostState(box) {
			if time.Now().After(deadline) {
				t.Fatalf("disconnect did not finish: state %v", state)
			}
			time.Sleep(10 * time.Millisecond)
			a.runPosted()
		}
		select {
		case <-client.Closed():
		case <-time.After(3 * time.Second):
			t.Fatal("Desktop client remained connected")
		}
		if a.err != "" || a.lost != "" || len(a.machines()) != 2 {
			t.Fatalf("disconnect changed the machine list or reported a lost connection: %q %q", a.err, a.lost)
		}
		awaitSession(t, boxServer, sidB, true)
		if background {
			tt.Frame()
			if !tt.HasText("Disconnected") {
				t.Fatal("picker did not show the disconnected state")
			}
			break
		}

		a.switchMachine(box)
		deadline = time.Now().Add(3 * time.Second)
		for a.current != box {
			if time.Now().After(deadline) {
				t.Fatal("did not reconnect")
			}
			time.Sleep(10 * time.Millisecond)
			a.runPosted()
		}
		if connects != 2 || !slices.Equal(terminalSIDs(a), []string{sidB}) {
			t.Fatalf("reconnected %d times with panes %v, want two total connections and pane %s", connects, terminalSIDs(a), sidB)
		}
	}
}

func TestSwitchMachineReportsAFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	local := startTestServer(t)
	old, oldConnect := prefs, connectMachine
	t.Cleanup(func() { prefs, connectMachine = old, oldConnect })
	prefs = defaultSettings()
	prefs.Machines = validMachines([]machine{{Target: "nowhere"}})
	connectMachine = func(machine) (*rex.Client, *rex.Tunnel, error) {
		return nil, nil, os.ErrNotExist
	}
	hello, _ := local.Hello()
	a := &App{client: local, hello: hello}
	a.adoptLocal(local, hello)
	a.switchMachine("manual:nowhere")
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.runPosted()
		if state, _ := a.hostState("manual:nowhere"); state == connFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failure not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.current != localMachine || a.switching != "" {
		t.Fatalf("window left this machine: current %q switching %q", a.current, a.switching)
	}
}

func TestSSHConfigHosts(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o700)
	os.WriteFile(filepath.Join(dir, "config"), []byte(`# mine
Host github.com
  User git
Host home_server ssh_linux
  HostName 10.0.0.2
Host *.internal !bad box?
Host=eq-host
Include conf.d/*
`), 0o600)
	os.WriteFile(filepath.Join(dir, "conf.d", "work"), []byte("Host work-box \"quoted\"\nInclude ../config\n"), 0o600)
	got := sshConfigHosts(filepath.Join(dir, "config"))
	want := []string{"home_server", "ssh_linux", "eq-host", "work-box", "quoted"}
	if !slices.Equal(got, want) {
		t.Fatalf("hosts = %v, want %v", got, want)
	}
}

func TestValidMachines(t *testing.T) {
	got := validMachines([]machine{
		{Target: "me@box", LarikPath: "~/bin/larik"},
		{Target: "me@box"},                       // duplicate
		{Target: "-oProxyCommand=x"},             // an option, not a host
		{Target: "a;b"},                          // shell
		{Target: "pi", LarikPath: "$(rm -rf ~)"}, // path dropped
	})
	if len(got) != 2 || got[0].ID != "manual:me@box" || got[0].Name != "me@box" || got[0].LarikPath != "~/bin/larik" || got[1].LarikPath != "" {
		t.Fatalf("validMachines = %+v", got)
	}
}

// onBox starts a window on this machine with one running session, then
// switches it to "Box", served by dialBox, with a running session there.
func onBox(t *testing.T, local *rex.Client, dialBox func() (net.Conn, error)) (a *App, box, sidA, sidB string) {
	t.Helper()
	old, oldConnect := prefs, connectMachine
	t.Cleanup(func() { prefs, connectMachine, remoteHome = old, oldConnect, "" })
	prefs = defaultSettings()
	prefs.Machines = validMachines([]machine{{Name: "Box", Target: "me@box"}})
	connectMachine = func(m machine) (*rex.Client, *rex.Tunnel, error) {
		c, err := rex.ConnectWith(dialBox)
		return c, nil, err
	}
	hello, err := local.Hello()
	if err != nil {
		t.Fatal(err)
	}
	a = &App{client: local, hello: hello}
	a.adoptLocal(local, hello)
	a.newTab(t.TempDir())
	a.startTerminalCommand(a.tab().Focus, 80, 24, []string{"sh", "-c", "sleep 30"})
	sidA = a.tab().Focus.SID
	box = "manual:me@box"
	a.switchMachine(box)
	waitFor(t, a, func() bool { return a.current == box }, "switch to Box")
	a.startTerminalCommand(a.tab().Focus, 80, 24, []string{"sh", "-c", "sleep 30"})
	sidB = a.tab().Focus.SID
	if sidA == "" || sidB == "" {
		t.Fatalf("sessions %q %q", sidA, sidB)
	}
	return a, box, sidA, sidB
}

func waitFor(t *testing.T, a *App, done func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting to %s (current %q, err %q)", what, a.current, a.err)
		}
		time.Sleep(10 * time.Millisecond)
		a.runPosted()
	}
}

// TestRemoteShutdownReturnsToThisComputer: when the other machine shuts
// down, its sessions ending with it, the window goes back to this
// computer's panes and says so, rather than closing.
func TestRemoteShutdownReturnsToThisComputer(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	local, _ := startServerAt(t, filepath.Join(base, "a"))
	boxServer, dialBox := startServerAt(t, filepath.Join(base, "b"))
	a, box, sidA, _ := onBox(t, local, dialBox)

	boxServer.Shutdown() // as the machine restarting
	waitFor(t, a, func() bool { return a.current == localMachine }, "return to this computer")
	if len(a.tabs) == 0 || !slices.Equal(terminalSIDs(a), []string{sidA}) {
		t.Fatalf("this computer's panes = %v, want %v", terminalSIDs(a), []string{sidA})
	}
	if a.lost != box || !strings.Contains(a.err, "Box") {
		t.Fatalf("lost %q, banner %q", a.lost, a.err)
	}
}

// TestLostConnectionKeepsRemotePanes: when only the connection drops, the
// window goes back to this computer, and Reconnect brings the other
// machine's running session back.
func TestLostConnectionKeepsRemotePanes(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	local, _ := startServerAt(t, filepath.Join(base, "a"))
	_, dialBox := startServerAt(t, filepath.Join(base, "b"))
	a, box, sidA, sidB := onBox(t, local, dialBox)

	a.saveNow()                 // as the window's regular save does
	a.hosts[box].client.Close() // the connection drops; Box runs on
	waitFor(t, a, func() bool { return a.current == localMachine }, "return to this computer")
	if !slices.Equal(terminalSIDs(a), []string{sidA}) || a.lost != box || !strings.Contains(a.err, "Lost the connection to Box") {
		t.Fatalf("panes %v, lost %q, banner %q", terminalSIDs(a), a.lost, a.err)
	}

	a.reconnect()
	waitFor(t, a, func() bool { return a.current == box }, "reconnect to Box")
	if got := terminalSIDs(a); !slices.Equal(got, []string{sidB}) {
		t.Fatalf("Box's panes after reconnect = %v, want %v", got, []string{sidB})
	}
	if a.lost != "" {
		t.Fatalf("lost still %q", a.lost)
	}
	a.hosts[box].client.Close()
}
