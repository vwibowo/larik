package files

import "github.com/egoist/mygo/ui"

func (f *State) Shortcuts(c *ui.Context, refresh func()) {
	if c.Shortcut(ui.Cmd, ui.KeyR) {
		refresh()
	}
	if c.Shortcut(ui.Cmd, ui.KeyF) {
		f.FocusSearch = true
	}
}
