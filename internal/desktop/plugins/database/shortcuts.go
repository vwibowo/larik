package database

import (
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

// ShortcutActions are the host's handlers for the Database pane's
// shortcuts.
type ShortcutActions struct {
	Refresh, Commit func()
}

// Shortcuts registers the Database pane's window shortcuts once: ⌘R
// refreshes the objects and ⌘S commits staged grid edits. current returns
// the focused Database pane's state and the host's handlers, nil when no
// Database pane has the focus; a shortcut takes its key only while it
// applies, as rev follows.
func Shortcuts(rev *pane.Rev, current func() (*State, ShortcutActions)) {
	when := func(cond func(*State, ShortcutActions) bool, mods ui.Modifiers, key ui.Key, act func(*State, ShortcutActions)) {
		ok := func() (*State, ShortcutActions, bool) {
			d, a := current()
			return d, a, d != nil && cond(d, a)
		}
		ui.Show(pane.Bool(rev, func() bool { _, _, on := ok(); return on }), func() {
			ui.Shortcut(mods, key, func() {
				if d, a, on := ok(); on {
					act(d, a)
					rev.Bump()
				}
			})
		})
	}
	when(func(d *State, a ShortcutActions) bool { return a.Refresh != nil && !d.SchemaLoad.Busy }, ui.Cmd, ui.KeyR,
		func(d *State, a ShortcutActions) { d.Guard(a.Refresh) })
	when(func(d *State, a ShortcutActions) bool { return a.Commit != nil && d.Edits.Count() > 0 }, ui.Cmd, ui.KeyS,
		func(d *State, a ShortcutActions) {
			finishEdit(d)
			a.Commit()
		})
}
