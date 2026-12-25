package files

import (
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

// ShortcutActions are the host's handlers for the Files pane's shortcuts.
type ShortcutActions struct {
	Refresh, ToggleEdit, Save func()
}

// Shortcuts registers the Files pane's window shortcuts once. current
// returns the focused Files pane's state and the host's handlers, nil when
// no Files pane has the focus; a shortcut takes its key only while it
// applies, as rev follows.
func Shortcuts(rev *pane.Rev, current func() (*State, ShortcutActions)) {
	when := func(cond func(*State, ShortcutActions) bool, mods ui.Modifiers, key ui.Key, act func(*State, ShortcutActions)) {
		ok := func() (*State, ShortcutActions, bool) {
			f, a := current()
			return f, a, f != nil && cond(f, a)
		}
		ui.Show(pane.Bool(rev, func() bool { _, _, on := ok(); return on }), func() {
			ui.Shortcut(mods, key, func() {
				if f, a, on := ok(); on {
					act(f, a)
					rev.Bump()
				}
			})
		})
	}
	when(func(_ *State, a ShortcutActions) bool { return a.Refresh != nil }, ui.Cmd, ui.KeyR,
		func(_ *State, a ShortcutActions) { a.Refresh() })
	// The code preview keeps Cmd+F for finding in the file.
	when(func(f *State, _ ShortcutActions) bool { return !f.EditorFocused() }, ui.Cmd, ui.KeyF,
		func(f *State, _ ShortcutActions) { f.FocusSearch = true })
	when(func(f *State, a ShortcutActions) bool {
		return a.ToggleEdit != nil && (f.CanEdit() || f.Preview.Editing)
	}, ui.Cmd, ui.KeyE,
		func(_ *State, a ShortcutActions) { a.ToggleEdit() })
	when(func(f *State, a ShortcutActions) bool { return a.Save != nil && f.Dirty() }, ui.Cmd, ui.KeyS,
		func(_ *State, a ShortcutActions) { a.Save() })
}
