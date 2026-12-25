package pane

import (
	"github.com/egoist/mygo/plugins/loading"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/locales"
)

// Spinner is the indicator a pane shows beside text that tells of work
// under way, in the theme's muted text color. It paints 30 times a
// second: it may show for as long as a slow query runs.
func Spinner(size float32) ui.Element {
	return loading.Arc(loading.Options{Size: size, Color: s.Palette.TextMuted, FrameRate: 30}).Label(locales.Loading)
}
