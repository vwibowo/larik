package theme

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSemanticPaletteAndInheritedBackgrounds(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	for _, tc := range []struct {
		name, index string
		style       lipgloss.Style
	}{
		{"accent", "3", Accent()}, {"warning", "3", Warning()}, {"error", "1", Error()},
		{"tool", "4", Tool()}, {"plan", "6", Plan()}, {"build", "3", Build()},
		{"success", "2", Success()}, {"reasoning", "5", Reasoning()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !reflect.DeepEqual(tc.style.GetForeground(), lipgloss.Color(tc.index)) {
				t.Fatal("not a terminal palette entry")
			}
			if !reflect.DeepEqual(tc.style.GetBackground(), Default().GetBackground()) {
				t.Fatal("forced background")
			}
		})
	}
	for _, style := range []lipgloss.Style{Default(), Muted(), Selection()} {
		if !reflect.DeepEqual(style.GetForeground(), Default().GetForeground()) || !reflect.DeepEqual(style.GetBackground(), Default().GetBackground()) {
			t.Fatal("default or selection style forces colors")
		}
	}
}

func TestNoColorSemanticAndInputStyles(t *testing.T) {
	for _, value := range []string{"1", "true", "0"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("NO_COLOR", value) // any nonempty value opts out
			plain := Default()
			for _, style := range []lipgloss.Style{Accent(), Warning(), Error(), Tool(), Plan(), Build(), Success(), Reasoning(), Muted(), Selection()} {
				if !reflect.DeepEqual(style.GetForeground(), plain.GetForeground()) || !reflect.DeepEqual(style.GetBackground(), plain.GetBackground()) {
					t.Fatal("NO_COLOR ignored")
				}
			}
			area, input := TextAreaStyles(), TextInputStyles()
			if area.Cursor.Color != nil || input.Cursor.Color != nil {
				t.Fatal("input overrides terminal cursor")
			}
			for _, style := range []lipgloss.Style{area.Focused.Text, area.Blurred.Text, area.Focused.Prompt, area.Focused.Placeholder, area.Focused.Selection, input.Focused.Prompt, input.Blurred.Text, input.Blurred.Suggestion} {
				if !reflect.DeepEqual(style.GetForeground(), plain.GetForeground()) || !reflect.DeepEqual(style.GetBackground(), plain.GetBackground()) {
					t.Fatal("input ignores NO_COLOR")
				}
			}
		})
	}
}

func TestMarkdownOnlyUsesTerminalPalette(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	encoded, err := json.Marshal(Markdown())
	if err != nil {
		t.Fatal(err)
	}
	var document any
	if err := json.Unmarshal(encoded, &document); err != nil {
		t.Fatal(err)
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for key, value := range x {
				if key == "background_color" {
					t.Fatal("Markdown forces a background")
				}
				if key == "color" {
					n, e := strconv.Atoi(fmt.Sprint(value))
					if e != nil || n < 0 || n > 15 {
						t.Fatalf("non-native color %v", value)
					}
				}
				walk(value)
			}
		case []any:
			for _, value := range x {
				walk(value)
			}
		}
	}
	walk(document)
	style := Markdown()
	if style.CodeBlock.Chroma != nil || style.CodeBlock.Theme != "" {
		t.Fatal("fixed syntax palette installed")
	}
}

func TestMarkdownRenderingAndNoColor(t *testing.T) {
	const body = "# Heading\n\nNormal text with **bold**, *emphasis*, `inline`, and [link](https://example.com).\n\n```go\nfunc hello() { return }\n```\n\n- [x] Done\n"
	for _, noColor := range []string{"", "1"} {
		t.Run("NO_COLOR="+noColor, func(t *testing.T) {
			t.Setenv("NO_COLOR", noColor)
			r, err := glamour.NewTermRenderer(glamour.WithStyles(Markdown()), glamour.WithWordWrap(60))
			if err != nil {
				t.Fatal(err)
			}
			out, err := r.Render(body)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Heading", "Normal text", "inline", "func hello() { return }", "Done"} {
				if !strings.Contains(ansi.Strip(out), want) {
					t.Fatalf("lost %q: %s", want, out)
				}
			}
			if strings.Contains(out, "38;2;") || strings.Contains(out, "48;2;") || strings.Contains(out, "48;5;") {
				t.Fatal("fixed colors/background escaped into Markdown")
			}
			if noColor != "" && regexp.MustCompile(`\x1b\[[0-9;:]*m`).MatchString(out) {
				t.Fatal("NO_COLOR Markdown contains SGR")
			}
			if noColor == "" && !strings.Contains(out, "\x1b[") {
				t.Fatal("Markdown styling was lost")
			}
		})
	}
}

func TestInputDefaultsUseTerminalColors(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	area, input := TextAreaStyles(), TextInputStyles()
	if area.Cursor.Color != nil || input.Cursor.Color != nil {
		t.Fatal("fixed cursor color")
	}
	for _, style := range []lipgloss.Style{area.Focused.Base, area.Blurred.Base, area.Focused.Text, area.Blurred.Text, area.Focused.CursorLine, input.Focused.Text, input.Blurred.Text} {
		if !reflect.DeepEqual(style.GetForeground(), Default().GetForeground()) || !reflect.DeepEqual(style.GetBackground(), Default().GetBackground()) {
			t.Fatal("input text inherits a fixed light/dark color")
		}
	}
}

func TestComposerOnlyMutesItsBorder(t *testing.T) {
	for _, noColor := range []string{"", "1"} {
		t.Run("NO_COLOR="+noColor, func(t *testing.T) {
			t.Setenv("NO_COLOR", noColor)
			style := Composer()
			if !reflect.DeepEqual(style.GetForeground(), Default().GetForeground()) || !reflect.DeepEqual(style.GetBackground(), Default().GetBackground()) || style.GetFaint() {
				t.Fatal("composer dims or recolors input text")
			}
			want := Default().GetForeground()
			if noColor == "" {
				want = lipgloss.Color("8")
			}
			for _, border := range []any{style.GetBorderTopForeground(), style.GetBorderRightForeground(), style.GetBorderBottomForeground(), style.GetBorderLeftForeground()} {
				if !reflect.DeepEqual(border, want) {
					t.Fatalf("border color %v, want %v", border, want)
				}
			}
		})
	}
}
