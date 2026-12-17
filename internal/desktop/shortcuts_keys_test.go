package desktop

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestShortcutModifierCapture(t *testing.T) {
	for _, tc := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want string
	}{
		{ui.Alt, ui.KeyJ, "Alt+J"},
		{ui.Alt | ui.Shift, ui.KeyK, "Alt+Shift+K"},
		{ui.Super, ui.KeyJ, map[bool]string{true: "CmdOrCtrl+J", false: "Super+J"}[runtime.GOOS == "darwin"]},
	} {
		acc, err := capturedShortcut(tc.mods, tc.key)
		if err != nil || acc != tc.want {
			t.Fatalf("capture %v: %q, %v; want %q", tc.mods, acc, err, tc.want)
		}
		mods, key, ok := parseCustomShortcut(acc)
		if !ok || mods != tc.mods || key != tc.key {
			t.Fatalf("parse %q: %v, %v, %v", acc, mods, key, ok)
		}
	}
}

func TestShortcutRecorderAcceptsAlt(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	tt := ui.NewTester(a.settingsView, 920, 630)
	if err := tt.Click("Keyboard Shortcuts"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Change shortcut for New Tab"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Alt|ui.Shift, ui.KeyJ)
	if got := prefs.Shortcuts["New Tab"]; got != "Alt+Shift+J" {
		t.Fatalf("recorded %q", got)
	}
}

// stubFolder answers the folder picker with dir, and counts the asks.
func stubFolder(t *testing.T, dir string) *int {
	t.Helper()
	asks := 0
	old := askFolder
	askFolder = func(_ *App, _, _ string, then func(string)) {
		asks++
		then(dir)
	}
	t.Cleanup(func() { askFolder = old })
	return &asks
}

func TestEmptyPaneOChangesFolder(t *testing.T) {
	sidebarTestPrefs(t)
	dir := t.TempDir()
	asks := stubFolder(t, dir)
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1100, 800)
	if !tt.HasText("O to change folder") {
		t.Fatal("empty pane does not show the O hint")
	}
	tt.Key(0, ui.KeyO)
	tt.Frame()
	if *asks != 1 || a.tab().Focus.startDir != dir {
		t.Fatalf("O asked %d times, folder %q, want %q", *asks, a.tab().Focus.startDir, dir)
	}

	// Not while the palette or the machine popover has the keys.
	a.openPalette()
	tt.Frame()
	tt.Key(0, ui.KeyO)
	tt.Frame()
	a.paletteOpen = false
	a.hostOpen = true
	tt.Frame()
	tt.Key(0, ui.KeyO)
	tt.Frame()
	if *asks != 1 {
		t.Fatalf("O asked for a folder while another control had the keys: %d", *asks)
	}
	a.hostOpen = false

	// Nor on another machine, whose disk the picker does not show.
	a.current = "manual:box"
	tt.Frame()
	if tt.HasText("O to change folder") {
		t.Fatal("remote empty pane shows the O hint")
	}
	tt.Key(0, ui.KeyO)
	tt.Frame()
	if *asks != 1 {
		t.Fatal("O asked for a folder on another machine")
	}
}

func TestOpenFolderOpensTabFromBusyPane(t *testing.T) {
	sidebarTestPrefs(t)
	dir := t.TempDir()
	stubFolder(t, dir)
	a := &App{}
	tab := a.newTab(t.TempDir())
	tab.Focus.empty = false
	a.openFolder()
	if len(a.tabs) != 2 || a.tab().Focus.startDir != dir || !a.tab().Focus.empty {
		t.Fatalf("Open Folder from a busy pane: %d tabs, folder %q", len(a.tabs), a.tab().Focus.startDir)
	}
	// From an empty pane it changes that pane's folder instead.
	other := t.TempDir()
	stubFolder(t, other)
	a.openFolder()
	if len(a.tabs) != 2 || a.tab().Focus.startDir != other {
		t.Fatalf("Open Folder from an empty pane: %d tabs, folder %q", len(a.tabs), a.tab().Focus.startDir)
	}
}

