package desktop

import (
	"bytes"
	"encoding/binary"
	"image/png"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// iconMark is Larik's mark, the TUI's three slanted bars.
var iconMark = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor">` +
	`<path d="M2 16 6.5 8h3L5 16zM8.25 16l4.5-8h3l-4.5 8zM14.5 16 19 8h3l-4.5 8z"/></svg>`))

const (
	larikIconBackground = "#221d1b"
	larikIconForeground = "#2dd4bf"
)

// iconView draws the app icon at size×size pixels, on the grid of macOS
// icons: a rounded square 824/1024 across, centred.
func iconView(size float32) func() {
	s := size / 1024
	return func() {
		c := ui.Current()
		c.Root().Style(style.Background(style.Transparent))
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Column().Style(style.Width(824*s), style.Height(824*s), style.Radius(185*s), style.Background(style.Hex(larikIconBackground)), style.BorderWidth(max(1, 6*s)), style.BorderColor(style.Hex("#3d3532")), style.Align(style.Center), style.Justify(style.Center), style.Shadow(style.BoxShadow{X: 0, Y: 10 * s, Blur: 24 * s, Spread: 0, Color: style.RGBA(0, 0, 0, 0.35)})).Children(func() {
				ui.Icon(iconMark).Style(style.FontSize(560*s), style.TextColor(style.Hex(larikIconForeground)))
			})
		})
	}
}

// iconPNG renders the icon as a PNG of size×size pixels.
func iconPNG(size int) ([]byte, error) {
	tt := ui.NewTester(iconView(float32(size)), float32(size), float32(size))
	tt.Frame()
	var buf bytes.Buffer
	err := png.Encode(&buf, tt.Image())
	return buf.Bytes(), err
}

// icns builds a macOS .icns file: a header, then a PNG for each size
// Finder and the Dock ask for.
func icns() ([]byte, error) {
	types := []struct {
		kind string
		size int
	}{
		{"ic11", 32}, {"ic12", 64}, {"ic07", 128}, {"ic13", 256}, {"ic08", 256},
		{"ic14", 512}, {"ic09", 512}, {"ic10", 1024},
	}
	rendered := map[int][]byte{}
	var body bytes.Buffer
	for _, t := range types {
		img, ok := rendered[t.size]
		if !ok {
			var err error
			if img, err = iconPNG(t.size); err != nil {
				return nil, err
			}
			rendered[t.size] = img
		}
		body.WriteString(t.kind)
		binary.Write(&body, binary.BigEndian, uint32(8+len(img)))
		body.Write(img)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	binary.Write(&out, binary.BigEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes(), nil
}
