package desktop

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// cheatRow is a line of the keyboard cheat sheet: what a key does, and
// the key as the menus show it.
type cheatRow struct{ title, keys string }

// cheatGroup is a titled block of the cheat sheet.
type cheatGroup struct {
	name string
	rows []cheatRow
}

// keyLabel writes a key with modifiers as this system shows it: "⇧⌘R" on
// macOS, "Ctrl+Shift+R" elsewhere. Cmd is Command on macOS and Control
// elsewhere, as ui.Cmd is.
func keyLabel(mods ui.Modifiers, key string) string {
	if runtime.GOOS == "darwin" {
		var b strings.Builder
		for _, m := range []struct {
			mod ui.Modifiers
			s   string
		}{{ui.Ctrl, "⌃"}, {ui.Alt, "⌥"}, {ui.Shift, "⇧"}, {ui.Super, "⌘"}} {
			if mods&m.mod != 0 {
				b.WriteString(m.s)
			}
		}
		return b.String() + key
	}
	if mods&ui.Super != 0 {
		mods = mods&^ui.Super | ui.Ctrl
	}
	var parts []string
	for _, m := range []struct {
		mod ui.Modifiers
		s   string
	}{{ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if mods&m.mod != 0 {
			parts = append(parts, m.s)
		}
	}
	return strings.Join(append(parts, key), "+")
}

// cmdKey is the primary modifier: Command on macOS, Control elsewhere.
const cmdKey = ui.Super

// enterKey and the others name keys as this system's menus do.
func enterKey() string {
	if runtime.GOOS == "darwin" {
		return "↩"
	}
	return "Enter"
}

func backspaceKey() string {
	if runtime.GOOS == "darwin" {
		return "⌫"
	}
	return "Backspace"
}

func arrowKeys() (left, right, up, down string) {
	if runtime.GOOS == "darwin" {
		return "←", "→", "↑", "↓"
	}
	return "Left", "Right", "Up", "Down"
}

// cmdRow is a command's line, with its key as bound now; a command with no
// key is left out.
func cmdRow(cmd *command, title string) []cheatRow {
	keys := effectiveKeys(cmd)
	if keys == "" {
		return nil
	}
	if title == "" {
		title = strings.TrimSuffix(cmd.Title, "…")
	}
	return []cheatRow{{title, keys}}
}

// arrowRows shows four commands on the arrows as one line while they keep
// their default keys, and one line each once any is rebound.
func arrowRows(title string, cmds ...*command) []cheatRow {
	same := true
	for _, cmd := range cmds {
		if prefs.Shortcuts[cmd.Title] != "" || cmd.Keys == "" {
			same = false
		}
	}
	if same {
		l, r, u, d := arrowKeys()
		prefix := strings.TrimSuffix(cmds[0].Keys, l)
		if runtime.GOOS != "darwin" {
			prefix = strings.TrimSuffix(cmds[0].Keys, "Left")
		}
		arrows := l + r + u + d
		if runtime.GOOS != "darwin" {
			arrows = "arrows"
		}
		return []cheatRow{{title, prefix + arrows}}
	}
	var rows []cheatRow
	for _, cmd := range cmds {
		rows = append(rows, cmdRow(cmd, "")...)
	}
	return rows
}

// cheatGroups lists every keyboard shortcut of the window, as bound now.
func (a *App) cheatGroups() []cheatGroup {
	join := func(parts ...[]cheatRow) []cheatRow {
		var rows []cheatRow
		for _, p := range parts {
			rows = append(rows, p...)
		}
		return rows
	}
	left, right, _, _ := arrowKeys()
	tabKeys := keyLabel(cmdKey, "1") + "–9"
	if runtime.GOOS != "darwin" {
		tabKeys = showTabKey(1).String() + "–9"
	}
	groups := []cheatGroup{
		{"Tabs", join(
			cmdRow(&cmdNewTab, ""), cmdRow(&cmdOpenFolder, ""), cmdRow(&cmdCloseTab, ""),
			cmdRow(&cmdReopenClosed, ""), cmdRow(&cmdNextTab, ""), cmdRow(&cmdPrevTab, ""),
			[]cheatRow{{"Next and Previous Tab", keyLabel(ui.Ctrl, "Tab") + ", " + keyLabel(ui.Ctrl|ui.Shift, "Tab")},
				{"Show Tab 1–8, 9 for the Last", tabKeys}},
			cmdRow(&cmdRenameTab, ""), cmdRow(&cmdLatestUnread, ""),
		)},
		{"Panes", join(
			cmdRow(&cmdSplitRight, ""), cmdRow(&cmdSplitDown, ""), cmdRow(&cmdClosePane, ""),
			cmdRow(&cmdZoom, ""), cmdRow(&cmdEqualize, ""), cmdRow(&cmdRestart, ""),
			arrowRows("Focus Pane", &cmdFocusLeft, &cmdFocusRight, &cmdFocusUp, &cmdFocusDown),
			arrowRows("Move Pane", &cmdSwapLeft, &cmdSwapRight, &cmdSwapUp, &cmdSwapDown),
			arrowRows("Move Divider", &cmdGrowLeft, &cmdGrowRight, &cmdGrowUp, &cmdGrowDown),
		)},
		{"Window", join(
			cmdRow(&cmdPalette, ""), cmdRow(&cmdPalette2, ""), cmdRow(&cmdActivity, ""),
			cmdRow(&cmdSidebar, ""), cmdRow(&cmdSearchPanes, ""), cmdRow(&cmdMachines, ""),
			cmdRow(&cmdBigger, ""), cmdRow(&cmdSmaller, ""), cmdRow(&cmdActualSize, ""),
			cmdRow(&cmdSettings, ""), cmdRow(&cmdCheatSheet, ""), cmdRow(&cmdEndAll, ""),
		)},
	}
	if runtime.GOOS == "darwin" {
		groups[2].rows = append(groups[2].rows, cheatRow{quitLabel(), "⌘Q"})
	}
	terminal := cmdRow(&cmdClear, "")
	terminal = append(terminal, cmdRow(&cmdClearScroll, "")...)
	if runtime.GOOS == "darwin" {
		terminal = append(terminal, cheatRow{"Start and End of Line", keyLabel(cmdKey, left) + ", " + keyLabel(cmdKey, right)})
	}
	groups = append(groups, cheatGroup{"Terminal", terminal})

	var empty []cheatRow
	for _, plugin := range panePlugins.All() {
		if !a.paneOffered(plugin.Kind) {
			continue
		}
		keys := plugin.Shortcut
		if plugin.Default {
			keys = enterKey() + " or " + keys
		}
		empty = append(empty, cheatRow{"Open " + plugin.Name, keys})
	}
	empty = append(empty, cheatRow{"Open launcher 1 to 9", "1–9"}, cheatRow{"Change folder", "O"})
	groups = append(groups, cheatGroup{"New Pane", empty})

	if prefs.browserOn() {
		back, forward := keyLabel(cmdKey, "["), keyLabel(cmdKey, "]")
		if runtime.GOOS != "darwin" {
			back, forward = keyLabel(ui.Alt, left), keyLabel(ui.Alt, right)
		}
		groups = append(groups, cheatGroup{"Browser", []cheatRow{
			{"Address bar", keyLabel(cmdKey, "L")},
			{"Reload", keyLabel(cmdKey, "R")},
			{"Reload without cache", keyLabel(cmdKey|ui.Shift, "R")},
			{"Find in page", keyLabel(cmdKey, "F")},
			{"Back", back},
			{"Forward", forward},
			{"New page tab", keyLabel(cmdKey, "T")},
			{"Close page tab", keyLabel(cmdKey, "W")},
			{"Reopen page tab", keyLabel(cmdKey|ui.Shift, "T")},
			{"Print", keyLabel(cmdKey, "P")},
			{"Developer tools", keyLabel(cmdKey|ui.Alt, "I")},
			{"Stop loading", "Esc"},
		}})
	}
	groups = append(groups,
		cheatGroup{"Files", []cheatRow{
			{"Refresh", keyLabel(cmdKey, "R")},
			{"Find files", keyLabel(cmdKey, "F")},
			{"Select all", keyLabel(cmdKey, "A")},
			{"Move to Trash", keyLabel(cmdKey, backspaceKey())},
			{"Clear selection or search", "Esc"},
		}},
		cheatGroup{"Database", []cheatRow{
			{"Run query", keyLabel(cmdKey, enterKey())},
			{"Refresh", keyLabel(cmdKey, "R")},
			{"Copy selected cells", keyLabel(cmdKey, "C")},
			{"Clear object search", "Esc"},
		}},
		cheatGroup{"Machines and Sidebar", []cheatRow{
			{"Switch to machine 1 to 9", "1–9"},
			{"Add a machine", "N"},
			{"Close the picker", "Esc"},
			{"Sidebar search: clear, then back to the pane", "Esc"},
		}},
	)
	return groups
}

// filterCheat keeps the rows whose text or group matches q.
func filterCheat(groups []cheatGroup, q string) []cheatGroup {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return groups
	}
	var out []cheatGroup
	for _, g := range groups {
		if strings.Contains(strings.ToLower(g.name), q) {
			out = append(out, g)
			continue
		}
		var rows []cheatRow
		for _, r := range g.rows {
			if strings.Contains(strings.ToLower(r.title), q) || strings.Contains(strings.ToLower(r.keys), q) {
				rows = append(rows, r)
			}
		}
		if len(rows) > 0 {
			out = append(out, cheatGroup{g.name, rows})
		}
	}
	return out
}

