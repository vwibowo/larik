package desktop

import (
	"embed"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Desktop's themes. Larik is the app's own look: translucent cards over the
// window's blur, and the palettes in style.go. The others come from
// opencode's themes (MIT, assets/themes/LICENSE): a light and a dark kind
// of each, which the Appearance setting picks between. A theme colors the
// whole window, not the terminals alone: the panes' cards, headers and
// borders, the sidebar and tabs, the palette, the Files, Database and
// Browser panes' controls, and the Settings window. It gives the window an
// opaque face in its background, so the window's blur is off while one is
// chosen.

//go:embed assets/themes/*.json
var themeAssets embed.FS

// larikThemeID names the built-in theme, which is the one when none is set.
const larikThemeID = "larik"

// themeVariant is one kind, light or dark, of a theme, with colors made
// opaque and readable. A few themes have no light kind of their own and
// give their dark one for it, so dark tells what the colors are, not which
// kind was asked for.
type themeVariant struct {
	dark bool

	// bg is the panes' face and panel the window's, around them; element
	// is the face of controls, over either.
	bg, panel, element         style.Color
	border, borderSubtle, ring style.Color
	text, muted                style.Color
	primary, danger            style.Color
	warning, success           style.Color
	// hues are the colors that tell the terminal's ANSI colors apart: the
	// theme's status and syntax colors.
	hues []style.Color
}

// desktopTheme is a theme to choose.
type desktopTheme struct {
	id, name    string
	light, dark themeVariant
}

func (t *desktopTheme) isLarik() bool { return t.id == larikThemeID }

func (t *desktopTheme) variant(dark bool) *themeVariant {
	if dark {
		return &t.dark
	}
	return &t.light
}

var themeNames = map[string]string{
	"catppuccin-frappe":    "Catppuccin Frappé",
	"catppuccin-macchiato": "Catppuccin Macchiato",
	"github":               "GitHub",
	"lucent-orng":          "Lucent Orng",
	"nightowl":             "Night Owl",
	"one-dark":             "One Dark",
	"osaka-jade":           "Osaka Jade",
	"rosepine":             "Rosé Pine",
	"synthwave84":          "Synthwave ’84",
	"tokyonight":           "Tokyo Night",
}

func themeName(id string) string {
	if name, ok := themeNames[id]; ok {
		return name
	}
	words := strings.Split(id, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

var themes struct {
	once sync.Once
	list []*desktopTheme
	byID map[string]*desktopTheme
}

// desktopThemes returns the themes to choose from: Larik, then the others
// by name.
func desktopThemes() []*desktopTheme {
	themes.once.Do(func() {
		themes.byID = map[string]*desktopTheme{larikThemeID: {id: larikThemeID, name: "Larik"}}
		entries, _ := themeAssets.ReadDir("assets/themes")
		for _, e := range entries {
			id, ok := strings.CutSuffix(e.Name(), ".json")
			if !ok {
				continue
			}
			data, err := themeAssets.ReadFile("assets/themes/" + e.Name())
			if err != nil {
				continue
			}
			if t, err := parseTheme(id, data); err == nil {
				themes.byID[id] = t
			}
		}
		for _, t := range themes.byID {
			if !t.isLarik() {
				themes.list = append(themes.list, t)
			}
		}
		sort.Slice(themes.list, func(i, j int) bool {
			return strings.ToLower(themes.list[i].name) < strings.ToLower(themes.list[j].name)
		})
		themes.list = append([]*desktopTheme{themes.byID[larikThemeID]}, themes.list...)
	})
	return themes.list
}

// themeByID returns the theme named id: Larik when there is none.
func themeByID(id string) *desktopTheme {
	desktopThemes()
	if t, ok := themes.byID[id]; ok {
		return t
	}
	return themes.byID[larikThemeID]
}

// activeTheme is the theme the preferences choose.
func activeTheme() *desktopTheme { return themeByID(prefs.Theme) }

// rawTheme is an opencode theme file: named colors, and the theme's colors
// as those, as hex, or as another color of the theme, each for light and
// dark windows.
type rawTheme struct {
	Defs  map[string]json.RawMessage `json:"defs"`
	Theme map[string]json.RawMessage `json:"theme"`
}

func parseTheme(id string, data []byte) (*desktopTheme, error) {
	var raw rawTheme
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return &desktopTheme{id: id, name: themeName(id), light: raw.variant(false), dark: raw.variant(true)}, nil
}

func (r *rawTheme) value(raw json.RawMessage, dark bool, depth int) (style.Color, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		var kinds struct{ Dark, Light json.RawMessage }
		if json.Unmarshal(raw, &kinds) != nil {
			return style.Color{}, false
		}
		pick := kinds.Light
		if dark {
			pick = kinds.Dark
		}
		if json.Unmarshal(pick, &s) != nil {
			return style.Color{}, false
		}
	}
	return r.ref(s, dark, depth)
}

func (r *rawTheme) ref(s string, dark bool, depth int) (style.Color, bool) {
	if depth > 8 || s == "" {
		return style.Color{}, false
	}
	switch {
	case s == "none" || s == "transparent":
		return style.Transparent, true
	case s[0] == '#':
		return hexColor(s)
	}
	for _, from := range []map[string]json.RawMessage{r.Defs, r.Theme} {
		if raw, ok := from[s]; ok {
			return r.value(raw, dark, depth+1)
		}
	}
	return style.Color{}, false
}

func (r *rawTheme) color(key string, dark bool) (style.Color, bool) {
	raw, ok := r.Theme[key]
	if !ok {
		return style.Color{}, false
	}
	return r.value(raw, dark, 0)
}

// hexColor reads #rrggbb and #rrggbbaa.
func hexColor(s string) (style.Color, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 && len(s) != 8 {
		return style.Color{}, false
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return style.Color{}, false
	}
	if len(s) == 6 {
		n = n<<8 | 0xff
	}
	// TODO(mygo 1.0): style.Color{…} literals are ignored by style attributes in 1.0 (unexported set flag): use s.RGB, s.RGBA or s.Hex
	return style.Color{R: uint8(n >> 24), G: uint8(n >> 16), B: uint8(n >> 8), A: uint8(n)}, true
}

// variant builds a kind of the theme. A color the file leaves out, or
// makes transparent as lucent-orng's backgrounds, comes from the ones it
// has: the faces are tints of the text over the background.
func (r *rawTheme) variant(dark bool) themeVariant {
	ink, paper := style.RGB(29, 29, 31), style.RGB(250, 250, 251)
	if dark {
		ink, paper = style.RGB(230, 230, 234), style.RGB(20, 20, 22)
	}
	get := func(key string, fallback style.Color) style.Color {
		if c, ok := r.color(key, dark); ok && c.A != 0 {
			return c
		}
		return fallback
	}
	primary := get("primary", style.RGB(10, 132, 255))
	bg := get("background", paper.Mix(primary, 0.05))
	bg = bg.Over(paper)
	// What the background is, which the file's light and dark kinds may not
	// say: the colors are made readable in that direction.
	dark = onColor(bg) == style.RGB(255, 255, 255)
	text := readable(get("text", ink).Over(bg), bg, 4.5, dark)
	muted := readable(get("textMuted", text.Mix(bg, 0.4)).Over(bg), bg, 3, dark)

	v := themeVariant{dark: dark, bg: bg, text: text, muted: muted}
	// The window around the panes and the controls over them differ from
	// the panes' face by a step that shows.
	v.panel = apart(get("backgroundPanel", bg.Mix(text, 0.05)).Over(bg), bg, text, 0.05)
	v.element = apart(get("backgroundElement", bg.Mix(text, 0.09)).Over(bg), v.panel, text, 0.06)
	v.border = get("border", bg.Mix(text, 0.2)).Over(bg)
	v.borderSubtle = get("borderSubtle", bg.Mix(text, 0.12)).Over(bg)
	v.ring = get("borderActive", primary).Over(bg)
	v.primary = readable(primary.Over(bg), bg, 3, dark)
	v.danger = readable(get("error", style.RGB(220, 70, 80)).Over(bg), bg, 3, dark)
	v.warning = readable(get("warning", style.RGB(220, 160, 40)).Over(bg), bg, 3, dark)
	v.success = readable(get("success", style.RGB(70, 170, 100)).Over(bg), bg, 3, dark)
	for _, key := range []string{"error", "success", "warning", "info", "primary", "secondary", "accent",
		"syntaxKeyword", "syntaxString", "syntaxType", "syntaxFunction", "syntaxVariable", "syntaxNumber"} {
		if c, ok := r.color(key, dark); ok && c.A != 0 {
			v.hues = append(v.hues, c.Over(bg))
		}
	}
	return v
}

// apart returns c, or when it is hardly different from base, a step from
// base toward toward.
func apart(c, base, toward style.Color, step float32) style.Color {
	if math.Abs(luminance(c)-luminance(base)) < 0.012 && distance(c, base) < 14 {
		return base.Mix(toward, step)
	}
	return c
}

func distance(a, b style.Color) float64 {
	return math.Abs(float64(a.R)-float64(b.R)) + math.Abs(float64(a.G)-float64(b.G)) + math.Abs(float64(a.B)-float64(b.B))
}

func channel(v uint8) float64 {
	f := float64(v) / 255
	if f <= 0.03928 {
		return f / 12.92
	}
	return math.Pow((f+0.055)/1.055, 2.4)
}

// luminance is the relative luminance of WCAG.
func luminance(c style.Color) float64 {
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}

func contrast(a, b style.Color) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// readable returns c, or c moved toward white (on dark faces) or black
// until its contrast with bg is at least floor, keeping its hue.
func readable(c, bg style.Color, floor float64, dark bool) style.Color {
	toward := style.RGB(0, 0, 0)
	if dark {
		toward = style.RGB(255, 255, 255)
	}
	out := c
	for i := 1; contrast(out, bg) < floor && i <= 20; i++ {
		out = c.Mix(toward, float32(i)*0.05)
	}
	return out
}

// onColor is the text color to put on c: white or black, whichever reads.
func onColor(c style.Color) style.Color {
	if contrast(style.RGB(255, 255, 255), c) >= contrast(style.RGB(0, 0, 0), c) {
		return style.RGB(255, 255, 255)
	}
	return style.RGB(0, 0, 0)
}

// hsl returns the hue in degrees, and the saturation and lightness, of c.
func hsl(c style.Color) (h, s, l float64) {
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	l = (hi + lo) / 2
	d := hi - lo
	if d == 0 {
		return 0, 0, l
	}
	s = d / (1 - math.Abs(2*l-1))
	switch hi {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h, s, l
}

func hueGap(a, b float64) float64 {
	d := math.Abs(a - b)
	return math.Min(d, 360-d)
}

// ansiHues are the hues of the ANSI colors red, green, yellow, blue,
// magenta and cyan.
var ansiHues = [6]float64{0, 125, 45, 220, 300, 185}

// terminal returns the colors for a terminal in the variant: its
// background and text, and ANSI colors taken from the theme's own colors
// nearest the hue of each; where it has none near, the Larik palette's,
// made readable.
func (v *themeVariant) terminal() *terminal.Theme {
	dark := v.dark
	fallback := lightTerm
	if dark {
		fallback = darkTerm
	}
	th := &terminal.Theme{Foreground: v.text, Background: v.bg, Cursor: v.text, Selection: v.primary.Alpha(0.26)}
	if !dark {
		th.Selection = v.primary.Alpha(0.2)
	}
	pal := &th.Palette
	pal[0] = v.bg.Mix(v.text, 0.16)
	pal[7] = v.text.Mix(v.bg, 0.12)
	pal[8] = v.muted
	pal[15] = v.text
	if !dark {
		pal[0] = v.text.Mix(v.bg, 0.12)
		pal[7] = v.bg.Mix(v.text, 0.28)
		pal[15] = v.bg.Mix(v.text, 0.1)
	}
	prefer := [6]style.Color{v.danger, v.success, v.warning, {}, {}, {}}
	// Two colors do not share a hue: a theme without a blue gives its
	// teal to one of blue and cyan, and the other keeps Larik's.
	used := map[style.Color]bool{}
	for i, hue := range ansiHues {
		slot := i + 1
		best, gap := fallback.Palette[slot], 40.0
		candidates := v.hues
		if prefer[i].A != 0 {
			candidates = append([]style.Color{prefer[i]}, candidates...)
		}
		for _, c := range candidates {
			c = readable(c, v.bg, 3.2, dark)
			if _, s, _ := hsl(c); s < 0.22 || used[c] {
				continue
			}
			h, _, _ := hsl(c)
			if d := hueGap(h, hue); d < gap {
				best, gap = c, d
			}
		}
		pal[slot] = readable(best, v.bg, 3.2, dark)
		used[pal[slot]] = true
		toward := style.RGB(255, 255, 255)
		if !dark {
			toward = style.RGB(0, 0, 0)
		}
		pal[slot+8] = readable(pal[slot].Mix(toward, 0.2), v.bg, 3.2, dark)
	}
	return th
}

// uiTheme returns the MyGo theme for windows in the variant, which the
// widgets inside take their colors from.
func (v *themeVariant) uiTheme() *ui.Theme {
	dark := v.dark
	base := ui.LightTheme()
	if dark {
		base = ui.DarkTheme()
	}
	t := *base
	t.Dark = dark
	t.Background = v.panel
	// Controls take the face they sit on, outlined by Border: a field or a
	// select in a pane is not a darker slab on the theme's face. They show
	// a tint of the text while hovered or pressed.
	t.Surface = style.Transparent
	t.SurfaceHover = v.text.Alpha(0.08)
	t.SurfacePressed = v.text.Alpha(0.14)
	t.Border = v.border
	t.Text, t.TextMuted = v.text, v.muted
	t.Accent = v.primary
	t.AccentHover = v.primary.Mix(v.text, 0.12)
	t.AccentPressed = v.primary.Mix(v.text, 0.22)
	t.AccentText = onColor(v.primary)
	t.Danger, t.Warning, t.Success = v.danger, v.warning, v.success
	t.Selection = v.primary.Alpha(0.3)
	t.Focus = v.ring
	t.Scrollbar = v.text.Alpha(0.32)
	return &t
}

// colors returns the app's colors for windows in the variant.
func (v *themeVariant) colors() *colors {
	dark := v.dark
	shadow, shadowFocused := float32(0.08), float32(0.14)
	hover, pressed := float32(0.05), float32(0.1)
	if dark {
		shadow, shadowFocused = 0.3, 0.45
		hover, pressed = 0.07, 0.13
	}
	black := style.RGB(0, 0, 0)
	return &colors{
		themed: true,
		window: v.panel,
		accent: v.primary,

		card:          v.bg,
		cardBorder:    v.borderSubtle,
		focusBorder:   v.ring,
		shadow:        black.Alpha(shadow),
		shadowFocused: black.Alpha(shadowFocused),

		text:      v.text,
		textMuted: v.muted,
		textFaint: v.muted.Mix(v.bg, 0.3),
		iconMuted: v.muted,
		hover:     v.text.Alpha(hover),
		pressed:   v.text.Alpha(pressed),

		track:       v.text.Alpha(0.05),
		trackBorder: v.borderSubtle,
		tabActive:   v.element,
		tabSep:      v.border,
		tileRim:     v.text.Alpha(0.2),

		busy:      v.success,
		attention: v.warning,
		exited:    v.muted.Mix(v.bg, 0.3),

		panel:       v.element,
		panelBorder: v.border,
		panelSel:    v.primary.Alpha(0.2),
		backdrop:    black.Alpha(0.28),
	}
}

type themeKey struct {
	id   string
	dark bool
}

var (
	themeCache sync.Map // themeKey → *themeBuilt
	themeByUI  sync.Map // *ui.Theme → *themeBuilt, for the frame's theme
)

type themeBuilt struct {
	ui     *ui.Theme
	colors *colors
}

func (t *desktopTheme) built(dark bool) *themeBuilt {
	key := themeKey{t.id, dark}
	if b, ok := themeCache.Load(key); ok {
		return b.(*themeBuilt)
	}
	v := t.variant(dark)
	b := &themeBuilt{ui: v.uiTheme(), colors: v.colors()}
	actual, _ := themeCache.LoadOrStore(key, b)
	built := actual.(*themeBuilt)
	themeByUI.Store(built.ui, built)
	return built
}

// applyDesktopTheme gives the frame the chosen theme's, when it is not
// Larik. It runs first in a window's view, before the colors are taken.
func applyDesktopTheme() {
	c := ui.Current()
	if t := activeTheme(); !t.isLarik() {
		c.SetTheme(t.built(c.Theme().Dark).ui)
	}
}

// preview is the terminal colors the theme's card in Settings shows.
func (t *desktopTheme) preview(dark bool) *terminal.Theme {
	if t.isLarik() {
		if dark {
			return darkTerm
		}
		return lightTerm
	}
	return t.variant(dark).terminal()
}
