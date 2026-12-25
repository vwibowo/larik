package desktop

import (
	"encoding/json"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/pane"
	browserplugin "larik/internal/desktop/plugins/browser"
	databaseplugin "larik/internal/desktop/plugins/database"
	database "larik/internal/desktop/plugins/database/data"
	filesplugin "larik/internal/desktop/plugins/files"
	terminalplugin "larik/internal/desktop/plugins/terminal"
	"larik/internal/desktop/rex"
)

func moveTestApp(t *testing.T) (*App, []*Pane) {
	t.Helper()
	old := prefs
	prefs = defaultSettings()
	t.Cleanup(func() { prefs = old })
	a := &App{}
	a.newTab(t.TempDir())
	a.split(false)
	a.split(false)
	return a, a.tab().panes()
}

func checkMoveTree(t *testing.T, tab *Tab) {
	t.Helper()
	seen := map[*Pane]bool{}
	var walk func(*Node, *Node)
	walk = func(n, parent *Node) {
		if n == nil || n.Parent != parent {
			t.Fatalf("broken parent link at %p", n)
		}
		if n.Pane != nil {
			if n.A != nil || n.B != nil || n.Pane.Node != n || n.Pane.Tab != tab || seen[n.Pane] {
				t.Fatalf("broken pane leaf: %+v", n)
			}
			seen[n.Pane] = true
			return
		}
		if n.A == nil || n.B == nil || n.Ratio <= 0 || n.Ratio >= 1 {
			t.Fatalf("broken split: %+v", n)
		}
		walk(n.A, n)
		walk(n.B, n)
	}
	walk(tab.Root, nil)
	if len(seen) != len(tab.panes()) {
		t.Fatalf("duplicate pane in tree: %d", len(seen))
	}
}

