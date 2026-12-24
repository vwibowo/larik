package files

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

// View lays out a Files pane: the tree beside the preview, or one of them
// in a narrow pane, as previewOnly says.
func View(rev *pane.Rev, id string, narrow, previewOnly *bool, treeWidth *float32, tree, preview func()) ui.Element {
	el := ui.Column().Key(id+"-files").Style(s.Grow(1), s.MinWidth(0)).Focusable()
	size := el.Size()
	ui.Watch(func() bool { return size.Get().Width > 0 && size.Get().Width < 520 }, func(n, _ bool) {
		if size.Peek().Width == 0 {
			return
		}
		*narrow = n
		if !n {
			*previewOnly = false
		}
		rev.Bump()
	})
	width := ui.NewSignal(*treeWidth)
	ui.Watch(width.Get, func(w, _ float32) {
		if *treeWidth != w {
			*treeWidth = w
			rev.Bump()
		}
	})
	type layout struct{ narrow, previewOnly bool }
	return el.Children(func() {
		ui.DynamicOn(pane.Live(rev, func() layout { return layout{*narrow, *previewOnly} }), func(l layout) {
			switch {
			case l.narrow && l.previewOnly:
				preview()
			case l.narrow:
				tree()
			default:
				ui.Split(width, tree, preview).Style(s.Grow(1))
			}
		})
	})
}
