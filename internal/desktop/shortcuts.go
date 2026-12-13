package desktop

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

var shortcutCommandList = func() []*command { return nil }

func init() { shortcutCommandList = func() []*command { return commands } }

// Custom bindings use a platform-neutral primary modifier; menu accelerators
// and Windows' UI key handler both read this same representation.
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
		ui.KeyEnter: "Enter", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown"}[k]
}

func capturedShortcut(mods ui.Modifiers, key ui.Key) (string, error) {
	primary := ui.Ctrl
	if runtime.GOOS == "darwin" {
		primary = ui.Cmd
	}
	if mods&primary == 0 {
		return "", fmt.Errorf("Hold %s with a key", map[bool]string{true: "Command", false: "Control"}[runtime.GOOS == "darwin"])
	}
	if mods & ^(primary|ui.Shift|ui.Alt) != 0 {
		return "", fmt.Errorf("Unsupported modifier combination")
	}
	k := shortcutKey(key)
	if k == "" {
		return "", fmt.Errorf("Choose a letter, number, function, arrow, or supported punctuation key")
	}
	if (k == "Q" || k == "H" || k == "M") && mods == primary {
		return "", fmt.Errorf("This key is reserved by the operating system")
	}
	parts := []string{"CmdOrCtrl"}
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
	acc = strings.Replace(acc, "CmdOrCtrl+", "Primary+", 1)
	if runtime.GOOS == "darwin" {
		return strings.Replace(acc, "Cmd+", "Primary+", 1)
	}
	return strings.Replace(acc, "Ctrl+", "Primary+", 1)
}

func parseCustomShortcut(acc string) (ui.Modifiers, ui.Key, bool) {
	parts := strings.Split(acc, "+")
	if len(parts) < 2 || parts[0] != "CmdOrCtrl" {
		return 0, 0, false
	}
	mods := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mods = ui.Cmd
	}
	for _, part := range parts[1 : len(parts)-1] {
		switch part {
		case "Alt":
			mods |= ui.Alt
		case "Shift":
			mods |= ui.Shift
		default:
			return 0, 0, false
		}
	}
	k := parts[len(parts)-1]
	for _, candidate := range []ui.Key{ui.KeyComma, ui.KeyEqual, ui.KeyMinus, ui.KeyPeriod, ui.KeySlash, ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyEnter, ui.KeyPageUp, ui.KeyPageDown} {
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
			if otherAcc == "" {
				otherAcc = other.Accel
			}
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
	return cmd.Accel
}

func effectiveKeys(cmd *command) string {
	if acc := prefs.Shortcuts[cmd.Title]; acc != "" {
		return shortcutLabel(acc)
	}
	return cmd.Keys
}

func shortcutLabel(acc string) string {
	if runtime.GOOS != "darwin" {
		return strings.Replace(acc, "CmdOrCtrl+", "Ctrl+", 1)
	}
	parts := strings.Split(acc, "+")
	if len(parts) < 2 {
		return acc
	}
	label := ""
	for _, part := range parts[1 : len(parts)-1] {
		switch part {
		case "Alt":
			label += "⌥"
		case "Shift":
			label += "⇧"
		}
	}
	label += "⌘"
	key := parts[len(parts)-1]
	if glyph := map[string]string{"Left": "←", "Right": "→", "Up": "↑", "Down": "↓", "Enter": "↩", "PageUp": "⇞", "PageDown": "⇟"}[key]; glyph != "" {
		key = glyph
	}
	return label + key
}

func (a *App) shortcutConflict(target *command, acc string) string {
	for _, cmd := range shortcutCommandList() {
		if cmd != target && shortcutID(effectiveAccel(cmd)) == shortcutID(acc) {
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
