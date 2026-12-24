package database

import "github.com/egoist/mygo/ui"

// Shortcuts handles the focused Database pane's window shortcuts: ⌘R
// refreshes the objects and ⌘S commits staged grid edits.
func (d *State) Shortcuts(c *ui.Context, refresh, commit func()) {
	if c.Shortcut(ui.Cmd, ui.KeyR) && !d.SchemaLoad.Busy {
		d.Guard(refresh)
	}
	if c.Shortcut(ui.Cmd, ui.KeyS) && d.Edits.Count() > 0 {
		finishEdit(d)
		commit()
	}
}
