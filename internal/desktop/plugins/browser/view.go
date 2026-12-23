package browser

import (
	"fmt"
	"runtime"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type ViewColors struct {
	Hover, Attention, TextFaint, TextMuted, Text, TabActive ui.Color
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

func View(c *ui.Context, options ViewOptions) {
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
	ui.Column(c).Fill().MinWidth(0).MinHeight(0).Children(func() {
		if runtime.GOOS == "darwin" {
			TabStrip(c, options)
		}
		ui.Row(c).Height(39).Padding(3, 5).Gap(4).AlignItems(ui.Center).Children(func() {
			if button(c, options.Colors, "‹", "Back", page == nil || !page.CanGoBack()).Clicked() {
				page.GoBack()
			}
			if button(c, options.Colors, "›", "Forward", page == nil || !page.CanGoForward()).Clicked() {
				page.GoForward()
			}
			glyph := "↻"
			if loading {
				glyph = "×"
			}
			if button(c, options.Colors, glyph, "Reload or Stop", page == nil).Clicked() {
				if page.IsLoading() {
					page.Stop()
				} else {
					page.Reload()
				}
			}
			in := ui.TextInput(c, &b.Address).Grow(1).MinWidth(0).Height(28).FontSize(12.5).Placeholder("Search or enter address").
				Padding(4, 9).Radius(6).Background(options.Colors.Hover)
			addressInput = in
			b.AddrActive = in.Focused()
			if in.Shortcut(0, ui.KeyEscape) {
				// Escape gives up the edit: the bar shows the page again.
				b.Address, b.AddrActive = b.URL, false
				if page != nil {
					b.View.Focus()
				}
			}
			if in.Submitted() {
				options.Navigate()
				if page != nil {
					b.View.Focus()
				}
			}
			if button(c, options.Colors, "⌕", "Find in page", page == nil).Clicked() {
				b.FindOpen, b.FindFocus = true, true
			}
			if page != nil {
				button(c, options.Colors, "⋯", "Browser actions", false).PopoverMenuButton(func(m *ui.Menu) {
					if m.Item("Print…").Chosen() {
						page.Print()
					}
					if m.Item("Zoom In").Chosen() {
						options.Zoom(0.1)
					}
					if m.Item("Zoom Out").Chosen() {
						options.Zoom(-0.1)
					}
					if m.Item("Actual Size").Chosen() {
						options.Zoom(0)
					}
					m.Separator()
					if m.Item("Developer Tools").Chosen() {
						page.OpenDevTools()
					}
				})
			}
		})
		if b.FindOpen {
			ui.Row(c).Height(35).Padding(2, 8).Gap(5).AlignItems(ui.Center).Children(func() {
				in := ui.TextInput(c, &b.Find).Grow(1).MinWidth(0).Height(27).FontSize(12).Placeholder("Find in page")
				findInput = in
				if in.Changed() {
					b.FindPage(false, false)
				}
				if in.Shortcut(ui.Shift, ui.KeyEnter) {
					b.FindPage(true, true)
				}
				if in.Submitted() {
					b.FindPage(true, false)
				}
				if in.Shortcut(0, ui.KeyEscape) {
					b.CloseFind()
				}
				ui.Text(c, fmt.Sprintf("%d/%d", b.FindResult.Active, b.FindResult.Matches)).FontSize(11).TextColor(options.Colors.TextFaint)
				if button(c, options.Colors, "↑", "Previous match", false).Clicked() {
					b.FindPage(true, true)
				}
				if button(c, options.Colors, "↓", "Next match", false).Clicked() {
					b.FindPage(true, false)
				}
				if button(c, options.Colors, "×", "Close find", false).Clicked() {
					b.CloseFind()
				}
			})
		}
		if b.ErrorText != "" && b.View != nil {
			ui.Text(c, b.ErrorText).FontSize(12).TextColor(options.Colors.Attention).Padding(5, 10)
		}
		if b.DownloadText != "" {
			ui.Row(c).Height(29).Padding(2, 9).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, b.DownloadText).Grow(1).MinWidth(0).FontSize(11).TextColor(options.Colors.TextMuted).SingleLine().Ellipsis("…")
				if b.DownloadPath != "" && button(c, options.Colors, "↗", "Show downloaded file", false).Clicked() {
					mygo.Shell.ShowItemInFolder(b.DownloadPath)
				}
				if button(c, options.Colors, "×", "Dismiss download status", false).Clicked() {
					b.DownloadText = ""
					b.DownloadPath = ""
				}
			})
		}
		if b.View == nil {
			ui.Text(c, b.ErrorText).Grow(1).Padding(20).TextColor(options.Colors.TextMuted)
		} else if b.URL == "" {
			ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Browser").FontSize(18).FontWeight(650).TextColor(options.Colors.Text)
				ui.Text(c, "Enter an address or search above").FontSize(12).TextColor(options.Colors.TextFaint)
			})
		} else if takeFocus {
			ui.Box(c).Grow(1)
		} else {
			web := ui.WebView(c, b.View).Grow(1).MinHeight(0)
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
		addressInput.Focus()
		addressInput.SetTextSelection(0, utf8.RuneCountInString(b.Address))
		b.AddrFocus = false
		if options.ShouldFocus() {
			options.ClearFocus()
		}
		c.Invalidate()
	} else if b.FindFocus && b.FindOpen {
		findInput.Focus()
		findInput.SetTextSelection(0, utf8.RuneCountInString(b.Find))
		b.FindFocus = false
		if options.ShouldFocus() {
			options.ClearFocus()
		}
		c.Invalidate()
	}
}

func button(c *ui.Context, colors ViewColors, glyph, label string, disabled bool) ui.Element {
	e := ui.ButtonBase(c).Size(27, 27).Radius(6).Role(ui.RoleButton).Label(label).Disabled(disabled)
	if !disabled {
		e.Cursor(ui.CursorPointer)
		if e.Hovered() {
			e.Background(colors.Hover)
		}
	}
	e.Children(func() { ui.Text(c, glyph).FontSize(18).TextColor(colors.TextMuted).TextAlign(ui.Center).FillWidth() })
	return e
}
