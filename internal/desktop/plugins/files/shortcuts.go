package files

import "github.com/egoist/mygo/ui"

// ShortcutActions are the host's handlers for the Files pane's shortcuts.
type ShortcutActions struct {
	Refresh, ToggleEdit, Save func()
}

func (f *State) Shortcuts(actions ShortcutActions) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(ui.Cmd, ui.KeyR) && actions.Refresh != nil {
		actions.Refresh()
	}
	// The code preview keeps Cmd+F for finding in the file.
	if !f.EditorFocused() && c.Shortcut(ui.Cmd, ui.KeyF) {
		f.FocusSearch = true
	}
	if c.Shortcut(ui.Cmd, ui.KeyE) && actions.ToggleEdit != nil && (f.CanEdit() || f.Preview.Editing) {
		actions.ToggleEdit()
	}
	if c.Shortcut(ui.Cmd, ui.KeyS) && actions.Save != nil && f.Dirty() {
		actions.Save()
	}
}
