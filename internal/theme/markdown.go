package theme

import (
	glamouransi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
)

func ptr[T any](v T) *T { return &v }

// Markdown uses palette indices for emphasis and leaves prose and fenced code
// on the terminal's default foreground/background. No dark Chroma theme is
// installed: it would reintroduce fixed RGB colors and background fills.
func Markdown() glamouransi.StyleConfig {
	s := styles.ASCIIStyleConfig
	if noColor() {
		return s
	}
	s.Heading.Bold, s.Heading.Color = ptr(true), ptr("3")
	s.Strong = glamouransi.StylePrimitive{Bold: ptr(true)}
	s.Emph = glamouransi.StylePrimitive{Italic: ptr(true)}
	s.Strikethrough = glamouransi.StylePrimitive{CrossedOut: ptr(true)}
	s.Link.Color, s.Link.Underline = ptr("4"), ptr(true)
	s.LinkText.Color = ptr("4")
	s.Image.Color, s.ImageText.Color = ptr("5"), ptr("5")
	s.Code.Color = ptr("6")
	s.DefinitionTerm.Bold = ptr(true)
	return s
}
