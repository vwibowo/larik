package files

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

// remadeOnSameKey fails the test for any time View's layout was made anew
// though it did not change, which drops the tree's scroll and focus.
func remadeOnSameKey(t *testing.T, tr *ui.Tester) {
	t.Helper()
	for _, r := range tr.Remakes() {
		if r.Cause == ui.RemakeSameKey {
			t.Errorf("layout remade on an unchanged key: %+v", r)
		}
	}
}

func TestViewRemakesOnlyWhenTheLayoutChanges(t *testing.T) {
	rev := pane.NewRev()
	var narrow, previewOnly bool
	treeWidth := float32(200)
	tr := ui.NewTester(func() {
		View(rev, "p", &narrow, &previewOnly, &treeWidth, func() { ui.Text("tree") }, func() { ui.Text("preview") })
	}, 900, 600)
	tr.Frame()
	for _, w := range []float32{400, 900, 400, 900} {
		tr.Resize(w, 600)
		tr.Frame()
	}
	remakes := len(tr.Remakes())
	for i := 0; i < 5; i++ {
		rev.Bump()
		tr.Frame()
	}
	if n := len(tr.Remakes()) - remakes; n != 0 {
		t.Errorf("bumps that changed nothing remade the layout %d times", n)
	}
	remadeOnSameKey(t, tr)
}

// A handler, or watches of one change, may turn the layout and back
// before the frame: the layout stays as it was.
func TestViewKeepsItsLayoutThroughAFlipBack(t *testing.T) {
	rev := pane.NewRev()
	var narrow, previewOnly bool
	treeWidth := float32(200)
	trig := ui.NewSignal(0)
	tr := ui.NewTester(func() {
		ui.Column().Children(func() {
			ui.Button("flip").OnClick(func() { narrow = true; rev.Bump(); narrow = false; rev.Bump() })
			View(rev, "p", &narrow, &previewOnly, &treeWidth, func() { ui.Text("tree") }, func() { ui.Text("preview") })
			ui.Watch(trig.Get, func(int, int) { narrow = true; rev.Bump() })
			ui.Watch(trig.Get, func(int, int) { narrow = false; rev.Bump() })
		})
	}, 900, 600)
	tr.Frame()
	for i := 1; i <= 3; i++ {
		if err := tr.Click("flip"); err != nil {
			t.Fatal(err)
		}
		tr.Frame()
		trig.Set(i)
		tr.Frame()
	}
	if n := len(tr.Remakes()); n != 1 {
		t.Errorf("layout made %d times, want once: %+v", n, tr.Remakes())
	}
	remadeOnSameKey(t, tr)
}
