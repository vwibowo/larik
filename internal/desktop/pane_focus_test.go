package desktop

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	databasepane "larik/internal/desktop/plugins/database"
	database "larik/internal/desktop/plugins/database/data"
	filespane "larik/internal/desktop/plugins/files"
)

func focusTestApp(p *Pane) (*App, *Tab) {
	t := &Tab{ID: 1, Root: &Node{ID: 2, Pane: p}, Focus: p}
	p.ID, p.Tab, p.Node = 3, t, t.Root
	return &App{tabs: []*Tab{t}, focusReq: p, focusedWin: true}, t
}

func TestActivePaneBorder(t *testing.T) {
	p := &Pane{}
	a, tab := focusTestApp(p)
	other := &Pane{}
	for _, palette := range []*colors{&lightColors, &darkColors} {
		if got := a.paneBorder(palette, tab, p); got != palette.focusBorder {
			t.Fatalf("active border = %#v", got)
		}
		if got := a.paneBorder(palette, tab, other); got != palette.cardBorder {
			t.Fatalf("inactive border = %#v", got)
		}
		a.focusedWin = false
		if got := a.paneBorder(palette, tab, p); got.A >= palette.focusBorder.A {
			t.Fatalf("blurred pane border is not dimmed: %#v", got)
		}
		a.focusedWin = true
		a.paletteOpen = true
		if got := a.paneBorder(palette, tab, p); got.A >= palette.focusBorder.A {
			t.Fatalf("palette did not dim pane border: %#v", got)
		}
		a.paletteOpen = false
	}
}

func TestDatabasePaneFocusOpensSQLAndTypes(t *testing.T) {
	d := databasepane.NewState()
	defer d.Close()
	d.Profile = "sample"
	p := &Pane{instance: d}
	a, _ := focusTestApp(p)
	a.dbStore = &databaseStore{profiles: map[string]database.ConnectionConfig{"sample": {Driver: "sqlite"}}}
	a.ensureDatabaseEditor(p)
	d.SQL.Buffer.Set("SELECT ")
	d.SQL.Select(len("SELECT "), len("SELECT "))
	d.EditorCollapsed = true
	tt := ui.NewTester(func() { a.databaseView(p, 1) }, 1100, 600)
	if d.EditorCollapsed || !tt.Focused("SQL query") || a.focusReq != nil {
		t.Fatalf("SQL focus handoff failed: collapsed=%v focused=%v request=%v", d.EditorCollapsed, tt.Focused("SQL query"), a.focusReq)
	}
	tt.Type("1")
	if got := d.SQL.Buffer.String(); got != "SELECT 1" {
		t.Fatalf("typing went outside SQL editor: %q", got)
	}
}

func TestDatabasePaneFocusUsesVisibleControlWithoutConnection(t *testing.T) {
	d := databasepane.NewState()
	defer d.Close()
	p := &Pane{instance: d}
	a, _ := focusTestApp(p)
	a.dbStore = &databaseStore{profiles: map[string]database.ConnectionConfig{}}
	tt := ui.NewTester(func() { a.databaseView(p, 1) }, 900, 500)
	if !tt.Focused("Database connection") || !d.EditorCollapsed {
		t.Fatalf("unconnected pane did not focus connection chooser: focused=%v collapsed=%v", tt.Focused("Database connection"), d.EditorCollapsed)
	}
	d.Editing = true
	a.focusReq = p
	tt.Frame()
	tt.Type("analytics")
	if d.DraftName != "analytics" || !tt.Focused("Connection name") {
		t.Fatalf("connection form did not focus name: %q", d.DraftName)
	}
}

func TestFilesPaneFocusesSelectedTreeItem(t *testing.T) {
	root := t.TempDir()
	first, second := filepath.Join(root, "first.txt"), filepath.Join(root, "second.txt")
	f := filespane.NewState(root)
	defer f.Close()
	f.Dirs[root] = &filespane.Directory{Loaded: true, Entries: []filespane.Entry{{Path: first}, {Path: second}}}
	f.Selected = first
	p := &Pane{instance: f}
	a, _ := focusTestApp(p)
	tt := ui.NewTester(func() { a.filesView(p, 1) }, 900, 550)
	if !tt.Focused("first.txt") || a.focusReq != nil {
		t.Fatalf("Files tree was not focused: focused=%v request=%v", tt.Focused("first.txt"), a.focusReq)
	}
	tt.Key(0, ui.KeyDown)
	if !tt.Focused("second.txt") {
		t.Fatal("Down did not move keyboard focus to the next file")
	}
}

