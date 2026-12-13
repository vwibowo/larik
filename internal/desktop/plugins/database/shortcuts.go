package database

import "github.com/egoist/mygo/ui"

func (d *State) Shortcuts(c *ui.Context, refresh func()) {
	if c.Shortcut(ui.Cmd, ui.KeyR) && !d.Loading {
		refresh()
	}
}
