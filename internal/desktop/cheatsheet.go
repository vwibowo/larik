package desktop

import (
	"runtime"
	"strings"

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
func (a *App) cheatSheet(c *ui.Context, k *colors) {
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
	ui.DialogBase(c, &a.cheatOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(k.backdrop).Padding(40, 24)
		panel.Width(860).MaxWidthPercent(100).MaxHeightPercent(100).Radius(16).Background(k.panel).Border(1, k.panelBorder).
			Shadow(0, 24, 60, -8, ui.RGBA(0, 0, 0, 0.28)).Clip().Label("Keyboard shortcuts")
		ui.Row(c).Padding(14, 18).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(k.panelBorder).Children(func() {
			ui.Icon(c, icon("keyboard")).Size(18, 18).TextColor(k.textMuted)
			ui.Text(c, "Keyboard Shortcuts").FontSize(15).FontWeight(700).TextColor(k.text).Shrink(0)
			ui.TextInputBase(c, &a.cheatQuery).Grow(1).MinWidth(0).FontSize(13.5).Placeholder("Filter").
				Label("Filter shortcuts").AutoFocus()
			edit := ui.ButtonBase(c).Padding(3, 6).Radius(6).Role(ui.RoleButton).Label("Customize shortcuts").
				Cursor(ui.CursorPointer).Shrink(0)
			edit.Children(func() { ui.Text(c, "Customize…").FontSize(12.5).TextColor(k.accent) })
			if edit.Clicked() {
				a.cheatOpen = false
				a.openShortcutSettings()
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			if len(groups) == 0 {
				ui.Text(c, "No matching shortcuts").FontSize(13).TextColor(k.textFaint).Padding(18)
				return
			}
			ui.Row(c).Padding(10, 18, 18, 18).Gap(28).AlignItems(ui.Start).Children(func() {
				for ci, col := range cols {
					ui.Column(c.Key(ci)).Grow(1).Basis(0).MinWidth(0).Gap(14).Children(func() {
						for _, g := range col {
							a.cheatGroupView(c.Key(g.name), k, g)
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

func (a *App) cheatGroupView(c *ui.Context, k *colors, g cheatGroup) {
	ui.Column(c).Gap(1).Children(func() {
		ui.Text(c, g.name).FontSize(11.5).FontWeight(700).TextColor(k.textFaint).Padding(6, 0, 4, 0)
		for i, r := range g.rows {
			ui.Row(c.Key(i)).MinHeight(24).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, r.title).FontSize(12.5).TextColor(k.text).Grow(1).MinWidth(0).MaxLines(2).Ellipsis("…")
				ui.Text(c, r.keys).FontSize(12).TextColor(k.textMuted).Padding(1, 7).Radius(5).Background(k.hover).Shrink(0)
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
