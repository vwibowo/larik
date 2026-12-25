package desktop

import (
	"runtime"

	"github.com/egoist/mygo/plugins/sfsymbols"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sfSymbols names the SF Symbol that stands for each of the icons the
// pane headers' and the Task Board's buttons show, on macOS. An icon
// without one, and every icon on another system, is the SVG of icon().
var sfSymbols = map[string]string{
	"x":               "xmark",
	"plus":            "plus",
	"check":           "checkmark",
	"columns-2":       "rectangle.split.2x1",
	"rows-2":          "rectangle.split.1x2",
	"maximize-2":      "arrow.up.left.and.arrow.down.right",
	"minimize-2":      "arrow.down.right.and.arrow.up.left",
	"users":           "person.2",
	"command":         "command",
	"pencil":          "pencil",
	"trash-2":         "trash",
	"rotate-ccw":      "arrow.counterclockwise",
	"undo-2":          "arrow.uturn.backward",
	"arrow-up":        "arrow.up",
	"arrow-down":      "arrow.down",
	"pause":           "pause",
	"play":            "play",
	"settings-2":      "slider.horizontal.3",
	"list-checks":     "checklist",
	"square-terminal": "apple.terminal",
}

// useSFSymbols tells whether glyph draws SF Symbols: on macOS, where the
// system has them; tests set it to compare.
var useSFSymbols = runtime.GOOS == "darwin"

// glyph draws the icon of name size DIPs square in color: the SF Symbol
// that stands for it on macOS, drawn by the system as its own controls'
// are, else, or where the system lacks it, the icon's SVG.
func glyph(name string, size float32, color func() style.Color) ui.Element {
	if sf := sfSymbols[name]; useSFSymbols && sf != "" {
		sym := sfsymbols.Symbol(sf).Size(size).Natural().Weight(sfsymbols.Medium).Fallback(icon(name))
		ui.Watch(color, func(c, _ style.Color) { sym.Color(c) })
		// The button around it says what it does; the symbol's own name
		// would only repeat it.
		return sym.Element.Role(ui.RoleNone)
	}
	return ui.Icon(icon(name)).Style(style.Width(size), style.Height(size), style.TextColor(color))
}
