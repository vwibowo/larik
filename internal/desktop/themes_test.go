package desktop

import (
	"image/color"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestThemesAreTheListed(t *testing.T) {
	want := strings.Fields(`aura ayu carbonfox cobalt2 cursor dracula everforest flexoki catppuccin catppuccin-frappe
		catppuccin-macchiato github gruvbox kanagawa material matrix mercury monokai nightowl nord one-dark orng
		lucent-orng osaka-jade palenight rosepine solarized synthwave84 tokyonight vercel vesper zenburn`)
	list := desktopThemes()
	if list[0].id != larikThemeID {
		t.Fatalf("first theme = %q, want Larik", list[0].id)
	}
	got := map[string]bool{}
	for _, th := range list[1:] {
		got[th.id] = true
	}
	for _, id := range want {
		if !got[id] {
			t.Errorf("theme %s is missing", id)
		}
		delete(got, id)
	}
	if len(got) != 0 {
		t.Errorf("themes that were not asked for: %v", got)
	}
	for _, id := range []string{"opencode", "opencode-classic"} {
		if themeByID(id).id == id {
			t.Errorf("%s should not be a theme", id)
		}
	}
	for i := 2; i < len(list); i++ {
		if strings.ToLower(list[i-1].name) > strings.ToLower(list[i].name) {
			t.Errorf("%q is listed before %q", list[i-1].name, list[i].name)
		}
	}
	if n := themeByID("nightowl").name; n != "Night Owl" {
		t.Errorf("name = %q", n)
	}
}

// Every kind of every theme reads: its text and its terminals' colors on its
// panes' face, and its faces tell apart.
func TestThemeVariantsAreReadable(t *testing.T) {
	for _, th := range desktopThemes() {
		if th.isLarik() {
			continue
		}
		for _, dark := range []bool{false, true} {
			v := th.variant(dark)
			kind := map[bool]string{false: "light", true: "dark"}[dark]
			if v.bg.A != 255 || v.panel.A != 255 || v.element.A != 255 {
				t.Errorf("%s %s: a face is not opaque", th.id, kind)
			}
			if got := contrast(v.text, v.bg); got < 4.5 {
				t.Errorf("%s %s: text contrast %.1f", th.id, kind, got)
			}
			if got := contrast(v.muted, v.bg); got < 3 {
				t.Errorf("%s %s: muted text contrast %.1f", th.id, kind, got)
			}
			if distance(v.panel, v.bg) < 6 {
				t.Errorf("%s %s: the window and the panes look alike", th.id, kind)
			}
			if v.dark != (luminance(v.bg) < 0.18) && luminance(v.bg) > 0.1 && luminance(v.bg) < 0.4 {
				t.Logf("%s %s: a middling background", th.id, kind)
			}
			term := v.terminal()
			for i, c := range term.Palette {
				if i == 0 || i == 7 || i == 15 {
					continue // black and the whites may sit near the background
				}
				if got := contrast(c, v.bg); got < 2.9 {
					t.Errorf("%s %s: ansi color %d contrast %.1f", th.id, kind, i, got)
				}
			}
			distinct := map[s.Color]bool{}
			for _, c := range term.Palette[1:7] {
				distinct[c] = true
			}
			if len(distinct) < 5 {
				t.Errorf("%s %s: only %d different ANSI colors", th.id, kind, len(distinct))
			}
		}
	}
}

// A theme with no light kind of its own gives its dark one for it, with
// colors made for what it is.
func TestThemeWithoutLightKindStaysReadable(t *testing.T) {
	aura := themeByID("aura")
	if !aura.light.dark || !aura.dark.dark {
		t.Fatalf("aura: light dark=%v, dark dark=%v", aura.light.dark, aura.dark.dark)
	}
	if got := aura.built(false).ui; !got.Dark {
		t.Error("aura's light kind should be a dark MyGo theme")
	}
}

func TestThemeFollowsAppearance(t *testing.T) {
	nord := themeByID("nord")
	if nord.light.bg == nord.dark.bg || luminance(nord.light.bg) < luminance(nord.dark.bg) {
		t.Fatalf("nord light %v dark %v", nord.light.bg, nord.dark.bg)
	}
	if nord.dark.bg != s.Hex("#2e3440") {
		t.Errorf("nord dark background = %v, want its nord0", nord.dark.bg)
	}
	// lucent-orng's backgrounds are transparent in its file: it gets faces.
	lucent := themeByID("lucent-orng")
	if lucent.dark.bg.A != 255 || lucent.dark.bg == lucent.dark.panel {
		t.Errorf("lucent-orng dark faces: %+v", lucent.dark)
	}
}

func TestSelectedThemeColorsTerminals(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	light, dark := selectedTerminalThemes()
	if light != lightTerm || dark != darkTerm {
		t.Fatal("Larik's terminals are not the app's own colors")
	}
	prefs.Theme = "dracula"
	light, dark = selectedTerminalThemes()
	d := themeByID("dracula")
	if dark.Background != d.dark.bg || light.Background != d.light.bg || dark.Foreground != d.dark.text {
		t.Fatalf("dracula terminals: %v on %v", dark.Foreground, dark.Background)
	}
}

func TestThemeSettingIsValidated(t *testing.T) {
	for in, want := range map[string]string{
		`{"theme":"nord"}`:             "nord",
		`{"theme":"larik"}`:            "",
		`{"theme":"opencode"}`:         "",
		`{"theme":"no-such-theme"}`:    "",
		`{"lightTerminalTheme":"Foo"}`: "", // the old setting is ignored
	} {
		got, err := decodeSettings([]byte(in))
		if err != nil || got.Theme != want {
			t.Errorf("%s: theme %q, %v; want %q", in, got.Theme, err, want)
		}
	}
}

// With a theme chosen the window is the theme's, down to the pixels: the
// panes' face in their background and the window around them in its panel.
func TestThemePaintsWindowAndPanes(t *testing.T) {
	sidebarTestPrefs(t)
	prefs.Theme = "nord"
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1100, 800)
	tt.SetDark(true)
	tt.Frame()
	v := &themeByID("nord").dark
	img := tt.Image()
	scale := float64(img.Bounds().Dx()) / 1100
	at := func(x, y float64) color.RGBA {
		return color.RGBAModel.Convert(img.At(int(x*scale), int(y*scale))).(color.RGBA)
	}
	near := func(got color.RGBA, c s.Color) bool {
		d := func(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
		return d(got.R, c.R) <= 2 && d(got.G, c.G) <= 2 && d(got.B, c.B) <= 2
	}
	want := func(c s.Color) color.RGBA { return color.RGBA{c.R, c.G, c.B, 255} }
	b := a.tab().Focus.bounds
	if got := at(float64(b.X+b.W/2), float64(b.Y+b.H-14)); !near(got, v.bg) {
		t.Errorf("pane face = %v, want %v", got, want(v.bg))
	}
	if got := at(300, 2); !near(got, v.panel) {
		t.Errorf("window = %v, want %v", got, want(v.panel))
	}
	tt.SetDark(false)
	tt.Frame()
	img = tt.Image()
	v = &themeByID("nord").light
	if got := at(float64(b.X+b.W/2), float64(b.Y+b.H-14)); !near(got, v.bg) {
		t.Errorf("light pane face = %v, want %v", got, want(v.bg))
	}
}

// Controls in the panes, fields and selects, have no fill of their own: they
// show the theme's face under them.
func TestThemeControlsAreTransparent(t *testing.T) {
	for _, th := range desktopThemes() {
		if th.isLarik() {
			continue
		}
		for _, dark := range []bool{false, true} {
			got := th.built(dark).ui
			if got.Surface.A != 0 || got.Border.A != 255 {
				t.Errorf("%s dark=%v: surface %v, border %v", th.id, dark, got.Surface, got.Border)
			}
		}
	}
}