func TestPaneDropZones(t *testing.T) {
	cases := []struct {
		x, y float32
		want paneDropPlace
	}{
		{0, 50, paneDropLeft}, {100, 50, paneDropRight},
		{50, 0, paneDropTop}, {50, 100, paneDropBottom},
		{50, 50, paneDropCenter}, {0, 0, paneDropLeft},
		{-1, 50, paneDropNone}, {101, 50, paneDropNone},
	}
	for _, tc := range cases {
		if got := paneDropAt(tc.x, tc.y, 100, 100); got != tc.want {
			t.Errorf("drop at %v,%v = %v, want %v", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestMovePaneEdgesAndSwap(t *testing.T) {
	for _, tc := range []struct {
		name  string
		place paneDropPlace
		want  []int
	}{
		{"left", paneDropLeft, []int{1, 0, 2}},
		{"right", paneDropRight, []int{1, 2, 0}},
		{"top", paneDropTop, []int{1, 0, 2}},
		{"bottom", paneDropBottom, []int{1, 2, 0}},
		{"swap", paneDropCenter, []int{2, 1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, ps := moveTestApp(t)
			if !a.movePane(ps[0], ps[2], tc.place) {
				t.Fatal("pane did not move")
			}
			got := a.tab().panes()
			for i, index := range tc.want {
				if got[i] != ps[index] {
					t.Fatalf("pane order = %v, want %v", got, tc.want)
				}
			}
			if a.tab().Focus != ps[2] || a.focusReq != ps[2] || !a.saveDue {
				t.Fatal("move changed focus or was not marked for save")
			}
			if tc.place == paneDropTop || tc.place == paneDropBottom {
				if !ps[2].Node.Parent.Vertical {
					t.Fatal("vertical dock did not make a vertical split")
				}
			}
			checkMoveTree(t, a.tab())
		})
	}
}

func TestMovePaneRejectsInvalidDrops(t *testing.T) {
	a, ps := moveTestApp(t)
	other := a.newTab(t.TempDir()).Focus
	a.active = 0
	for _, target := range []*Pane{nil, ps[0], other} {
		if a.movePane(ps[0], target, paneDropLeft) {
			t.Fatal("invalid target was accepted")
		}
	}
	if a.movePane(ps[0], ps[1], paneDropNone) {
		t.Fatal("outside drop was accepted")
	}
	a.tab().Zoom = ps[1]
	if a.movePane(ps[0], ps[1], paneDropCenter) {
		t.Fatal("zoomed tab accepted a move")
	}
	checkMoveTree(t, a.tab())
}

func TestMovePaneKeepsPluginStateAndSavedOrder(t *testing.T) {
	a, ps := moveTestApp(t)
	a.split(false)
	ps = a.tab().panes()
	files := filesplugin.NewState(t.TempDir())
	defer files.Close()
	db := databaseplugin.NewState()
	defer db.Close()
	instances := []pane.Instance{
		&terminalplugin.State{FontSize: 15},
		&browserplugin.State{Tabs: []*browserplugin.Tab{{URL: "https://example.com"}}},
		files,
		db,
	}
	for i, p := range ps {
		p.empty = false
		p.instance = instances[i]
	}
	ps[0].SID = "live-terminal"
	if !a.movePane(ps[0], ps[3], paneDropTop) || !a.movePane(ps[1], ps[2], paneDropCenter) {
		t.Fatal("plugin panes did not move")
	}
	checkMoveTree(t, a.tab())
	if ps[0].SID != "live-terminal" || ps[0].instance != instances[0] {
		t.Fatal("terminal session or plugin was replaced")
	}
	for i, p := range ps {
		if p.instance != instances[i] || p.closed {
			t.Fatalf("plugin %d was replaced or closed", i)
		}
	}
	raw, err := json.Marshal(a.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var saved savedLayout
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	var leaves []*savedNode
	var collect func(*savedNode)
	collect = func(n *savedNode) {
		if n.A == nil || n.B == nil {
			leaves = append(leaves, n)
			return
		}
		collect(n.A)
		collect(n.B)
	}
	collect(saved.Tabs[0].Root)
	if len(leaves) != 4 || !slices.EqualFunc(leaves, a.tab().panes(), func(s *savedNode, p *Pane) bool {
		return s.PaneID == p.ID && s.Kind == p.instance.Kind() && len(s.Data) > 0
	}) {
		t.Fatalf("saved layout lost moved pane IDs, kinds, or state: %+v", leaves)
	}
}

func TestDragPaneHandleMovesOnDrop(t *testing.T) {
	for _, kind := range []string{"empty", "terminal", "browser", "files", "database"} {
		t.Run(kind, func(t *testing.T) {
			sidebarTestPrefs(t)
			a := &App{dbStore: &databaseStore{profiles: map[string]database.ConnectionConfig{}}}
			a.newTab(t.TempDir())
			a.split(false)
			ps := a.tab().panes()
			target := ps[1]
			switch kind {
			case "terminal":
				target.empty, target.instance = false, &terminalplugin.State{FontSize: 13}
			case "browser":
				b := &browserplugin.State{Tabs: []*browserplugin.Tab{{}}}
				b.SelectTab(0)
				target.empty, target.instance = false, b
			case "files":
				f := filesplugin.NewState(t.TempDir())
				defer f.Close()
				target.empty, target.instance = false, f
			case "database":
				d := databaseplugin.NewState()
				defer d.Close()
				target.empty, target.instance = false, d
			}
			a.tab().setFocus(ps[0])
			a.focusReq = nil
			tt := ui.NewTester(a.view, 1000, 600)
			tt.Frame()
			handle, ok := tt.Find("Move pane")
			if !ok {
				t.Fatal("pane drag handle is missing")
			}
			bounds := target.bounds
			fromX, fromY := handle.X+handle.W/2, handle.Y+handle.H/2
			toX, toY := bounds.X+bounds.W/2, bounds.Y+bounds.H/2
			tt.Press(ui.Point{X: fromX, Y: fromY}, 0)
			tt.MoveTo(ui.Point{X: fromX + 12, Y: fromY + 10})
			tt.MoveTo(ui.Point{X: toX, Y: toY})
			tt.Release(ui.Point{X: toX, Y: toY})
			tt.Frame()
			if got := a.tab().panes(); got[0] != ps[1] || got[1] != ps[0] {
				t.Fatalf("drag did not swap panes over %s", kind)
			}
			checkMoveTree(t, a.tab())
		})
	}
}

func TestMoveLiveTerminalSurvivesLayoutRestore(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", filepath.Join(dir, "desktop"))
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
	info, err := client.Create(rex.CreateOptions{Dir: dir, Command: []string{"sh", "-c", "sleep 30"}, Env: os.Environ(), Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{client: client}
	a.newTab(dir)
	a.split(false)
	ps := a.tab().panes()
	terminal := ps[0]
	terminal.empty, terminal.SID, terminal.info = false, info.ID, info
	terminal.instance = &terminalplugin.State{FontSize: 15}
	a.tab().setFocus(terminal)
	if !a.movePane(terminal, ps[1], paneDropRight) {
		t.Fatal("terminal did not move")
	}
	if sessions, err := client.List(); err != nil || !hasLiveSession(sessions, info.ID) {
		t.Fatalf("moving ended the terminal session: %+v, %v", sessions, err)
	}
	raw, err := json.Marshal(a.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetLayout(raw); err != nil {
		t.Fatal(err)
	}
	restored := &App{client: client}
	if !restored.restore() {
		t.Fatal("moved layout did not restore")
	}
	got := restored.tab().panes()
	if len(got) != 2 || got[1].ID != terminal.ID || got[1].SID != info.ID || got[1].terminalState().FontSize != 15 || restored.tab().Focus != got[1] {
		t.Fatalf("moved terminal did not restore in place: %+v", got)
	}
	if sessions, err := client.List(); err != nil || !hasLiveSession(sessions, info.ID) {
		t.Fatalf("restoring ended the terminal session: %+v, %v", sessions, err)
	}
	restored.detachPanes()
}

// TestMovePaneKeys swaps the focused pane with its neighbor, as the Move
// Pane commands do, the focus going with it.
func TestMovePaneKeys(t *testing.T) {
	a, ps := moveTestApp(t)
	tab := a.tab()
	tt := ui.NewTester(a.view, 1200, 700)
	tab.setFocus(ps[0])
	a.focusReq = ps[0]
	tt.Frame()
	order := func() []*Pane { return tab.panes() }

	a.swapFocused(-1, 0) // already leftmost
	if got := order(); !slices.Equal(got, ps) {
		t.Fatalf("leftmost pane moved left: %v", got)
	}
	a.swapFocused(1, 0)
	tt.Frame()
	if got := order(); got[0] != ps[1] || got[1] != ps[0] || got[2] != ps[2] || tab.Focus != ps[0] {
		t.Fatalf("Move Pane Right: order %v, focus %p", got, tab.Focus)
	}
	cmdSwapRight.Run(a)
	tt.Frame()
	if got := order(); got[2] != ps[0] || tab.Focus != ps[0] {
		t.Fatalf("second Move Pane Right did not reach the end: %v", got)
	}
	checkMoveTree(t, tab)

	// Nothing above or below in a row of panes; nothing while zoomed.
	a.swapFocused(0, -1)
	a.swapFocused(0, 1)
	tab.Zoom = ps[0]
	a.swapFocused(-1, 0)
	if got := order(); got[2] != ps[0] {
		t.Fatalf("pane moved with no neighbor or while zoomed: %v", got)
	}
}

// TestDragPaneShowsTheZoneAsGlass holds a pane over another: the zone it
// would land in is a pane of glass, which follows the pointer to another
// zone and goes once the pane leaves.
func TestDragPaneShowsTheZoneAsGlass(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	a.newTab(t.TempDir())
	a.split(false)
	ps := a.tab().panes()
	a.tab().setFocus(ps[0])
	a.focusReq = nil
	tt := ui.NewTester(a.view, 1000, 600)
	tt.SetVibrancy(false)
	tt.Frame()
	handle, ok := tt.Find("Move pane")
	if !ok {
		t.Fatal("pane drag handle is missing")
	}
	b := ps[1].bounds
	from := ui.Point{X: handle.X + handle.W/2, Y: handle.Y + handle.H/2}
	pixel := func(x, y float32) [4]uint8 {
		c := tt.Image().RGBAAt(int(x), int(y))
		return [4]uint8{c.R, c.G, c.B, c.A}
	}
	// A point inside the right zone, away from its outline, and one in
	// the middle.
	right := ui.Point{X: b.X + b.W*0.875, Y: b.Y + b.H/2}
	middle := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	before := pixel(right.X, right.Y)

	tt.Press(from, 0)
	tt.MoveTo(ui.Point{X: from.X + 12, Y: from.Y + 10})
	tt.MoveTo(right)
	for range 12 {
		tt.Frame()
	}
	over := pixel(right.X, right.Y)
	if dir := os.Getenv("LARIK_DROP_SHOT"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "drop-right.png"))
		png.Encode(f, tt.Image())
		f.Close()
	}
	if over == before {
		t.Fatalf("the right zone shows nothing over it: %v", over)
	}
	tt.MoveTo(middle)
	for range 12 {
		tt.Frame()
	}
	if dir := os.Getenv("LARIK_DROP_SHOT"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "drop-center.png"))
		png.Encode(f, tt.Image())
		f.Close()
	}
	if pixel(right.X, right.Y) == over {
		t.Fatal("the glass stayed on the right zone")
	}
	tt.Release(middle)
	tt.Frame()
	if got := a.tab().panes(); got[0] != ps[1] || got[1] != ps[0] {
		t.Fatal("drop on the middle did not swap the panes")
	}
}