func TestFilesPaneFocusWaitsForTreeRows(t *testing.T) {
	root := t.TempDir()
	f := filespane.NewState(root)
	defer f.Close()
	f.Dirs[root] = &filespane.Directory{Loading: true}
	p := &Pane{instance: f}
	a, _ := focusTestApp(p)
	tt := ui.NewTester(func() { a.filesView(p, 1) }, 900, 550)
	if !f.FocusTreePending || a.focusReq != nil {
		t.Fatalf("loading tree lost focus request: pending=%v request=%v", f.FocusTreePending, a.focusReq)
	}
	f.Dirs[root] = &filespane.Directory{Loaded: true, Entries: []filespane.Entry{{Path: filepath.Join(root, "loaded.txt")}}}
	tt.Frame()
	if !tt.Focused("loaded.txt") || f.FocusTreePending {
		t.Fatalf("loaded tree did not receive focus: focused=%v pending=%v", tt.Focused("loaded.txt"), f.FocusTreePending)
	}
}

func TestFilesInstanceClosesWithPane(t *testing.T) {
	root := t.TempDir()
	a := &App{}
	tab := a.newTab(root)
	p := tab.Focus
	a.startFiles(p)
	f := p.filesState()
	if f == nil || p.instance.Kind() != "files" {
		t.Fatal("Files pane has no plugin instance")
	}
	a.closePane(p, closeExit)
	select {
	case <-f.Ctx.Done():
	default:
		t.Fatal("closing the pane left Files work running")
	}
}

func TestRestartShellLeavesOtherPaneKindsAlone(t *testing.T) {
	root := t.TempDir()
	a := &App{}
	tab := a.newTab(root)
	p := tab.Focus
	a.startFiles(p)
	a.restartFocused()
	if tab.Focus != p || p.closed || p.filesState() == nil {
		t.Fatal("Restart Shell changed a Files pane")
	}
}

func TestBlankBrowserFocusesAddress(t *testing.T) {
	p := &Pane{instance: &browserPane{Current: &browserTab{}}}
	a, tab := focusTestApp(p)
	tt := ui.NewTester(func() { a.browserView(colorsOf(), tab, p) }, 800, 500)
	tt.Type("example.com")
	if p.browserState().Address != "example.com" || a.focusReq != nil {
		t.Fatalf("blank browser did not focus address: address=%q request=%v", p.browserState().Address, a.focusReq)
	}
}

func TestChooserFocusesFirstChoice(t *testing.T) {
	p := &Pane{empty: true}
	a, tab := focusTestApp(p)
	tt := ui.NewTester(func() { a.emptyPaneView(colorsOf(), tab, p) }, 800, 600)
	if !tt.Focused("Open Terminal") || a.focusReq != nil {
		t.Fatalf("chooser did not focus Terminal: focused=%v request=%v", tt.Focused("Open Terminal"), a.focusReq)
	}
}

// TestDatabaseSwitchingConnectionsKeepsDrawing switches connections while
// the results show, as saving a new connection does: the results' views
// are emptied for the new one and the next frames must still draw them.
func TestDatabaseSwitchingConnectionsKeepsDrawing(t *testing.T) {
	d := databasepane.NewState()
	defer d.Close()
	d.Profile = "first"
	p := &Pane{instance: d}
	a, _ := focusTestApp(p)
	a.dbStore = &databaseStore{profiles: map[string]database.ConnectionConfig{
		"first": {Driver: "sqlite"}, "second": {Driver: "sqlite"},
	}}
	a.ensureDatabaseEditor(p)
	tt := ui.NewTester(func() { a.databaseView(p, 1) }, 1100, 600)
	tt.Frame()
	a.databaseSwitchProfile(p, "second")
	tt.Frame()
	tt.Frame()
	if d.Profile != "second" || d.CurrentResult().Selection == nil {
		t.Fatalf("after switching: profile %q selection %v", d.Profile, d.CurrentResult().Selection)
	}
}

// TestDatabaseSavingAConnectionKeepsDrawing saves a new connection from the
// form while the results show: the results are emptied for it, and the
// next frames must still draw them.
func TestDatabaseSavingAConnectionKeepsDrawing(t *testing.T) {
	sidebarTestPrefs(t)
	dir := t.TempDir()
	d := databasepane.NewState()
	defer d.Close()
	p := &Pane{instance: d}
	a, _ := focusTestApp(p)
	a.dbStore = &databaseStore{path: filepath.Join(dir, "connections.json"), profiles: map[string]database.ConnectionConfig{}}
	a.ensureDatabaseEditor(p)
	tt := ui.NewTester(func() { a.databaseView(p, 1) }, 1100, 600)
	tt.Frame()
	d.Editing, d.DraftName, d.DraftDriver, d.DraftValue = true, "t", "sqlite", filepath.Join(dir, "t.db")
	a.databaseSaveProfile(p)
	tt.Frame()
	tt.Frame()
	if d.Profile != "t" || d.CurrentResult().Selection == nil {
		t.Fatalf("after saving: profile %q status %q selection %v", d.Profile, d.Status, d.CurrentResult().Selection)
	}
}
