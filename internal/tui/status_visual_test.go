package tui

import (
	"larik-rook/internal/theme"
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestContextStatusSeverityPalette(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	m, _, _ := newTestModel(t)
	window := 1000
	m.ag.Cfg.ContextWindow = &window
	for _, tc := range []struct {
		used  int
		color string
	}{
		{1, "4"}, {699, "4"}, {700, "3"}, {899, "3"}, {900, "1"}, {1200, "1"},
	} {
		m.meta.LastContext = tc.used
		if got := m.contextStatusStyle().GetForeground(); !reflect.DeepEqual(got, lipgloss.Color(tc.color)) {
			t.Fatalf("context %d: got %v, want %s", tc.used, got, tc.color)
		}
	}
	m.ag.Cfg.ContextWindow = nil
	if !reflect.DeepEqual(m.contextStatusStyle().GetForeground(), dim.GetForeground()) {
		t.Fatal("unknown window received a severity color")
	}
}

func TestStatusModeBadgeAndNarrowWidths(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	m, _, _ := newTestModel(t)
	m.opt.Title = "openai/gpt-6.1-sol"
	window := 1100000
	m.ag.Cfg.ContextWindow = &window
	m.meta.LastContext = 67000
	m.meta.ContextSource = "reported"
	for _, mode := range []string{"plan", "build"} {
		m.ag.Cfg.Mode = mode
		m.width = 180
		text := ansi.Strip(m.meter())
		for _, want := range []string{m.opt.Title, strings.ToUpper(mode), "[Shift+Tab]", "ctx 6%"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q: %s", want, text)
			}
		}
		for width := 1; width <= 200; width++ {
			m.width = width
			text := ansi.Strip(m.meter())
			if ansi.StringWidth(text) > width || strings.Contains(text, "\n") {
				t.Fatalf("width %d: %q", width, text)
			}
		}
	}
	plan := m.statusSegmentStyle(statusSegment{full: "PLAN [Shift+Tab]"})
	build := m.statusSegmentStyle(statusSegment{full: "BUILD [Shift+Tab]"})
	if reflect.DeepEqual(plan.GetForeground(), build.GetForeground()) {
		t.Fatal("mode badges must use distinct terminal palette entries")
	}
}

func TestStatusBadgesDoNotForceBackgrounds(t *testing.T) {
	m, _, _ := newTestModel(t)
	for _, label := range []string{"PLAN [Shift+Tab]", "BUILD [Shift+Tab]"} {
		style := m.statusSegmentStyle(statusSegment{full: label})
		if !reflect.DeepEqual(style.GetBackground(), theme.Default().GetBackground()) {
			t.Fatal("badge forces a background")
		}
	}
}
