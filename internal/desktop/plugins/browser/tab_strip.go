package browser

import (
	"github.com/egoist/mygo/ui"
	"net/url"
	"slices"
)

func TabStrip(c *ui.Context, options ViewOptions) {
	b := options.State
	ui.Row(c).Height(32).Padding(2, 5).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Gap(2).ClipX().Role(ui.RoleTabList).Label("Browser tabs").Children(func() {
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
				item := ui.Row(c.Key(tab)).Height(27).Basis(150).Shrink(1).MinWidth(70).Padding(0, 5).
					Gap(3).AlignItems(ui.Center).Radius(6).Role(ui.RoleTab).Selected(active).Label(name)
				if active {
					item.Background(options.Colors.TabActive)
				} else if item.Hovered() {
					item.Background(options.Colors.Hover)
				}
				if item.Clicked() && !active {
					options.Later(func() { options.SelectTab(i) })
				}
				item.Children(func() {
					ui.Text(c, name).Grow(1).MinWidth(0).FontSize(11.5).SingleLine().Ellipsis("…").TextColor(options.Colors.Text)
					if button(c, options.Colors, "×", "Close browser tab", false).Size(21, 21).Clicked() {
						options.Later(func() { options.CloseTab(tab) })
					}
				})
			}
		})
		button(c, options.Colors, "⌄", "All browser tabs", false).PopoverMenuButton(func(m *ui.Menu) {
			for i, tab := range b.Tabs {
				name := tab.Title
				if name == "" {
					name = tab.URL
				}
				if name == "" {
					name = "New Tab"
				}
				if m.Item(name).Chosen() {
					options.Later(func() { options.SelectTab(i) })
				}
			}
		})
		if options.CanNewTab && button(c, options.Colors, "+", "New browser tab", false).Clicked() {
			options.Later(options.NewTab)
		}
	})
}
