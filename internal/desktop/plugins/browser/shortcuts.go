package browser

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

type ShortcutOptions struct {
	ReloadIgnoringCache, GoBack, GoForward bool
	NewTab, Bigger, Smaller, ActualSize    bool
	Reopen, OpenTab, ClosePane             func()
	Zoom                                   func(float64)
	Later                                  func(func())
}

// Shortcuts registers the Browser's window shortcuts once. current returns
// the focused Browser pane's state and options, nil when no Browser pane
// has the focus; each shortcut takes its key only while it applies, as
// rev follows, and acts on the pane focused as it is pressed.
func Shortcuts(rev *pane.Rev, current func() (*State, ShortcutOptions)) {
	when := func(cond func(*State, ShortcutOptions) bool, mods ui.Modifiers, key ui.Key, act func(*State, ShortcutOptions)) {
		ok := func() (*State, ShortcutOptions, bool) {
			b, o := current()
			return b, o, b != nil && b.View != nil && (cond == nil || cond(b, o))
		}
		ui.Show(pane.Bool(rev, func() bool { _, _, on := ok(); return on }), func() {
			ui.Shortcut(mods, key, func() {
				if b, o, on := ok(); on {
					act(b, o)
					rev.Bump()
				}
			})
		})
	}
	cmd := ui.Cmd
	when(func(b *State, _ ShortcutOptions) bool {
		return b.View.Page().IsLoading() && !b.AddrActive && !b.FindOpen
	}, 0, ui.KeyEscape, func(b *State, _ ShortcutOptions) { b.View.Page().Stop() })
	// The Browser menu runs the other keys on macOS; handling them again
	// would reload, find or reopen twice. Its Back and Forward accelerators
	// do not fire for the bracket keys, so these stay.
	if runtime.GOOS == "darwin" {
		when(nil, cmd, ui.KeyBracketLeft, func(b *State, _ ShortcutOptions) { b.View.Page().GoBack() })
		when(nil, cmd, ui.KeyBracketRight, func(b *State, _ ShortcutOptions) { b.View.Page().GoForward() })
		return
	}
	when(nil, cmd, ui.KeyL, func(b *State, _ ShortcutOptions) { b.AddrFocus = true })
	when(nil, cmd, ui.KeyR, func(b *State, _ ShortcutOptions) { b.View.Page().Reload() })
	when(func(_ *State, o ShortcutOptions) bool { return o.ReloadIgnoringCache }, cmd|ui.Shift, ui.KeyR,
		func(b *State, _ ShortcutOptions) { b.View.Page().ReloadIgnoringCache() })
	when(nil, cmd, ui.KeyF, func(b *State, _ ShortcutOptions) { b.FindOpen, b.FindFocus = true, true })
	when(nil, cmd|ui.Shift, ui.KeyT, func(_ *State, o ShortcutOptions) { o.Later(o.Reopen) })
	devTools := func(b *State, _ ShortcutOptions) { b.View.Page().OpenDevTools() }
	when(nil, cmd|ui.Alt, ui.KeyI, devTools)
	when(nil, cmd|ui.Shift, ui.KeyI, devTools)
	when(func(_ *State, o ShortcutOptions) bool { return o.GoBack }, ui.Alt, ui.KeyLeft,
		func(b *State, _ ShortcutOptions) { b.View.Page().GoBack() })
	when(func(_ *State, o ShortcutOptions) bool { return o.GoForward }, ui.Alt, ui.KeyRight,
		func(b *State, _ ShortcutOptions) { b.View.Page().GoForward() })
}
