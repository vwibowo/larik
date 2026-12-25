package desktop

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestGlyphsHaveIcons checks every icon given an SF Symbol has its SVG,
// which other systems and a macOS without the symbol draw.
func TestGlyphsHaveIcons(t *testing.T) {
	for name := range sfSymbols {
		if icon(name) == nil {
			t.Errorf("no SVG for %q", name)
		}
	}
}

// TestGlyphButtonKeepsItsName checks a header button reads as itself,
// with the symbol or the SVG inside it.
func TestGlyphButtonKeepsItsName(t *testing.T) {
	for _, sf := range []bool{false, true} {
		old := useSFSymbols
		useSFSymbols = sf
		k := &colors{text: style.RGB(0, 0, 0), iconMuted: style.RGB(90, 90, 90)}
		tt := ui.NewTester(func() { iconButton(k, "columns-2", "Split Right", 26, 16) }, 100, 100)
		tt.Frame()
		if _, ok := tt.AccessNamed("Split Right"); !ok {
			t.Errorf("sf=%v: the button lost its name", sf)
		}
		if _, ok := tt.AccessNamed("rectangle.split.2x1"); ok {
			t.Errorf("sf=%v: the symbol's own name shows", sf)
		}
		useSFSymbols = old
	}
}