func TestSearchPanesShowsSidebarAndFocusesSearch(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1000, 600)
	a.toggleSidebar()
	tt.Frame()
	if !prefs.SidebarHidden {
		t.Fatal("Toggle Sidebar did not hide it")
	}
	a.searchPanes()
	tt.Frame()
	tt.Frame()
	if prefs.SidebarHidden || !tt.Focused("Search tabs and panes") {
		t.Fatalf("search: hidden=%v focused=%v", prefs.SidebarHidden, tt.Focused("Search tabs and panes"))
	}
	// Escape on an empty search gives the pane the focus back.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.Focused("Search tabs and panes") {
		t.Fatal("Escape on an empty search kept the focus there")
	}

	// Too narrow for the sidebar, it opens the palette.
	tt.SetSize(700, 600)
	a.searchPanes()
	if !a.paletteOpen {
		t.Fatal("narrow window did not open the palette")
	}
}

func TestMachinesPopoverKeys(t *testing.T) {
	sidebarTestPrefs(t)
	t.Setenv("HOME", t.TempDir())
	box := machine{ID: "manual:box", Name: "box", Target: "box"}
	prefs.Machines = []machine{box}
	a := &App{hosts: map[string]*hostConn{box.ID: {m: box, state: connConnecting}}}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1100, 800)
	a.toggleMachines()
	tt.Frame()
	tt.Frame()
	if !a.hostOpen || !tt.HasText("Hosts of ~/.ssh/config are listed. Machines are reached with your ssh keys or agent, and need larik installed. 1\u2060–\u20609 switch · N adds · Esc closes") {
		t.Fatal("Machines… did not open the popover")
	}
	tt.Key(0, ui.KeyN)
	tt.Frame()
	if !a.addingMachine {
		t.Fatal("N did not start adding a machine")
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.addingMachine || !a.hostOpen {
		t.Fatalf("Escape in the form: adding=%v open=%v", a.addingMachine, a.hostOpen)
	}
	tt.Frame()
	tt.Key(0, ui.Key2)
	tt.Frame()
	if a.hostOpen || a.switching != box.ID {
		t.Fatalf("2 did not switch: open=%v switching=%q", a.hostOpen, a.switching)
	}
	a.switching = ""
	a.toggleMachines()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.hostOpen {
		t.Fatal("Escape did not close the popover")
	}
}

// TestCommandShortcutsAreUnique keeps a new default shortcut from taking
// one another command has.
func TestCommandShortcutsAreUnique(t *testing.T) {
	accels, others := map[string]string{}, map[shortcut]string{}
	for _, cmd := range commands {
		if cmd.Accel != "" {
			if prev, ok := accels[cmd.Accel]; ok {
				t.Errorf("%s and %s both use %s", prev, cmd.Title, cmd.Accel)
			}
			accels[cmd.Accel] = cmd.Title
		}
		if runtime.GOOS == "darwin" && cmd.Other != (shortcut{}) {
			if prev, ok := others[cmd.Other]; ok {
				t.Errorf("%s and %s both use %s", prev, cmd.Title, cmd.Other)
			}
			others[cmd.Other] = cmd.Title
		}
	}
}

func TestShortcutCaptureKeepsTerminalControlKeysOnMac(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Control is the primary modifier elsewhere")
	}
	for _, mods := range []ui.Modifiers{ui.Ctrl, ui.Ctrl | ui.Shift} {
		if acc, err := capturedShortcut(mods, ui.KeyC); err == nil {
			t.Errorf("capture %v+C = %q, want an error", mods, acc)
		}
	}
	if acc, err := capturedShortcut(ui.Ctrl|ui.Alt, ui.KeyC); err != nil || acc != "Ctrl+Alt+C" {
		t.Errorf("capture Ctrl+Alt+C = %q, %v", acc, err)
	}
}
