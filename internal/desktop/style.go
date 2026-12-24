package desktop

import (
	_ "embed"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// colors are the app's own, in light and dark windows.
type colors struct {
	// themed is set for the colors of a theme other than Larik's, which are
	// opaque: window is the window's face around the panes, and accent
	// colors links, drop targets and selections.
	themed         bool
	window, accent s.Color

	card, cardBorder, focusBorder s.Color
	shadow, shadowFocused         s.Color

	text, textMuted, textFaint, iconMuted s.Color
	hover, pressed                        s.Color

	track, trackBorder, tabActive, tabSep s.Color
	tileRim                               s.Color

	busy, attention, exited s.Color

	panel, panelBorder, panelSel, backdrop s.Color
}

var lightColors = colors{
	accent: s.Hex("#0a84ff"),

	card:          s.RGBA(255, 255, 255, 0.66),
	cardBorder:    s.RGBA(255, 255, 255, 0.72),
	focusBorder:   s.RGBA(0, 0, 0, 0.3),
	shadow:        s.RGBA(60, 40, 50, 0.07),
	shadowFocused: s.RGBA(60, 40, 50, 0.12),

	text:      s.Hex("#1d1d1f"),
	textMuted: s.Hex("#636366"),
	textFaint: s.Hex("#8e8e93"),
	iconMuted: s.Hex("#8a8a8f"),
	hover:     s.RGBA(0, 0, 0, 0.055),
	pressed:   s.RGBA(0, 0, 0, 0.1),

	track:       s.RGBA(255, 255, 255, 0.34),
	trackBorder: s.RGBA(255, 255, 255, 0.45),
	tabActive:   s.RGBA(255, 255, 255, 0.97),
	tabSep:      s.RGBA(0, 0, 0, 0.13),
	tileRim:     s.RGBA(255, 255, 255, 0.95),

	busy:      s.Hex("#34a853"),
	attention: s.Hex("#f59e0b"),
	exited:    s.Hex("#a1a1a6"),

	panel:       s.RGBA(252, 252, 253, 0.97),
	panelBorder: s.RGBA(0, 0, 0, 0.08),
	panelSel:    s.RGBA(46, 111, 208, 0.12),
	backdrop:    s.RGBA(40, 20, 40, 0.06),
}

var darkColors = colors{
	accent: s.Hex("#0a84ff"),

	card:          s.RGBA(20, 20, 24, 0.5),
	cardBorder:    s.RGBA(255, 255, 255, 0.05),
	focusBorder:   s.RGBA(255, 255, 255, 0.2),
	shadow:        s.RGBA(0, 0, 0, 0.25),
	shadowFocused: s.RGBA(0, 0, 0, 0.4),

	text:      s.Hex("#f2f2f7"),
	textMuted: s.Hex("#aeaeb2"),
	textFaint: s.Hex("#8e8e93"),
	iconMuted: s.Hex("#98989d"),
	hover:     s.RGBA(255, 255, 255, 0.08),
	pressed:   s.RGBA(255, 255, 255, 0.14),

	track:       s.RGBA(255, 255, 255, 0.06),
	trackBorder: s.RGBA(255, 255, 255, 0.06),
	tabActive:   s.RGBA(255, 255, 255, 0.14),
	tabSep:      s.RGBA(255, 255, 255, 0.14),
	tileRim:     s.RGBA(255, 255, 255, 0.22),

	busy:      s.Hex("#4ade80"),
	attention: s.Hex("#fbbf24"),
	exited:    s.Hex("#636366"),

	panel:       s.RGBA(38, 38, 42, 0.97),
	panelBorder: s.RGBA(255, 255, 255, 0.1),
	panelSel:    s.RGBA(108, 178, 255, 0.18),
	backdrop:    s.RGBA(0, 0, 0, 0.2),
}

func colorsOf() *colors {
	c := ui.Current()
	if t := activeTheme(); !t.isLarik() {
		// The frame has the theme's MyGo theme once the window's view set it.
		if b, ok := themeByUI.Load(c.Theme()); ok {
			return b.(*themeBuilt).colors
		}
		return t.built(c.Theme().Dark).colors
	}
	if c.Theme().Dark {
		return &darkColors
	}
	return &lightColors
}

//go:embed assets/fonts/JetBrainsMono-Regular.ttf
var fontRegular []byte

//go:embed assets/fonts/JetBrainsMono-Bold.ttf
var fontBold []byte

//go:embed assets/fonts/JetBrainsMono-Italic.ttf
var fontItalic []byte

//go:embed assets/fonts/JetBrainsMono-BoldItalic.ttf
var fontBoldItalic []byte

func registerFonts() {
	for _, f := range [][]byte{fontRegular, fontBold, fontItalic, fontBoldItalic} {
		ui.RegisterFont(f, "JetBrains Mono")
	}
}

var termFont = terminal.Font{Family: "JetBrains Mono, SF Mono, Menlo, monospace", Size: 11.6, LineHeight: 1.0}

// The terminals' colors: soft ink on the panes' paper, and the dark kind.
var lightTerm = &terminal.Theme{
	Foreground: s.Hex("#2a2d31"),
	Background: s.Hex("#fbfbfb"),
	Cursor:     s.Hex("#3a3d42"),
	Selection:  s.RGBA(46, 111, 208, 0.2),
	Palette: [16]s.Color{
		s.Hex("#2a2d31"), s.Hex("#c2465a"), s.Hex("#4e8e5f"), s.Hex("#b07a1e"),
		s.Hex("#2e6fd0"), s.Hex("#9050c8"), s.Hex("#1e8c9c"), s.Hex("#8a8d93"),
		s.Hex("#6e7178"), s.Hex("#d9566b"), s.Hex("#5ba671"), s.Hex("#c89026"),
		s.Hex("#4a8fe0"), s.Hex("#a56bd8"), s.Hex("#2ba2b3"), s.Hex("#b5b8be"),
	},
}

var darkTerm = &terminal.Theme{
	Foreground: s.Hex("#e6e6ea"),
	Background: s.Hex("#1e1e22"),
	Cursor:     s.Hex("#e6e6ea"),
	Selection:  s.RGBA(108, 178, 255, 0.28),
	Palette: [16]s.Color{
		s.Hex("#3a3a40"), s.Hex("#ff6b7f"), s.Hex("#7bd88f"), s.Hex("#e5c07b"),
		s.Hex("#6cb2ff"), s.Hex("#c792ea"), s.Hex("#56d4dd"), s.Hex("#d0d0d6"),
		s.Hex("#6e6e78"), s.Hex("#ff8c9c"), s.Hex("#9be8a8"), s.Hex("#f2d28a"),
		s.Hex("#8ec5ff"), s.Hex("#d7a8f2"), s.Hex("#7fe3ea"), s.Hex("#ffffff"),
	},
}

// selectedTerminalThemes returns the terminals' colors in light and dark
// windows: the chosen theme's.
func selectedTerminalThemes() (*terminal.Theme, *terminal.Theme) {
	t := activeTheme()
	return t.preview(false), t.preview(true)
}
