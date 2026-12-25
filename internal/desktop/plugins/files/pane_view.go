package files

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

// PaneViewOptions supplies host actions while Files owns layout and focus.
type PaneViewOptions struct {
	Rev   *pane.Rev
	State *State
	// Focus tells whether the host asks this pane for the focus;
	// OnFocusHandled is told once the pane took it.
	Focus          func() bool
	OnFocusHandled func()
	Tree           TreeViewOptions
	Preview        PreviewViewOptions
}

// PaneView makes a Files pane once; it follows options.Rev.
func PaneView(options PaneViewOptions) {
	c := ui.Current()
	f := options.State
	if f == nil {
		return
	}
	rev := options.Rev
	tree := options.Tree
	tree.Rev, tree.State = rev, f
	tree.FocusTree = func() bool { return f.FocusTreePending && !f.FocusSearch }
	onTreeFocus := tree.OnTreeFocus
	tree.OnTreeFocus = func() {
		f.FocusTreePending = false
		if options.OnFocusHandled != nil {
			options.OnFocusHandled()
		}
		if onTreeFocus != nil {
			onTreeFocus()
		}
		rev.Bump()
	}
	preview := options.Preview
	preview.Rev, preview.State = rev, f
	theme := ui.Untrack(c.Theme)
	View(rev, "files-"+filepath.Clean(f.Root), &f.Narrow, &f.PreviewOnly, &f.TreeW,
		func() { TreeView(theme, tree) },
		func() { PreviewView(theme, preview) })
	// The host's request for the focus: the tree takes it, or the search
	// field when it asked first.
	ui.Watch(pane.Live(rev, func() bool { return options.Focus != nil && options.Focus() }), func(want, _ bool) {
		if !want {
			return
		}
		f.PreviewOnly = false
		// The search field has it, or the tree takes it once its rows
		// show: the pane holds the request from here.
		f.FocusTreePending = !f.FocusSearch
		if options.OnFocusHandled != nil {
			options.OnFocusHandled()
		}
		rev.Bump()
	})
}
