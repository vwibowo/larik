package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"larik-rook/internal/provider"
)

func emitTool(m *model, id, state, desc, result string) {
	m.update(provider.ToolEvent{ID: id, Name: "bash", Command: "printf hello", Description: desc, State: state, Result: result})
}
func TestCompactToolChainAndDetails(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.add(kUser, "inspect project")
	for i := 0; i < 10; i++ {
		id := fmt.Sprint(i)
		emitTool(m, id, "running", "Inspect source", "")
		emitTool(m, id, "completed", "", "hello")
	}
	groups := m.toolGroups()
	if len(groups) != 1 || len(groups[0].group.calls) != 10 {
		t.Fatalf("groups: %+v", groups)
	}
	m.refresh()
	text := strings.TrimSpace(ansi.Strip(groups[0].out))
	if strings.Contains(text, "\n") || !strings.Contains(text, "Ran 10 commands") {
		t.Fatalf("not compact: %q", text)
	}
	groups[0].group.expanded = true
	m.invalidateGroup(groups[0])
	m.refresh()
	if strings.Count(ansi.Strip(groups[0].out), "Inspect source") != 10 {
		t.Fatal("expanded group missing calls")
	}
	m.openTools()
	detail := m.toolDetails()
	if !strings.Contains(detail, "printf hello") || !strings.Contains(detail, "hello") {
		t.Fatal(detail)
	}
}
func TestToolGroupingBoundariesAndOutOfOrderCompletion(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.add(kUser, "test")
	emitTool(m, "a", "running", "first", "")
	emitTool(m, "b", "running", "second", "")
	emitTool(m, "b", "completed", "", "second result")
	if m.act != "first" {
		t.Fatalf("remaining work hidden: %s", m.act)
	}
	m.update(stageMsg{Name: "waiting_provider"}) // ignored while idle; terminal events still show live work
	m.stream.WriteString("Narrative between tools")
	emitTool(m, "c", "running", "third", "")
	emitTool(m, "a", "failed", "", "failure detail")
	groups := m.toolGroups()
	if len(groups) != 2 {
		t.Fatalf("narrative did not split groups: %d", len(groups))
	}
	if groups[0].group.calls[0].result != "failure detail" || groups[0].group.calls[1].result != "second result" {
		t.Fatal("out-of-order completion corrupted results")
	}
	if got := m.renderToolGroup(groups[0].group); !strings.Contains(got, "failure detail") || !strings.Contains(got, "first") {
		t.Fatal(got)
	}
	m.add(kInfo, "notice")
	emitTool(m, "d", "running", "fourth", "")
	if len(m.toolGroups()) != 3 {
		t.Fatal("notice did not break group")
	}
	m.add(kUser, "new turn")
	emitTool(m, "a", "running", "reused id", "")
	if len(m.toolGroups()) != 4 {
		t.Fatal("group crossed turn")
	}
}
func TestToolDuplicateOrphanUnknownAndInterruption(t *testing.T) {
	m, _, _ := newTestModel(t)
	emitTool(m, "a", "running", "one", "")
	emitTool(m, "a", "running", "duplicate", "")
	emitTool(m, "a", "finished", "", "not an authoritative outcome")
	emitTool(m, "a", "finished", "", "not an authoritative outcome")
	emitTool(m, "orphan", "failed", "", "missing start")
	emitTool(m, "pending", "running", "unfinished", "")
	m.finishTools("interrupted")
	g := m.toolGroups()[0].group
	if len(g.calls) != 3 || g.calls[0].state != "finished" || g.calls[2].state != "interrupted" {
		t.Fatalf("bad lifecycle: %+v", g.calls)
	}
	if !g.calls[1].started.IsZero() {
		t.Fatal("orphan has invented duration")
	}
	if !strings.Contains(g.summary(), "outcome unknown") {
		t.Fatal(g.summary())
	}
	emitTool(m, "", "running", "uncorrelated", "")
	emitTool(m, "", "completed", "", "uncorrelated end")
	if m.toolActivity() != "" || !strings.Contains(g.summary(), "events") {
		t.Fatal("ID-less events manufactured a running call")
	}
}
func TestToolSummarySanitizationAndWidth(t *testing.T) {
	m, _, _ := newTestModel(t)
	emitTool(m, "a", "running", "\x1b[31mread\n\t文🙂\x07", "")
	c := m.toolGroups()[0].group.calls[0]
	if got := toolLabel(c); got != "read 文🙂" {
		t.Fatalf("unsafe label: %q", got)
	}
	emitTool(m, "a", "failed", "", "\x1b[2Jproblem\x00\nnext")
	for _, width := range []int{1, 5, 20, 80} {
		m.width = width
		for _, line := range strings.Split(m.renderToolGroup(m.toolGroups()[0].group), "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("width %d overflow: %q", width, line)
			}
		}
	}
	if strings.ContainsAny(c.result, "\x1b\x00") {
		t.Fatalf("unsafe result: %q", c.result)
	}
	emitTool(m, "b", "running", "bounded", "")
	emitTool(m, "b", "completed", "", strings.Repeat("x", 100000))
	if len([]rune(m.toolGroups()[0].group.calls[1].result)) > 65537 {
		t.Fatal("unbounded result")
	}
}
func TestToolInspectorPreservesDraftAndPermissionPriority(t *testing.T) {
	m, _, _ := newTestModel(t)
	emitTool(m, "a", "running", "test", "")
	m.ta.SetValue("unfinished draft")
	m.key(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if m.toolsPane == nil {
		t.Fatal("shortcut did not open tools")
	}
	m.toolsInput(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.toolGroups()[0].group.expanded {
		t.Fatal("enter did not expand")
	}
	m.toolsInput(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.ta.Value() != "unfinished draft" {
		t.Fatal("lost draft")
	}
	m.openTools()
	m.update(permissionMsg{desc: "allow command?", reply: make(chan bool, 1)})
	if m.toolsPane != nil || m.permPick == nil {
		t.Fatal("permission did not take precedence")
	}
	m.openTools()
	if m.toolsPane != nil {
		t.Fatal("inspector stole permission focus")
	}
}
func TestToolExpansionPreservesScrollAnchor(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.resize(80, 18)
	m.add(kUser, "test")
	for i := 0; i < 15; i++ {
		id := fmt.Sprint(i)
		emitTool(m, id, "running", "a command", "")
		emitTool(m, id, "completed", "", "done")
	}
	anchor := m.add(kInfo, "anchor row")
	for i := 0; i < 40; i++ {
		m.add(kInfo, fmt.Sprintf("later %d", i))
	}
	m.refresh()
	offset := 0
	for _, b := range m.blocks {
		if b == anchor {
			break
		}
		offset += strings.Count(b.out, "\n") + 1
	}
	if anchor.gapBefore {
		offset++
	} // anchor the text, not its new boundary spacer
	m.vp.SetYOffset(offset)
	group := m.toolGroups()[0]
	group.group.expanded = true
	m.invalidateGroup(group)
	m.refresh()
	if !strings.Contains(strings.Split(ansi.Strip(m.vp.View()), "\n")[0], "anchor row") {
		t.Fatalf("expansion jumped anchor: %s", m.vp.View())
	}
	group.group.expanded = false
	m.invalidateGroup(group)
	m.refresh()
	if m.vp.YOffset() != offset {
		t.Fatalf("collapse moved anchor: %d != %d", m.vp.YOffset(), offset)
	}
	m.resize(60, 18)
	if m.vp.AtBottom() {
		t.Fatal("resize unexpectedly followed bottom")
	}
}
func BenchmarkCompactToolRefresh(b *testing.B) {
	m := &model{width: 100}
	m.vp.SetWidth(100)
	m.vp.SetHeight(30)
	for i := 0; i < 1000; i++ {
		g := &toolGroup{calls: []*toolCall{{id: fmt.Sprint(i), description: "Inspect source", state: "completed", started: time.Now()}}}
		m.blocks = append(m.blocks, &block{k: kToolGroup, group: g})
	}
	m.dirty = true
	m.refresh()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.refresh()
	}
}

func TestMissingCompletionRemainsUnknownOnNormalTurnEnd(t *testing.T) {
	m, _, _ := newTestModel(t)
	emitTool(m, "missing", "running", "missing completion", "")
	m.update(doneMsg{})
	c := m.toolGroups()[0].group.calls[0]
	if c.state != "finished" {
		t.Fatalf("invented outcome: %s", c.state)
	}
}
