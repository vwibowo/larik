package browser

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"net/url"
	"slices"
)

func TabStrip(options ViewOptions) {
	b := options.State
	ui.Row().Style(s.Height(32), s.Padding(2, 5), s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Overflow(s.ClipX)).Role(ui.RoleTabList).Label("Browser tabs").Children(func() {
			for i, tab := range slices.Clone(b.Tabs) {
				name := tab.Title
				if name == "" && tab.URL != "" {
					if u, err := url.Parse(tab.URL); err == nil && u.Host != "" {
						name = u.Host
					} else {
						name = tab.URL
					}
				}
				if name == "" {
					name = "New Tab"
				}
				active := i == b.Selected
				item := ui.Row().Key(tab).Style(s.Height(27), s.Basis(150), s.Shrink(1), s.MinWidth(70), s.Padding(0, 5), s.Gap(3), s.Align(s.Center), s.Radius(6)).Role(ui.RoleTab).Selected(active).Label(name)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if active {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					item.Background(options.Colors.TabActive)
				} else if item.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					item.Background(options.Colors.Hover)
				}
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if item.Clicked() && !active {
					options.Later(func() { options.SelectTab(i) })
				}
				item.Children(func() {
					// TODO(mygo 1.0): .TextColor(options.Colors.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(options.Colors.Text))
					button(options.Colors, "×", "Close browser tab", false).Style(s.Width(21), s.Height(21)).OnClick(func() {
						options.Later(func() { options.CloseTab(tab) })
					})
				})
			}
		})
		button(options.Colors, "⌄", "All browser tabs", false).PopoverMenuButton(func(m *ui.Menu) {
			for i, tab := range b.Tabs {
				name := tab.Title
				if name == "" {
					name = tab.URL
				}
				if name == "" {
					name = "New Tab"
				}
				m.Item(name).OnClick(func() {
					options.Later(func() { options.SelectTab(i) })
				})
			}
		})
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if options.CanNewTab && button(options.Colors, "+", "New browser tab", false).Clicked() {
			options.Later(options.NewTab)
		}
	})
}
