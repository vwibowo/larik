package browser

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

type ShortcutOptions struct {
	ReloadIgnoringCache, GoBack, GoForward bool
	NewTab, Bigger, Smaller, ActualSize    bool
	Reopen, OpenTab, ClosePane             func()
	Zoom                                   func(float64)
	Later                                  func(func())
}

func (b *State) Shortcuts(c *ui.Context, options ShortcutOptions) {
	if b.View == nil {
		return
	}
	page, cmd := b.View.Page(), ui.Cmd
	if c.Shortcut(0, ui.KeyEscape) && page.IsLoading() && !b.AddrActive && !b.FindOpen {
		page.Stop()
	}
	if runtime.GOOS == "darwin" {
		// The Browser menu runs the other keys; handling them again
		// would reload, find or reopen twice. Its Back and Forward
		// accelerators do not fire for the bracket keys, so these stay.
		if c.Shortcut(cmd, ui.KeyBracketLeft) {
			page.GoBack()
		}
		if c.Shortcut(cmd, ui.KeyBracketRight) {
			page.GoForward()
		}
		return
	}
	if c.Shortcut(cmd, ui.KeyL) {
		b.AddrFocus = true
	}
	if c.Shortcut(cmd, ui.KeyR) {
		page.Reload()
	}
	if options.ReloadIgnoringCache && c.Shortcut(cmd|ui.Shift, ui.KeyR) {
		page.ReloadIgnoringCache()
	}
	if c.Shortcut(cmd, ui.KeyF) {
		b.FindOpen, b.FindFocus = true, true
	}
	if c.Shortcut(cmd|ui.Shift, ui.KeyT) {
		options.Later(options.Reopen)
	}
	if c.Shortcut(cmd|ui.Alt, ui.KeyI) || c.Shortcut(cmd|ui.Shift, ui.KeyI) {
		page.OpenDevTools()
	}
	if runtime.GOOS == "darwin" {
		if c.Shortcut(cmd, ui.KeyBracketLeft) {
			page.GoBack()
		}
		if c.Shortcut(cmd, ui.KeyBracketRight) {
			page.GoForward()
		}
	} else {
		if options.GoBack && c.Shortcut(ui.Alt, ui.KeyLeft) {
			page.GoBack()
		}
		if options.GoForward && c.Shortcut(ui.Alt, ui.KeyRight) {
			page.GoForward()
		}
	}
	if runtime.GOOS == "windows" {
		if options.NewTab && c.Shortcut(cmd, ui.KeyT) {
			options.Later(options.OpenTab)
		}
		if c.Shortcut(cmd, ui.KeyW) {
			options.Later(options.ClosePane)
		}
		if c.Shortcut(cmd, ui.KeyP) {
			page.Print()
		}
		if options.Bigger && c.Shortcut(cmd, ui.KeyEqual) {
			options.Zoom(0.1)
		}
		if options.Smaller && c.Shortcut(cmd, ui.KeyMinus) {
			options.Zoom(-0.1)
		}
		if options.ActualSize && c.Shortcut(cmd, ui.Key0) {
			options.Zoom(0)
		}
	}
}
