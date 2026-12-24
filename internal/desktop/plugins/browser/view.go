package browser

import (
	"runtime"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

type ViewColors struct {
	Hover, Attention, TextFaint, TextMuted, Text, TabActive s.Color
}

type ViewOptions struct {
	// Rev follows the host's plain state, the Browser state's included:
	// the host bumps it as the page or the state changes.
	Rev         *pane.Rev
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

// View makes the Browser pane's content once; what it shows follows
// options.Rev.
func View(options ViewOptions) {
	b := options.State
	rev := options.Rev
	b.PrepareView(false)
	page := func() *mygo.Page {
		if b.View == nil {
			return nil
		}
		return b.View.Page()
	}
	loading := func() bool {
		p := page()
		return p != nil && p.IsLoading()
	}
	// A hash link or history.pushState changes the address without a
	// navigation event: follow the page's own address as the state changes.
	ui.Watch(pane.Live(rev, func() string {
		p := page()
		if p == nil || b.URL == "" || p.IsLoading() {
			return ""
		}
		return p.URL()
	}), func(u, _ string) {
		if u == "" {
			return
		}
		if options.ShownURL != nil {
			u = options.ShownURL(u)
		}
		if u != b.URL {
			b.URL = u
			if !b.AddrActive {
				b.Address = u
			}
			rev.Bump()
		}
	})
	var addressInput, findInput *ui.TextInputElement
	address := pane.Field(rev, func() string { return b.Address }, func(v string) { b.Address = v })
	find := pane.Field(rev, func() string { return b.Find }, func(v string) { b.Find = v })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		if runtime.GOOS == "darwin" {
			TabStrip(options)
		}
		ui.Row().Style(s.Height(39), s.Padding(3, 5), s.Gap(4), s.Align(s.Center)).Children(func() {
			button(options.Colors, "‹", "Back", pane.Bool(rev, func() bool { p := page(); return p == nil || !p.CanGoBack() })).OnClick(func() {
				if p := page(); p != nil {
					p.GoBack()
				}
			})
			button(options.Colors, "›", "Forward", pane.Bool(rev, func() bool { p := page(); return p == nil || !p.CanGoForward() })).OnClick(func() {
				if p := page(); p != nil {
					p.GoForward()
				}
			})
			glyphButton(options.Colors, pane.Live(rev, func() string {
				if loading() {
					return "×"
				}
				return "↻"
			}), "Reload or Stop", pane.Bool(rev, func() bool { return page() == nil })).OnClick(func() {
				p := page()
				switch {
				case p == nil:
				case p.IsLoading():
					p.Stop()
				default:
					p.Reload()
				}
			})
			addressInput = ui.TextInput(address).Placeholder("Search or enter address")
			addressInput.Label("Address").Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.FontSize(12.5), s.Padding(4, 9), s.Radius(6), s.Background(options.Colors.Hover))
			addressInput.OnFocus(func(in bool) {
				b.AddrActive = in
			})
			addressInput.OnShortcut(0, ui.KeyEscape, func() {
				// Escape gives up the edit: the bar shows the page again.
				b.Address, b.AddrActive = b.URL, false
				if b.View != nil {
					b.View.Focus()
				}
				rev.Bump()
			})
			addressInput.OnSubmit(func() {
				options.Navigate()
				if b.View != nil {
					b.View.Focus()
				}
				rev.Bump()
			})
			button(options.Colors, "⌕", "Find in page", pane.Bool(rev, func() bool { return page() == nil })).OnClick(func() {
				b.FindOpen, b.FindFocus = true, true
				rev.Bump()
			})
			ui.Show(pane.Bool(rev, func() bool { return page() != nil }), func() {
				button(options.Colors, "⋯", "Browser actions", false).PopoverMenuButton(func(m *ui.Menu) {
					m.Item("Print…").OnClick(func() {
						if p := page(); p != nil {
							p.Print()
						}
					})
					m.Item("Zoom In").OnClick(func() { options.Zoom(0.1) })
					m.Item("Zoom Out").OnClick(func() { options.Zoom(-0.1) })
					m.Item("Actual Size").OnClick(func() { options.Zoom(0) })
					m.Separator()
					m.Item("Developer Tools").OnClick(func() {
						if p := page(); p != nil {
							p.OpenDevTools()
						}
					})
				})
			})
		})
		ui.Show(pane.Bool(rev, func() bool { return b.FindOpen }), func() {
			ui.Row().Style(s.Height(35), s.Padding(2, 8), s.Gap(5), s.Align(s.Center)).Children(func() {
				findInput = ui.TextInput(find).Placeholder("Find in page")
				findInput.Label("Find in page").Style(s.Grow(1), s.MinWidth(0), s.Height(27), s.FontSize(12))
				findInput.OnChange(func() {
					b.FindPage(false, false)
					rev.Bump()
				})
				findInput.OnShortcut(ui.Shift, ui.KeyEnter, func() {
					b.FindPage(true, true)
					rev.Bump()
				})
				findInput.OnSubmit(func() {
					b.FindPage(true, false)
					rev.Bump()
				})
				findInput.OnShortcut(0, ui.KeyEscape, func() {
					b.CloseFind()
					rev.Bump()
				})
				ui.Text(pane.Live(rev, func() string {
					return itoa(b.FindResult.Active) + "/" + itoa(b.FindResult.Matches)
				})).Style(s.FontSize(11), s.TextColor(options.Colors.TextFaint))
				button(options.Colors, "↑", "Previous match", false).OnClick(func() {
					b.FindPage(true, true)
					rev.Bump()
				})
				button(options.Colors, "↓", "Next match", false).OnClick(func() {
					b.FindPage(true, false)
					rev.Bump()
				})
				button(options.Colors, "×", "Close find", false).OnClick(func() {
					b.CloseFind()
					rev.Bump()
				})
			})
		})
		ui.Show(pane.Bool(rev, func() bool { return b.ErrorText != "" && b.View != nil }), func() {
			ui.Text(pane.Live(rev, func() string { return b.ErrorText })).Style(s.FontSize(12), s.TextColor(options.Colors.Attention), s.Padding(5, 10))
		})
		ui.Show(pane.Bool(rev, func() bool { return b.DownloadText != "" }), func() {
			ui.Row().Style(s.Height(29), s.Padding(2, 9), s.Gap(7), s.Align(s.Center)).Children(func() {
				ui.Text(pane.Live(rev, func() string { return b.DownloadText })).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11), s.TextColor(options.Colors.TextMuted), s.SingleLine(true), s.Ellipsis("…"))
				ui.Show(pane.Bool(rev, func() bool { return b.DownloadPath != "" }), func() {
					button(options.Colors, "↗", "Show downloaded file", false).OnClick(func() {
						if b.DownloadPath != "" {
							mygo.Shell.ShowItemInFolder(b.DownloadPath)
						}
					})
				})
				button(options.Colors, "×", "Dismiss download status", false).OnClick(func() {
					b.DownloadText = ""
					b.DownloadPath = ""
					rev.Bump()
				})
			})
		})
		// The page area: a message, the start page, or the tab's web view,
		// made anew only as the tab's view or what shows changes.
		type body struct {
			view  *mygo.WebView
			start bool
		}
		ui.DynamicOn(pane.Live(rev, func() body {
			return body{view: b.View, start: b.View != nil && b.URL == ""}
		}), func(k body) {
			switch {
			case k.view == nil:
				ui.Text(pane.Live(rev, func() string { return b.ErrorText })).Style(s.Grow(1), s.Padding(20), s.TextColor(options.Colors.TextMuted))
			case k.start:
				ui.Column().Style(s.Grow(1), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
					ui.Text("Browser").Style(s.FontSize(18), s.FontWeight(650), s.TextColor(options.Colors.Text))
					ui.Text("Enter an address or search above").Style(s.FontSize(12), s.TextColor(options.Colors.TextFaint))
				})
			default:
				ui.WebView(k.view).Style(s.Grow(1), s.MinHeight(0)).OnFocus(func(in bool) {
					if !in {
						return
					}
					// The native view took the keyboard from the address
					// bar: let the bar follow the page again.
					b.AddrActive = false
					if !options.IsFocused() {
						options.OnWebFocus()
					}
					rev.Bump()
				})
			}
		})
	})
	// Focus requests: the pane's own as it becomes active, the address
	// bar's and the find field's.
	ui.Watch(pane.Live(rev, func() int {
		switch {
		case options.ShouldFocus() && (b.URL == "" || b.View == nil):
			return 1
		case b.AddrFocus:
			return 1
		case b.FindFocus && b.FindOpen:
			return 2
		case options.ShouldFocus() && b.View != nil:
			return 3
		}
		return 0
	}), func(want, _ int) {
		switch want {
		case 1:
			addressInput.Focus()
			addressInput.SetTextSelection(0, utf8.RuneCountInString(b.Address))
			b.AddrFocus = false
		case 2:
			if findInput != nil && findInput.Valid() {
				findInput.Focus()
				findInput.SetTextSelection(0, utf8.RuneCountInString(b.Find))
			}
			b.FindFocus = false
		case 3:
			b.View.Focus()
		default:
			return
		}
		if options.ShouldFocus() {
			options.ClearFocus()
		}
		rev.Bump()
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// button is a toolbar button showing a glyph; disabled is a bool or a
// function of the state.
func button[D ui.BoolValue](colors ViewColors, glyph, label string, disabled D) ui.Element {
	return glyphButton(colors, glyph, label, disabled)
}

func glyphButton[G ui.StringValue, D ui.BoolValue](colors ViewColors, glyph G, label string, disabled D) ui.Element {
	e := ui.ButtonBase().Role(ui.RoleButton).Label(label).Disabled(disabled).Style(
		s.Width(27), s.Height(27), s.Radius(6), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(colors.Hover)),
		s.Disabled(s.Cursor(s.CursorDefault), s.Background(s.Transparent)),
	)
	e.Children(func() {
		ui.Text(glyph).Style(s.FontSize(18), s.TextColor(colors.TextMuted), s.TextAlign(s.Center), s.Width(s.Fill))
	})
	return e
}
