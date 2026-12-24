package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type paneDropPlace uint8

const (
	paneDropNone paneDropPlace = iota
	paneDropLeft
	paneDropRight
	paneDropTop
	paneDropBottom
	paneDropCenter
)

// paneDropAt uses the middle half of a card for a swap. The outer bands
// dock on an edge; left and right own the corners.
func paneDropAt(x, y, width, height float32) paneDropPlace {
	if width <= 0 || height <= 0 || x < 0 || y < 0 || x > width || y > height {
		return paneDropNone
	}
	nx, ny := x/width, y/height
	switch {
	case nx < 0.25:
		return paneDropLeft
	case nx > 0.75:
		return paneDropRight
	case ny < 0.25:
		return paneDropTop
	case ny > 0.75:
		return paneDropBottom
	default:
		return paneDropCenter
	}
}

func drawPaneDropTargets(p *ui.Painter, r ui.Rect, selected paneDropPlace, dark bool, k *colors) {
	w, h := r.W, r.H
	fill, border := s.Hex("#eaf4ff"), s.Hex("#64a9f4")
	if dark {
		fill, border = s.Hex("#dbeeff"), s.Hex("#a8d2ff")
	}
	if k.themed {
		fill, border = k.accent, k.accent
	}
	zones := [...]struct {
		place paneDropPlace
		rect  ui.Rect
	}{
		{paneDropLeft, ui.Rect{X: r.X, Y: r.Y, W: w * 0.25, H: h}},
		{paneDropRight, ui.Rect{X: r.X + w*0.75, Y: r.Y, W: w * 0.25, H: h}},
		{paneDropTop, ui.Rect{X: r.X + w*0.25, Y: r.Y, W: w * 0.5, H: h * 0.25}},
		{paneDropBottom, ui.Rect{X: r.X + w*0.25, Y: r.Y + h*0.75, W: w * 0.5, H: h * 0.25}},
		{paneDropCenter, ui.Rect{X: r.X + w*0.25, Y: r.Y + h*0.25, W: w * 0.5, H: h * 0.5}},
	}
	for _, zone := range zones {
		fillAlpha, borderAlpha, borderWidth := float32(0.16), float32(0.38), float32(1)
		if dark {
			fillAlpha, borderAlpha = 0.08, 0.42
		}
		if zone.place == selected {
			fillAlpha, borderAlpha, borderWidth = 0.62, 1, 2
			if dark {
				fillAlpha = 0.24
			}
		}
		p.Fill(zone.rect, fill.Alpha(fillAlpha), 5)
		outline := zone.rect
		outline.X, outline.Y = outline.X+1, outline.Y+1
		outline.W, outline.H = outline.W-2, outline.H-2
		p.Border(outline, border.Alpha(borderAlpha), borderWidth, 5)
	}
}
