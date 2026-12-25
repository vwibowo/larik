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

// paneDropZones are the drop targets of a card of r, in the order of their
// places.
func paneDropZones(r ui.Rect) [5]struct {
	place paneDropPlace
	rect  ui.Rect
} {
	w, h := r.W, r.H
	return [...]struct {
		place paneDropPlace
		rect  ui.Rect
	}{
		{paneDropLeft, ui.Rect{X: r.X, Y: r.Y, W: w * 0.25, H: h}},
		{paneDropRight, ui.Rect{X: r.X + w*0.75, Y: r.Y, W: w * 0.25, H: h}},
		{paneDropTop, ui.Rect{X: r.X + w*0.25, Y: r.Y, W: w * 0.5, H: h * 0.25}},
		{paneDropBottom, ui.Rect{X: r.X + w*0.25, Y: r.Y + h*0.75, W: w * 0.5, H: h * 0.25}},
		{paneDropCenter, ui.Rect{X: r.X + w*0.25, Y: r.Y + h*0.25, W: w * 0.5, H: h * 0.5}},
	}
}

// paneDropZone is the rect of place in a card of r, inset as its glass
// shows it: nothing for paneDropNone.
func paneDropZone(r ui.Rect, place paneDropPlace) ui.Rect {
	for _, zone := range paneDropZones(r) {
		if zone.place == place {
			z := zone.rect
			return ui.Rect{X: z.X + paneDropInset, Y: z.Y + paneDropInset, W: max(0, z.W-2*paneDropInset), H: max(0, z.H-2*paneDropInset)}
		}
	}
	return ui.Rect{}
}

// paneDropInset keeps the glass of the chosen zone off the card's edges.
const paneDropInset = 6

// paneDropColors are the drop targets' fill and outline.
func paneDropColors(dark bool, k *colors) (fill, border s.Color) {
	fill, border = s.Hex("#eaf4ff"), s.Hex("#64a9f4")
	if dark {
		fill, border = s.Hex("#dbeeff"), s.Hex("#a8d2ff")
	}
	if k.themed {
		fill, border = k.accent, k.accent
	}
	return fill, border
}

// drawPaneDropTargets outlines the zones a pane may be dropped on but
// selected, which a pane of glass shows (paneCard).
func drawPaneDropTargets(p *ui.Painter, r ui.Rect, selected paneDropPlace, dark bool, k *colors) {
	fill, border := paneDropColors(dark, k)
	for _, zone := range paneDropZones(r) {
		if zone.place == selected {
			continue
		}
		fillAlpha, borderAlpha := float32(0.16), float32(0.38)
		if dark {
			fillAlpha, borderAlpha = 0.08, 0.42
		}
		p.Fill(zone.rect, fill.Alpha(fillAlpha), 5)
		outline := zone.rect
		outline.X, outline.Y = outline.X+1, outline.Y+1
		outline.W, outline.H = outline.W-2, outline.H-2
		p.Border(outline, border.Alpha(borderAlpha), 1, 5)
	}
}
