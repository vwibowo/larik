// Package theme provides terminal-native semantic styles shared by chat and
// settings. Only ANSI 0–15 palette entries are used: the terminal, not Larik,
// owns their RGB values. Text and backgrounds inherit terminal defaults.
package theme

import (
	"os"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
)

func noColor() bool { return os.Getenv("NO_COLOR") != "" }

func tone(index string) lipgloss.Style {
	s := lipgloss.NewStyle()
	if !noColor() {
		s = s.Foreground(lipgloss.Color(index))
	}
	return s
}

func Default() lipgloss.Style   { return lipgloss.NewStyle() }
func Muted() lipgloss.Style     { return Default().Faint(true) }
func Accent() lipgloss.Style    { return tone("3").Bold(true) }
func Warning() lipgloss.Style   { return tone("3") }
func Error() lipgloss.Style     { return tone("1") }
func Tool() lipgloss.Style      { return tone("4") }
func Plan() lipgloss.Style      { return tone("6").Bold(true) }
func Build() lipgloss.Style     { return tone("3").Bold(true) }
func Success() lipgloss.Style   { return tone("2") }
func Reasoning() lipgloss.Style { return tone("5") }
func Selection() lipgloss.Style { return Default().Reverse(true) }

// Composer keeps the input boundary quieter than its contents. ANSI 8 is the
// terminal's muted/bright-black slot; no fixed gray or text dimming is applied.
func Composer() lipgloss.Style {
	s := Default().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	if !noColor() {
		s = s.BorderForeground(lipgloss.Color("8"))
	}
	return s
}

// TextAreaStyles clears the components' built-in 256-color/dark backgrounds,
// including virtual cursor and selection defaults that are easy to overlook.
func TextAreaStyles() textarea.Styles {
	s := textarea.DefaultStyles(false)
	state := textarea.StyleState{
		Base: Default(), Text: Default(), Prompt: Accent(),
		LineNumber: Muted(), CursorLineNumber: Accent(), CursorLine: Default(),
		EndOfBuffer: Muted(), Placeholder: Muted(), Selection: Selection(),
	}
	s.Focused, s.Blurred = state, state
	s.Blurred.Prompt = Muted()
	s.Cursor.Color = nil // preserve the terminal's own cursor color
	return s
}

func TextInputStyles() textinput.Styles {
	s := textinput.DefaultStyles(false)
	state := textinput.StyleState{Text: Default(), Placeholder: Muted(), Suggestion: Muted(), Prompt: Accent()}
	s.Focused, s.Blurred = state, state
	s.Blurred.Prompt = Muted()
	s.Cursor.Color = nil
	return s
}
