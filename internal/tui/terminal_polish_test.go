package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestNarrowInputBorder(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.ta.SetValue("unfinished draft")
	m.resize(40, 20)
	for _, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		if strings.Contains(line, "unfinished draft") && !strings.HasSuffix(strings.TrimRight(line, " "), "│") {
			t.Fatalf("input border clipped at width %d: %q (width %d)", m.width, line, ansi.StringWidth(line))
		}
	}
}

func TestToolSummarySingularAndDiagnostic(t *testing.T) {
	g := &toolGroup{calls: []*toolCall{{id: "one", name: "Bash", state: "failed"}}}
	if got := g.summary(); got != "Ran 1 command · 1 failed" {
		t.Fatal(got)
	}
	g.calls[0].id = ""
	if got := g.summary(); !strings.Contains(got, "1 event") || strings.Contains(got, "1 events") {
		t.Fatal(got)
	}
	if got := toolDiagnostic("\n \n\x1b[31mFAIL useful detail\x1b[0m\nsecond line"); got != "FAIL useful detail" {
		t.Fatalf("diagnostic: %q", got)
	}
}

func TestNarrowToolInspectorHelpAndLayout(t *testing.T) {
	m, _, _ := newTestModel(t)
	emitTool(m, "one", "running", "inspect fixture", "")
	m.openTools()
	for _, size := range [][2]int{{80, 24}, {40, 20}, {32, 12}, {24, 12}} {
		m.resize(size[0], size[1])
		view := m.toolsView().Content
		if got := strings.Count(view, "\n") + 1; got != size[1] {
			t.Fatalf("%v: height %d", size, got)
		}
		if !strings.Contains(view, "Esc") || !strings.Contains(view, "Enter expand") {
			t.Fatalf("%v: missing controls:\n%s", size, view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("%v: overflow %q", size, line)
			}
		}
	}
	m.toolsPane.selected = 0
	m.toolGroups()[0].group.expanded = true
	if !strings.Contains(strings.Join(m.toolsHint(), "\n"), "Enter collapse") {
		t.Fatal("expansion control did not reflect current state")
	}
}

func TestToolSummaryOperationCounts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls []*toolCall
		want  string
	}{
		{"commands", []*toolCall{{id: "a", name: "Bash", state: "completed"}, {id: "b", name: "bash", state: "failed"}}, "Ran 2 commands · 1 failed"},
		{"running", []*toolCall{{id: "a", name: "Bash", state: "completed"}, {id: "b", name: "execute", state: "running"}}, "Running 2 commands · 1 running"},
		{"mixed", []*toolCall{{id: "a", name: "Read", state: "completed"}, {id: "b", name: "read_file", state: "completed"}, {id: "c", name: "Grep", state: "completed"}}, "Tools · 2 reads, 1 search"},
		{"unknown name", []*toolCall{{id: "a", name: "Bash", state: "completed"}, {id: "b", name: "custom", state: "finished"}}, "Tools · 2 calls · outcome unknown"},
		{"uncorrelated", []*toolCall{{name: "Bash", state: "finished"}}, "Tools · 1 event · outcome unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (&toolGroup{calls: tc.calls}).summary(); got != tc.want {
				t.Fatalf("%q != %q", got, tc.want)
			}
		})
	}
}

func TestToolPreviewShortensWithoutChangingInspector(t *testing.T) {
	m, _, _ := newTestModel(t)
	description := "Trigger a harmless intentional failure to check error visibility across the whole terminal"
	emitTool(m, "preview", "running", description, "")
	emitTool(m, "preview", "failed", "", "failure detail")
	g := m.toolGroups()[0].group
	rendered := ansi.Strip(m.renderToolGroup(g))
	if strings.Contains(rendered, "✗ command ·") || strings.Contains(rendered, description) || !strings.Contains(rendered, "…") {
		t.Fatalf("preview not shortened:\n%s", rendered)
	}
	for _, line := range strings.Split(rendered, "\n") {
		if strings.Contains(line, "✗") && ansi.StringWidth(line) > 54 {
			t.Fatalf("failure label too long: %q", line)
		}
	}
	m.openTools()
	if !strings.Contains(m.toolDetails(), description) || !strings.Contains(m.toolDetails(), "printf hello") {
		t.Fatal("shortening lost original detail")
	}
}

func TestToolGroupsHaveSingleBoundaryGap(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.blocks = nil
	m.md = nil
	m.add(kAssistant, "before")
	emitTool(m, "gap", "running", "short label", "")
	emitTool(m, "gap", "completed", "", "done")
	m.add(kAssistant, "after")
	m.refresh()
	if got := ansi.Strip(m.fixed); got != "before\n\n  ▸ Ran 1 command\n\nafter" {
		t.Fatalf("unexpected tool spacing: %q", got)
	}
	// A user prompt already owns a leading blank line: don't double it.
	m.blocks = m.blocks[:2]
	m.add(kUser, "next turn")
	m.refresh()
	if got := ansi.Strip(m.fixed); strings.Contains(got, "\n\n\n") || !strings.Contains(got, "Ran 1 command\n\n› next turn") {
		t.Fatalf("user boundary: %q", got)
	}
	// Streamed prose uses the same spacing before it becomes a fixed block.
	m.blocks = m.blocks[:2]
	m.dirty = true
	m.stream.WriteString("streamed answer")
	m.refresh()
	lines := strings.Split(ansi.Strip(m.vp.View()), "\n")
	for i, line := range lines {
		if strings.Contains(line, "streamed answer") && (i == 0 || strings.TrimSpace(lines[i-1]) != "") {
			t.Fatal("streamed prose touches the tool group")
		}
	}
}

func TestToolFooterHintRespectsWarningsAndWidth(t *testing.T) {
	m, _, _ := newTestModel(t)
	if strings.Contains(ansi.Strip(m.meter()), "tools") {
		t.Fatal("tool shortcut before tool activity")
	}
	emitTool(m, "hint", "running", "short label", "")
	for _, width := range []int{40, 80, 120} {
		m.width = width
		meter := ansi.Strip(m.meter())
		if !strings.Contains(meter, "Ctrl+O") {
			t.Fatalf("width %d: missing shortcut: %s", width, meter)
		}
		if ansi.StringWidth(meter) > width || strings.Contains(meter, "\n") {
			t.Fatalf("width %d: bad footer: %s", width, meter)
		}
	}
	m.untrusted = true
	m.width = 40
	if got := ansi.Strip(m.meter()); !strings.Contains(got, "WARN") {
		t.Fatalf("tool shortcut displaced a warning: %s", got)
	}
}

func TestNarrowToolSummaryKeepsFailureOutcome(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.width = 40
	g := &toolGroup{calls: []*toolCall{{id: "a", name: "Read", state: "completed"}, {id: "b", name: "Grep", state: "completed"}, {id: "c", name: "Bash", state: "failed", description: "failing command"}}}
	header := strings.Split(ansi.Strip(m.renderToolGroup(g)), "\n")[0]
	if !strings.Contains(header, "1 failed") || !strings.Contains(header, "3 calls") {
		t.Fatalf("narrow header hid failure: %q", header)
	}
}
