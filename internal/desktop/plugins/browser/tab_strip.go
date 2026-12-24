package browser

import (
	"net/url"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

// tabName is what a tab's strip item and menu entry say.
func tabName(tab *Tab, host bool) string {
	name := tab.Title
	if name == "" && tab.URL != "" {
		if u, err := url.Parse(tab.URL); host && err == nil && u.Host != "" {
			name = u.Host
		} else {
			name = tab.URL
		}
	}
	if name == "" {
		name = "New Tab"
	}
	return name
}

func TabStrip(options ViewOptions) {
	b := options.State
	rev := options.Rev
	tabs := pane.Live(rev, func() []*Tab { return slices.Clone(b.Tabs) })
	ui.Row().Style(s.Height(32), s.Padding(2, 5), s.Gap(4), s.Align(s.Center)).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Overflow(s.ClipX)).Role(ui.RoleTabList).Label("Browser tabs").Children(func() {
			ui.For(tabs, func(tab *Tab) *Tab { return tab }, func(tab *Tab) {
				active := pane.Bool(rev, func() bool { return b.Current == tab })
				name := pane.Live(rev, func() string { return tabName(tab, true) })
				item := ui.Row().Style(s.Height(27), s.Basis(150), s.Shrink(1), s.MinWidth(70), s.Padding(0, 5), s.Gap(3), s.Align(s.Center), s.Radius(6),
					s.Hover(s.Background(options.Colors.Hover)),
					s.When(active, s.Background(options.Colors.TabActive)),
				).Role(ui.RoleTab).Selected(active).Label(name)
				item.OnClick(func() {
					if i := slices.Index(b.Tabs, tab); i >= 0 && b.Current != tab {
						options.Later(func() { options.SelectTab(i) })
					}
				})
				item.Children(func() {
					ui.Text(name).Style(s.Grow(1), s.MinWidth(0), s.FontSize(11.5), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(options.Colors.Text))
					button(options.Colors, "×", "Close browser tab", false).Style(s.Width(21), s.Height(21)).OnClick(func() {
						options.Later(func() { options.CloseTab(tab) })
					})
				})
			})
		})
		button(options.Colors, "⌄", "All browser tabs", false).PopoverMenuButton(func(m *ui.Menu) {
			for i, tab := range b.Tabs {
				m.Item(tabName(tab, false)).OnClick(func() {
					options.Later(func() { options.SelectTab(i) })
				})
			}
		})
		if options.CanNewTab {
			button(options.Colors, "+", "New browser tab", false).OnClick(func() {
				options.Later(options.NewTab)
			})
		}
	})
}
