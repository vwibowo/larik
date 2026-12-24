package files

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func View(id string, narrow, previewOnly *bool, treeWidth *float32, tree, preview func()) ui.Element {
	pane := ui.Column().Key(id+"-files").Style(s.Grow(1), s.MinWidth(0)).Focusable()
	if width := pane.Bounds().W; width > 0 {
		*narrow = width < 520
		if !*narrow {
			*previewOnly = false
		}
	}
	return pane.Children(func() {
		if *narrow {
			if *previewOnly {
				preview()
			} else {
				tree()
			}
			return
		}
		ui.Split(treeWidth, tree, preview).Style(s.Grow(1))
	})
}
