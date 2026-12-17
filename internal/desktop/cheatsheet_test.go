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
	if !tt.HasText("Keyboard Shortcuts") || !tt.HasText("Split Right") || !tt.HasText("Change folder") {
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
	tt.TypeKey(0, ui.KeyT, "t")
	tt.Type("ab")
	if a.cheatQuery != "tab" || !a.tab().Focus.empty {
		t.Fatalf("typing in the filter: query %q, pane started %v", a.cheatQuery, !a.tab().Focus.empty)
	}
	if !tt.HasText("Close Tab") || tt.HasText("Split Right") {
		t.Fatal("filter tab kept the wrong rows")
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
