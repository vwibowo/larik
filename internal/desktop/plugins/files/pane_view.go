package files

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

// PaneViewOptions supplies host actions while Files owns layout and focus.
type PaneViewOptions struct {
	State          *State
	Focus          bool
	OnFocusHandled func()
	Tree           TreeViewOptions
	Preview        PreviewViewOptions
}

func PaneView(options PaneViewOptions) {
	c := ui.Current()
	f := options.State
	if f == nil {
		return
	}
	if options.Focus && f.PreviewOnly {
		f.PreviewOnly = false
	}
	if options.Focus {
		f.FocusTreePending = true
	}
	focusSearch := f.FocusSearch
	if focusSearch {
		f.FocusTreePending = false
	}
	pendingFocus := options.Focus
	tree := options.Tree
	tree.State = f
	tree.FocusTree = f.FocusTreePending
	onTreeFocus := tree.OnTreeFocus
	tree.OnTreeFocus = func() {
		f.FocusTreePending = false
		pendingFocus = false
		if onTreeFocus != nil {
			onTreeFocus()
		}
	}
	preview := options.Preview
	preview.State = f
	theme := c.Theme()
	pane := View("files-"+filepath.Clean(f.Root), &f.Narrow, &f.PreviewOnly, &f.TreeW,
		func() { TreeView(theme, tree) },
		func() { PreviewView(theme, preview) })
	if pendingFocus {
		if !focusSearch {
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			pane.Focus()
		}
		if options.OnFocusHandled != nil {
			options.OnFocusHandled()
		}
	} else if f.FocusTreePending && pane.FocusWithin() && !pane.Focused() {
		f.FocusTreePending = false
	}
}