func (a *App) openCheatSheet() {
	if a.cheatOpen {
		a.cheatOpen = false
		return
	}
	a.paletteOpen, a.hostOpen, a.renaming = false, false, nil
	a.cheatOpen, a.cheatQuery = true, ""
	a.focusReq = nil // the filter takes the focus
	if a.win != nil {
		a.win.Invalidate()
	}
}

// cheatSheet draws every keyboard shortcut over the window, in two
// columns, with a filter.
func (a *App) cheatSheet(k *colors) {
	if !a.cheatOpen {
		return
	}
	groups := filterCheat(a.cheatGroups(), a.cheatQuery)
	// Two columns, the groups dealt to the shorter one.
	var cols [2][]cheatGroup
	var heights [2]int
	for _, g := range groups {
		i := 0
		if heights[1] < heights[0] {
			i = 1
		}
		cols[i] = append(cols[i], g)
		heights[i] += len(g.rows) + 2
	}
	was := a.cheatOpen
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep a.cheatOpen in a *ui.Signal and pass it
	ui.DialogBase(&a.cheatOpen, func(backdrop, panel ui.Element) {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		backdrop.Background(k.backdrop).Padding(40, 24)
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MaxHeightPercent is an attribute now: put s.MaxHeight(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MaxWidthPercent is an attribute now: put s.MaxWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		panel.Width(860).MaxWidthPercent(100).MaxHeightPercent(100).Radius(16).Background(k.panel).Border(1, k.panelBorder).
			Shadow(0, 24, 60, -8, style.RGBA(0, 0, 0, 0.28)).Clip().Label("Keyboard shortcuts")
		// TODO(mygo 1.0): .BorderColor(k.panelBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Padding(14, 18), style.Gap(12), style.Align(style.Center), style.BorderColor(k.panelBorder), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon("keyboard")).Style(style.Width(18), style.Height(18), style.TextColor(k.textMuted))
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Keyboard Shortcuts").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(k.text), style.NoShrink(true))
			// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep a.cheatQuery in a *ui.Signal and pass it
			ui.TextInputBase(&a.cheatQuery).Placeholder("Filter").Style(style.Grow(1), style.MinWidth(0), style.FontSize(13.5)).
				Label("Filter shortcuts").AutoFocus()
			edit := ui.ButtonBase().Style(style.Padding(3, 6), style.Radius(6), style.Cursor(style.CursorPointer), style.NoShrink(true)).Role(ui.RoleButton).Label("Customize shortcuts")

			edit.Children(func() {
				// TODO(mygo 1.0): .TextColor(k.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Customize…").Style(style.FontSize(12.5), style.TextColor(k.accent))
			})
			// TODO(mygo 1.0): this handler changes a.cheatOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			edit.OnClick(func() {
				a.cheatOpen = false
				a.openShortcutSettings()
			})
		})
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(groups) == 0 {
				// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("No matching shortcuts").Style(style.FontSize(13), style.TextColor(k.textFaint), style.Padding(18))
				return
			}
			ui.Row().Style(style.Padding(10, 18, 18, 18), style.Gap(28), style.Align(style.Start)).Children(func() {
				for ci, col := range cols {
					ui.Column().Key(ci).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(14)).Children(func() {
						for _, g := range col {
							// TODO(mygo 1.0): cheatGroupView no longer takes a context: give the key to the element it makes with .Key
							a.cheatGroupView(k, g)
						}
					})
				}
			})
		})
	})
	if was && !a.cheatOpen {
		if t := a.tab(); t != nil && a.focusReq == nil {
			a.focusReq = t.Focus
		}
	}
}

func (a *App) cheatGroupView(k *colors, g cheatGroup) {
	ui.Column().Style(style.Gap(1)).Children(func() {
		// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(g.name).Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(k.textFaint), style.Padding(6, 0, 4, 0))
		for i, r := range g.rows {
			ui.Row().Key(i).Style(style.MinHeight(24), style.Gap(12), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(r.title).Style(style.FontSize(12.5), style.TextColor(k.text), style.Grow(1), style.MinWidth(0), style.MaxLines(2), style.Ellipsis("…"))
				// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(r.keys).Style(style.FontSize(12), style.TextColor(k.textMuted), style.Padding(1, 7), style.Radius(5), style.Background(k.hover), style.NoShrink(true))
			})
		}
	})
}

// openShortcutSettings shows Settings at Keyboard Shortcuts.
func (a *App) openShortcutSettings() {
	for i, e := range settingsEntries {
		if e.title == "Keyboard Shortcuts" {
			a.settingsSection = i
		}
	}
	a.openSettings()
}
