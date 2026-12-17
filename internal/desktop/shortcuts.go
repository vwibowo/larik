package desktop

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

var shortcutCommandList = func() []*command { return nil }
var macPresetAccels = map[*command]string{}

func init() { shortcutCommandList = func() []*command { return commands } }

// Custom bindings use CmdOrCtrl for the platform's primary modifier and
// explicit names for Control, Super, and Alt when chosen separately.
func shortcutKey(k ui.Key) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return fmt.Sprintf("F%d", int(k-ui.KeyF1)+1)
	}
	return map[ui.Key]string{ui.KeyComma: ",", ui.KeyEqual: "=", ui.KeyMinus: "-", ui.KeyPeriod: ".", ui.KeySlash: "/", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]",
		ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
		ui.KeyEnter: "Enter", ui.KeyTab: "Tab", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown"}[k]
}

func capturedShortcut(mods ui.Modifiers, key ui.Key) (string, error) {
	primary := ui.Ctrl
	if runtime.GOOS == "darwin" {
		primary = ui.Super
	}
	if mods&(ui.Ctrl|ui.Super|ui.Alt) == 0 {
		return "", fmt.Errorf("Hold Control, %s, or %s with a key", map[bool]string{true: "Command", false: "Super"}[runtime.GOOS == "darwin"], map[bool]string{true: "Option", false: "Alt"}[runtime.GOOS == "darwin"])
	}
	if mods & ^(ui.Ctrl|ui.Super|ui.Shift|ui.Alt) != 0 {
		return "", fmt.Errorf("Unsupported modifier combination")
	}
	// On macOS, Control with a key is a terminal control character
	// (Control+C, Control+D, Control+R): a shortcut there would take it
	// from the shell. Command or Option must come with it.
	if runtime.GOOS == "darwin" && mods&^ui.Shift == ui.Ctrl {
		return "", fmt.Errorf("Control alone is used by terminal programs; add Command or Option")
	}
	k := shortcutKey(key)
	if k == "" {
		return "", fmt.Errorf("Choose a letter, number, function, arrow, or supported punctuation key")
	}
	if (k == "Q" || k == "H" || k == "M") && mods == primary {
		return "", fmt.Errorf("This key is reserved by the operating system")
	}
	var parts []string
	if mods&primary != 0 {
		parts = append(parts, "CmdOrCtrl")
		mods &^= primary
	}
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "Super")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	acc := strings.Join(append(parts, k), "+")
	if reservedBrowserShortcut(acc) {
		return "", fmt.Errorf("This key is reserved for Browser or tab navigation")
	}
	return acc, nil
}

func reservedBrowserShortcut(acc string) bool {
	switch acc {
	case "CmdOrCtrl+L", "CmdOrCtrl+F", "CmdOrCtrl+R", "CmdOrCtrl+Shift+T", "CmdOrCtrl+Shift+I", "CmdOrCtrl+Alt+I":
		return true
	}
	for i := 1; i <= 9; i++ {
		if acc == fmt.Sprintf("CmdOrCtrl+%d", i) {
			return true
		}
	}
	return false
}

func shortcutID(acc string) string {
	if mods, key, ok := parseCustomShortcut(acc); ok {
		return fmt.Sprintf("%d:%d", mods, key)
	}
	return acc
}

func parseCustomShortcut(acc string) (ui.Modifiers, ui.Key, bool) {
	parts := strings.Split(acc, "+")
	if len(parts) < 2 {
		return 0, 0, false
	}
	var mods ui.Modifiers
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "CmdOrCtrl", "Cmd":
			if runtime.GOOS == "darwin" {
				mods |= ui.Super
			} else {
				mods |= ui.Ctrl
			}
		case "Ctrl":
			mods |= ui.Ctrl
		case "Super":
			mods |= ui.Super
		case "Alt":
			mods |= ui.Alt
		case "Shift":
			mods |= ui.Shift
		default:
			return 0, 0, false
		}
	}
	k := parts[len(parts)-1]
	for _, candidate := range []ui.Key{ui.KeyComma, ui.KeyEqual, ui.KeyMinus, ui.KeyPeriod, ui.KeySlash, ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyEnter, ui.KeyTab, ui.KeyPageUp, ui.KeyPageDown} {
		if shortcutKey(candidate) == k {
			return mods, candidate, true
		}
	}
	if len(k) == 1 && k[0] >= 'A' && k[0] <= 'Z' {
		return mods, ui.KeyA + ui.Key(k[0]-'A'), true
	}
	if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
		return mods, ui.Key0 + ui.Key(k[0]-'0'), true
	}
	for candidate := ui.KeyF1; candidate <= ui.KeyF12; candidate++ {
		if shortcutKey(candidate) == k {
			return mods, candidate, true
		}
	}
	return 0, 0, false
}

