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

func (b *State) Shortcuts(options ShortcutOptions) {
	c := ui.Current()
	if b.View == nil {
		return
	}
	page, cmd := b.View.Page(), ui.Cmd
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(0, ui.KeyEscape) && page.IsLoading() && !b.AddrActive && !b.FindOpen {
		page.Stop()
	}
	if runtime.GOOS == "darwin" {
		// The Browser menu runs the other keys; handling them again
		// would reload, find or reopen twice. Its Back and Forward
		// accelerators do not fire for the bracket keys, so these stay.
		ui.Shortcut(cmd, ui.KeyBracketLeft, func() {
			page.GoBack()
		})
		ui.Shortcut(cmd, ui.KeyBracketRight, func() {
			page.GoForward()
		})
		return
	}
	// TODO(mygo 1.0): this handler changes b.AddrFocus, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	ui.Shortcut(cmd, ui.KeyL, func() {
		b.AddrFocus = true
	})
	ui.Shortcut(cmd, ui.KeyR, func() {
		page.Reload()
	})
	if options.ReloadIgnoringCache && c.Shortcut(cmd|ui.Shift, ui.KeyR) {
		page.ReloadIgnoringCache()
	}
	// TODO(mygo 1.0): this handler changes b.FindOpen, b.FindFocus, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	ui.Shortcut(cmd, ui.KeyF, func() {
		b.FindOpen, b.FindFocus = true, true
	})
	ui.Shortcut(cmd|ui.Shift, ui.KeyT, func() {
		options.Later(options.Reopen)
	})
	if c.Shortcut(cmd|ui.Alt, ui.KeyI) || c.Shortcut(cmd|ui.Shift, ui.KeyI) {
		page.OpenDevTools()
	}
	if runtime.GOOS == "darwin" {
		ui.Shortcut(cmd, ui.KeyBracketLeft, func() {
			page.GoBack()
		})
		ui.Shortcut(cmd, ui.KeyBracketRight, func() {
			page.GoForward()
		})
	} else {
		if options.GoBack && c.Shortcut(ui.Alt, ui.KeyLeft) {
			page.GoBack()
		}
		if options.GoForward && c.Shortcut(ui.Alt, ui.KeyRight) {
			page.GoForward()
		}
	}
}
