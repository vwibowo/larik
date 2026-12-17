package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPaletteWithEmptyPane(t *testing.T) {
	sidebarTestPrefs(t)
	a, _ := focusTestApp(&Pane{empty: true})
	a.paletteOpen = true
	tt := ui.NewTester(a.view, 1000, 700)
	if !tt.HasText("Settings…") {
		t.Fatal("command palette did not render Settings")
	}
}