func parsePresetShortcut(acc string) (ui.Modifiers, ui.Key, bool) {
	return parseCustomShortcut(acc)
}

func validatedShortcuts(saved map[string]string) map[string]string {
	if len(saved) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, cmd := range shortcutCommandList() {
		acc, ok := saved[cmd.Title]
		if !ok {
			continue
		}
		mods, key, valid := parseCustomShortcut(acc)
		if !valid {
			continue
		}
		if canonical, err := capturedShortcut(mods, key); err == nil && canonical == acc {
			out[cmd.Title] = acc
		}
	}
	bad := map[string]bool{}
	for _, cmd := range shortcutCommandList() {
		acc := out[cmd.Title]
		if acc == "" {
			continue
		}
		for _, other := range shortcutCommandList() {
			if other == cmd {
				continue
			}
			otherAcc := out[other.Title]
			if otherAcc != "" && shortcutID(otherAcc) == shortcutID(acc) {
				bad[cmd.Title] = true
				break
			}
		}
	}
	for title := range bad {
		delete(out, title)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func effectiveAccel(cmd *command) string {
	if acc := prefs.Shortcuts[cmd.Title]; acc != "" {
		return acc
	}
	acc := presetAccel(cmd)
	if acc != "" {
		for title, custom := range prefs.Shortcuts {
			if title != cmd.Title && shortcutID(custom) == shortcutID(acc) {
				return ""
			}
		}
	}
	return acc
}

func presetAccel(cmd *command) string {
	if prefs.KeyboardPreset == "windows" {
		switch cmd {
		case &cmdNextTab:
			return "Ctrl+Tab"
		case &cmdPrevTab:
			return "Ctrl+Shift+Tab"
		}
	}
	if prefs.KeyboardPreset == "mac" {
		return macPresetAccels[cmd]
	}
	if (prefs.KeyboardPreset == "linux" || prefs.KeyboardPreset == "windows") && runtime.GOOS == "darwin" {
		if cmd.Other != (shortcut{}) {
			return cmd.Other.String()
		}
		return ""
	}
	return cmd.Accel
}

func effectiveKeys(cmd *command) string {
	if effectiveAccel(cmd) == "" {
		return ""
	}
	if prefs.KeyboardPreset != "" || prefs.Shortcuts[cmd.Title] != "" {
		return shortcutLabel(effectiveAccel(cmd))
	}
	return cmd.Keys
}

func shortcutLabel(acc string) string {
	if runtime.GOOS != "darwin" {
		acc = strings.Replace(acc, "CmdOrCtrl+", "Ctrl+", 1)
		return strings.Replace(acc, "Cmd+", "Ctrl+", 1)
	}
	parts := strings.Split(acc, "+")
	if len(parts) < 2 {
		return acc
	}
	var ctrl, alt, shift, cmd bool
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "Ctrl":
			ctrl = true
		case "Alt":
			alt = true
		case "Shift":
			shift = true
		case "Cmd", "CmdOrCtrl", "Super":
			cmd = true
		}
	}
	label := ""
	if ctrl {
		label += "⌃"
	}
	if alt {
		label += "⌥"
	}
	if shift {
		label += "⇧"
	}
	if cmd {
		label += "⌘"
	}
	key := parts[len(parts)-1]
	if glyph := map[string]string{"Left": "←", "Right": "→", "Up": "↑", "Down": "↓", "Enter": "↩", "PageUp": "⇞", "PageDown": "⇟"}[key]; glyph != "" {
		key = glyph
	}
	return label + key
}

func (a *App) shortcutConflict(target *command, acc string) string {
	for _, cmd := range shortcutCommandList() {
		if cmd != target && prefs.Shortcuts[cmd.Title] != "" && shortcutID(prefs.Shortcuts[cmd.Title]) == shortcutID(acc) {
			return cmd.Title
		}
	}
	return ""
}

func (a *App) refreshMenuShortcuts() {
	for cmd, items := range a.menuCommands {
		acc := effectiveAccel(cmd)
		if a.settingsRecording != "" {
			acc = ""
		}
		for _, item := range items {
			item.SetAccelerator(acc)
		}
	}
}
