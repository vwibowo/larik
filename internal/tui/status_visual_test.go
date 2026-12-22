package tui

import (
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestContextStatusSeverityPalette(t *testing.T) {
	m, _, _ := newTestModel(t)
	window := 1000
	m.ag.Cfg.ContextWindow = &window
	for _, tc := range []struct {
		used  int
		color string
	}{
		{1, "#89B4FA"}, {699, "#89B4FA"}, {700, "#E5C07B"}, {899, "#E5C07B"}, {900, "#FF4A4A"}, {1200, "#FF4A4A"},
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
	if reflect.DeepEqual(plan.GetBackground(), build.GetBackground()) {
		t.Fatal("mode badges must be visually distinct")
	}
}
