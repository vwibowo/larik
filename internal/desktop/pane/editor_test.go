package pane

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// A see-through editor tints a diff for the pane's color, not for white:
// its Background is that color, opaque, and left unpainted.
func TestSeeThroughKeepsThePaneColor(t *testing.T) {
	theme := &ui.Theme{Background: s.RGBA(30, 30, 32, 180)}
	et := editor.DefaultTheme(theme)
	SeeThrough(et, theme)
	if !et.Transparent || et.Background != s.RGBA(30, 30, 32, 255) {
		t.Fatalf("background %+v transparent %v", et.Background, et.Transparent)
	}
}
