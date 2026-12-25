package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestCheatSheet(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1200, 800)
	cmdCheatSheet.Run(a)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Keyboard Shortcuts") || !tt.HasText("Split Right") || !tt.HasText("Move Divider") || !tt.HasText("Change folder") {
		t.Fatalf("cheat sheet missing rows: %v", tt.Texts())
	}
	if runtime.GOOS == "darwin" && !tt.HasText("⌥⇧⌘←→↑↓") {
		t.Fatal("Move pane is not one line on the arrows")
	}
	if dir := os.Getenv("LARIK_CHEAT_SHOT"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "cheat.png"))
		png.Encode(f, tt.Image())
		f.Close()
	}

	// The filter keeps matching rows; keys typed there open no pane.
	if !tt.Focused("Filter shortcuts") {
		t.Fatal("the filter does not have the focus")
	}
	tt.Type("t")
	tt.Type("ab")
	if a.cheatQuery != "tab" || !a.tab().Focus.empty {
		t.Fatalf("typing in the filter: query %q, pane started %v", a.cheatQuery, !a.tab().Focus.empty)
	}
	// Move Divider is a row of the sheet alone: Split Right is also the
	// pane header's button.
	if !tt.HasText("Close Tab") || tt.HasText("Move Divider") {
		t.Fatalf("filter tab kept the wrong rows: %v", tt.Texts())
	}

	// A rebound command shows its new key; one rebound arrow splits the line.
	prefs.Shortcuts = map[string]string{cmdSwapUp.Title: "CmdOrCtrl+Alt+Shift+K"}
	a.cheatQuery = "move pane"
	tt.Frame()
	if !tt.HasText("Move Pane Up") || !tt.HasText(shortcutLabel("CmdOrCtrl+Alt+Shift+K")) {
		t.Fatalf("rebound Move Pane Up not shown: %v", tt.Texts())
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.cheatOpen {
		t.Fatal("Escape did not close the cheat sheet")
	}
}

// The filter keeps the groups named by the query whole, and of the others
// the rows whose title or keys hold it, on every platform's keys.
func TestFilterCheatMatchesTitlesAndKeys(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	rows := func(q string) map[string]bool {
		got := map[string]bool{}
		for _, g := range filterCheat(a.cheatGroups(), q) {
			for _, r := range g.rows {
				got[r.title] = true
			}
		}
		return got
	}
	if got := rows("tab"); !got["Close Tab"] || !got["New Tab"] || got["Split Right"] || got["Move Divider"] {
		t.Errorf("tab: %v", got)
	}
	if got := rows("PANES"); !got["Split Right"] || !got["Move Divider"] || got["Close Tab"] {
		t.Errorf("panes, a group's name: %v", got)
	}
	if got := rows("  "); len(got) == 0 {
		t.Error("a blank query hid every row")
	}
}
