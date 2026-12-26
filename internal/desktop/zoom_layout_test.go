package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Unzooming puts the zoomed pane back in its place. Its position was
// computed without reading the revision, so it kept covering the window.
func TestUnzoomReplacesZoomedPane(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	old := prefs
	prefs = defaultSettings()
	t.Cleanup(func() { prefs = old })
	a := &App{focusedWin: true}
	a.newTab(t.TempDir())
	left := a.tab().Focus
	a.split(false)
	right := a.tab().Focus
	if left == right || len(a.tab().panes()) != 2 {
		t.Fatal("no split")
	}
	left.startDir, right.startDir = "/zoom-test/left-pane", "/zoom-test/right-pane"
	_, rightLabel := right.label()
	tt := ui.NewTester(a.view, 1200, 700)
	place := func() ui.Rect {
		tt.Frame()
		r, ok := tt.Find(rightLabel)
		if !ok {
			t.Fatalf("right pane %q not shown", rightLabel)
		}
		return r
	}
	before := place()
	a.toggleZoom()
	a.bump()
	zoomed := place()
	if zoomed.X >= before.X {
		t.Fatalf("zoom did not move the pane: %v → %v", before, zoomed)
	}
	a.toggleZoom()
	a.bump()
	if after := place(); after.X != before.X || after.Y != before.Y {
		t.Fatalf("unzoomed pane at %v, want %v", after, before)
	}
}
