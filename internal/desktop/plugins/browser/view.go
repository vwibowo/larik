package browser

import (
	"runtime"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type ViewColors struct {
	Hover, Attention, TextFaint, TextMuted, Text, TabActive s.Color
}

type ViewOptions struct {
	State       *State
	Colors      ViewColors
	ShouldFocus func() bool
	IsFocused   func() bool
	ClearFocus  func()
	OnWebFocus  func()
	Navigate    func()
	Zoom        func(float64)
	CanNewTab   bool
	SelectTab   func(int)
	CloseTab    func(*Tab)
	NewTab      func()
	Later       func(func())
	// ShownURL maps the page's own address to the one the pane shows.
	ShownURL func(string) string
}

func View(options ViewOptions) {
	c := ui.Current()
	b := options.State
	var addressInput, findInput ui.Element
	// Hiding a focused system webview for one frame returns the native
	// keyboard to the UI surface on macOS, Linux and Windows. A UI Focus
	// request alone changes virtual focus but leaves the webview as the
	// platform's first responder.
	takeFocus := b.PrepareView(options.ShouldFocus())
	page := (*mygo.Page)(nil)
	if b.View != nil {
		page = b.View.Page()
	}
	loading := page != nil && page.IsLoading()
	if page != nil && b.URL != "" && !loading {
		// A hash link or history.pushState changes the address without a
		// navigation event: follow the page's own address.
		if u := page.URL(); u != "" {
			if options.ShownURL != nil {
				u = options.ShownURL(u)
			}
			if u != b.URL {
				b.URL = u
				if !b.AddrActive {
					b.Address = u
				}
			}
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		if runtime.GOOS == "darwin" {
			TabStrip(options)
		}
		ui.Row().Style(s.Height(39), s.Padding(3, 5), s.Gap(4), s.Align(s.Center)).Children(func() {
			button(options.Colors, "‹", "Back", page == nil || !page.CanGoBack()).OnClick(func() {
				page.GoBack()
			})
			button(options.Colors, "›", "Forward", page == nil || !page.CanGoForward()).OnClick(func() {
				page.GoForward()
			})
			glyph := "↻"
			if loading {
				glyph = "×"
			}
			button(options.Colors, glyph, "Reload or Stop", page == nil).OnClick(func() {
				if page.IsLoading() {
					page.Stop()
				} else {
					page.Reload()
				}
			})
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.Address in a *ui.Signal and pass it
			// TODO(mygo 1.0): .Background(options.Colors.Hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			in := ui.TextInput(&b.Address).Placeholder("Search or enter address").Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.FontSize(12.5), s.Padding(4, 9), s.Radius(6), s.Background(options.Colors.Hover))
			addressInput = in
			b.AddrActive = in.Focused()
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
			if in.Shortcut(0, ui.KeyEscape) {
				// Escape gives up the edit: the bar shows the page again.
				b.Address, b.AddrActive = b.URL, false
				if page != nil {
					b.View.Focus()
				}
			}
			in.OnSubmit(func() {
				options.Navigate()
				if page != nil {
					b.View.Focus()
				}
			})
			// TODO(mygo 1.0): this handler changes b.FindOpen, b.FindFocus, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			button(options.Colors, "⌕", "Find in page", page == nil).OnClick(func() {
				b.FindOpen, b.FindFocus = true, true
			})
			if page != nil {
				button(options.Colors, "⋯", "Browser actions", false).PopoverMenuButton(func(m *ui.Menu) {
					m.Item("Print…").OnClick(func() {
						page.Print()
					})
					m.Item("Zoom In").OnClick(func() {
						options.Zoom(0.1)
					})
					m.Item("Zoom Out").OnClick(func() {
						options.Zoom(-0.1)
					})
					m.Item("Actual Size").OnClick(func() {
						options.Zoom(0)
					})
					m.Separator()
					m.Item("Developer Tools").OnClick(func() {
						page.OpenDevTools()
					})
				})
			}
		})
		if b.FindOpen {
			ui.Row().Style(s.Height(35), s.Padding(2, 8), s.Gap(5), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep b.Find in a *ui.Signal and pass it
				in := ui.TextInput(&b.Find).Placeholder("Find in page").Style(s.Grow(1), s.MinWidth(0), s.Height(27), s.FontSize(12))
				findInput = in
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if in.Changed() {
					b.FindPage(false, false)
				}
				if in.Shortcut(ui.Shift, ui.KeyEnter) {
					b.FindPage(true, true)
				}
				in.OnSubmit(func() {
					b.FindPage(true, false)
				})
				if in.Shortcut(0, ui.KeyEscape) {
					b.CloseFind()
				}
				// TODO(mygo 1.0): .TextColor(options.Colors.TextFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d/%d", b.FindResult.Active, b.FindResult.Matches).Style(s.FontSize(11), s.TextColor(options.Colors.TextFaint))
				button(options.Colors, "↑", "Previous match", false).OnClick(func() {
					b.FindPage(true, true)
				})
				button(options.Colors, "↓", "Next match", false).OnClick(func() {
					b.FindPage(true, false)
				})
				button(options.Colors, "×", "Close find", false).OnClick(func() {
					b.CloseFind()
				})
			})
		}
		if b.ErrorText != "" && b.View != nil {
			// TODO(mygo 1.0): .TextColor(options.Colors.Attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(b.ErrorText).Style(s.FontSize(12), s.TextColor(options.Colors.Attention), s.Padding(5, 10))
		}
		if b.DownloadText != "" {
			ui.Row().Style(s.Height(29), s.Padding(2, 9), s.Gap(7), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(options.Colors.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(b.DownloadText).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.TextColor(options.Colors.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if b.DownloadPath != "" && button(options.Colors, "↗", "Show downloaded file", false).Clicked() {
					mygo.Shell.ShowItemInFolder(b.DownloadPath)
				}
				// TODO(mygo 1.0): this handler changes b.DownloadText, b.DownloadPath, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				button(options.Colors, "×", "Dismiss download status", false).OnClick(func() {
					b.DownloadText = ""
					b.DownloadPath = ""
				})
			})
		}
		if b.View == nil {
			// TODO(mygo 1.0): .TextColor(options.Colors.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(b.ErrorText).Style(s.Grow(1), s.Padding(20), s.TextColor(options.Colors.TextMuted))
		} else if b.URL == "" {
			ui.Column().Style(s.Grow(1), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(options.Colors.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Browser").Style(s.FontSize(18), s.FontWeight(650), s.TextColor(options.Colors.Text))
				// TODO(mygo 1.0): .TextColor(options.Colors.TextFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Enter an address or search above").Style(s.FontSize(12), s.TextColor(options.Colors.TextFaint))
			})
		} else if takeFocus {
			ui.Box().Style(s.Grow(1))
		} else {
			web := ui.WebView(b.View).Style(s.Grow(1), s.MinHeight(0))
			if options.ShouldFocus() {
				b.View.Focus()
				options.ClearFocus()
			}
			if web.Focused() {
				// The native view took the keyboard from the address bar,
				// which the bar's own focus flag does not learn: let the
				// bar follow the page again.
				b.AddrActive = false
			}
			if web.Focused() && !options.IsFocused() {
				options.OnWebFocus()
			}
		}
	})
	if b.AddrFocus {
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		addressInput.Focus()
		addressInput.SetTextSelection(0, utf8.RuneCountInString(b.Address))
		b.AddrFocus = false
		if options.ShouldFocus() {
			options.ClearFocus()
		}
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
	} else if b.FindFocus && b.FindOpen {
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		findInput.Focus()
		findInput.SetTextSelection(0, utf8.RuneCountInString(b.Find))
		b.FindFocus = false
		if options.ShouldFocus() {
			options.ClearFocus()
		}
		c.Invalidate()
	}
}

func button(colors ViewColors, glyph, label string, disabled bool) ui.Element {
	e := ui.ButtonBase().Style(s.Width(27), s.Height(27), s.Radius(6)).Role(ui.RoleButton).Label(label).Disabled(disabled)
	if !disabled {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		e.Cursor(s.CursorPointer)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if e.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			e.Background(colors.Hover)
		}
	}
	e.Children(func() {
		// TODO(mygo 1.0): .TextColor(colors.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(glyph).Style(s.FontSize(18), s.TextColor(colors.TextMuted), s.TextAlign(s.Center), s.Width(s.Fill))
	})
	return e
}
