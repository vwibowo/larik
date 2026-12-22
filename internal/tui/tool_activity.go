package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"larik-rook/internal/provider"
)

// Tool activity belongs to the presentation layer, never to provider context.
type toolCall struct {
	id, name, command, description, state, result string
	started, ended                                time.Time
}
type toolGroup struct {
	calls    []*toolCall
	expanded bool
}
type toolInspector struct {
	vp       viewport.Model
	selected int
}

func toolLabel(c *toolCall) string {
	label := statusText(c.description)
	if label == "" {
		label = statusText(c.command)
	}
	if label == "" {
		label = statusText(c.name)
	}
	if label == "" {
		label = "Tool"
	}
	return label
}

// Categories come only from provider metadata, never from parsing shell text.
func toolCategory(name string) string {
	switch strings.ToLower(name) {
	case "bash", "execute", "run_command":
		return "command"
	case "read", "read_file":
		return "read"
	case "grep", "glob", "search", "search_files", "list_files":
		return "search"
	case "edit", "write", "write_file", "apply_patch", "multiedit":
		return "edit"
	case "subagents", "agent", "task":
		return "analysis"
	default:
		return ""
	}
}
func toolMark(state string) string {
	switch state {
	case "running":
		return "…"
	case "completed":
		return "✓"
	case "failed":
		return "✗"
	case "interrupted":
		return "!"
	default:
		return "·"
	}
}
func (g *toolGroup) summary() string { return g.summaryText(false) }

// Prefer operation counts over a redundant total. Unknown/uncorrelated events
// stay neutral, and narrow headers fall back to a total without hiding outcomes.
func (g *toolGroup) summaryText(compact bool) string {
	counts, categories := map[string]int{}, map[string]int{}
	uncorrelated, known := false, 0
	for _, c := range g.calls {
		counts[c.state]++
		uncorrelated = uncorrelated || c.id == ""
		if category := toolCategory(c.name); category != "" {
			categories[category]++
			known++
		}
	}
	noun := "calls"
	if uncorrelated {
		noun = "events"
	}
	if len(g.calls) == 1 {
		noun = strings.TrimSuffix(noun, "s")
	}
	summary := fmt.Sprintf("Tools · %d %s", len(g.calls), noun)
	if !uncorrelated && len(g.calls) > 0 && categories["command"] == len(g.calls) {
		verb, noun := "Ran", "commands"
		if counts["running"] > 0 {
			verb = "Running"
		}
		if len(g.calls) == 1 {
			noun = "command"
		}
		summary = fmt.Sprintf("%s %d %s", verb, len(g.calls), noun)
	} else if !compact && !uncorrelated && known == len(g.calls) && known > 0 {
		var operations []string
		for _, category := range []string{"read", "search", "edit", "command", "analysis"} {
			if n := categories[category]; n > 0 {
				label := category
				if n != 1 {
					switch category {
					case "search":
						label = "searches"
					case "analysis":
						label = "analyses"
					default:
						label += "s"
					}
				}
				operations = append(operations, fmt.Sprintf("%d %s", n, label))
			}
		}
		summary = "Tools · " + strings.Join(operations, ", ")
	}
	for _, state := range []string{"failed", "interrupted", "running"} {
		if n := counts[state]; n > 0 {
			summary += fmt.Sprintf(" · %d %s", n, state)
		}
	}
	if counts["finished"] > 0 {
		summary += " · outcome unknown"
	}
	return summary
}

// The transcript is a preview, not a rewrite of the tool's description. Keep
// long labels short at word boundaries; the inspector retains the full label.
func toolRowLabel(c *toolCall, width int) string {
	label := toolLabel(c)
	limit := max(1, min(48, width))
	if ansi.StringWidth(label) <= limit {
		return label
	}
	clipped := ansi.Truncate(label, max(0, limit-1), "")
	if cut := strings.LastIndex(clipped, " "); cut > len(clipped)/2 {
		clipped = clipped[:cut]
	}
	return strings.TrimSpace(clipped) + "…"
}

func toolMultiline(s string) string {
	s = ansi.Strip(s)
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// A diagnostic is one useful line, not the firstLines truncation annotation.
func toolDiagnostic(result string) string {
	for _, line := range strings.Split(result, "\n") {
		if text := statusText(line); text != "" {
			return text
		}
	}
	return ""
}
func (m *model) renderToolGroup(g *toolGroup) string {
	width := max(1, m.width)
	clip := func(s string) string { return ansi.Truncate(s, width, "…") }
	arrow := "▸"
	if g.expanded {
		arrow = "▾"
	}
	summary := g.summary()
	if ansi.StringWidth(summary) > width-4 {
		summary = g.summaryText(true)
	}
	lines := []string{toolSt.Render(clip("  " + arrow + " " + summary))}
	for _, c := range g.calls {
		important := c.state == "running" || c.state == "failed" || c.state == "interrupted"
		if !g.expanded && !important {
			continue
		}
		label := toolRowLabel(c, width-6)
		row := clip("    " + toolMark(c.state) + " " + label)
		if c.state == "failed" {
			row = errSty.Render(row)
		} else {
			row = dim.Render(row)
		}
		lines = append(lines, row)
		if c.state == "failed" || c.state == "interrupted" {
			if text := toolDiagnostic(c.result); text != "" {
				lines = append(lines, dim.Render(clip("      "+text)))
			}
		}
	}
	return strings.Join(lines, "\n")
}
func (m *model) hasToolActivity() bool {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].group != nil {
			return true
		}
	}
	return false
}
func (m *model) toolGroups() []*block {
	var out []*block
	for _, b := range m.blocks {
		if b.group != nil {
			out = append(out, b)
		}
	}
	return out
}
func (m *model) invalidateGroup(b *block) { b.invalid = true; m.dirty = true }
func (m *model) toolEvent(e provider.ToolEvent) {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	var found *toolCall
	var owner *block
	// Only IDs supplied by the source can correlate concurrent completions.
	if e.ID != "" {
		for i := len(m.blocks) - 1; i >= 0 && found == nil; i-- {
			b := m.blocks[i]
			if b.k == kUser {
				break
			}
			if b.group != nil {
				for _, c := range b.group.calls {
					if c.id == e.ID {
						found, owner = c, b
						break
					}
				}
			}
		}
	}
	if e.State == "running" && found != nil {
		return
	} // duplicate start, including a late replay
	if e.State == "running" || found == nil {
		m.flush()
		var b *block
		if len(m.blocks) > 0 && m.blocks[len(m.blocks)-1].group != nil {
			b = m.blocks[len(m.blocks)-1]
		}
		if b == nil {
			b = m.add(kToolGroup, "")
			b.group = &toolGroup{}
		}
		found = &toolCall{id: e.ID, name: e.Name, command: e.Command, description: e.Description}
		if e.State == "running" {
			found.started = e.At
		}
		b.group.calls = append(b.group.calls, found)
		owner = b
	}
	found.state = e.State
	if e.ID == "" && e.State == "running" {
		// Without an ID no completion can safely be associated with this start.
		found.state = "finished"
		found.result = "Started without a call ID; final outcome cannot be correlated."
	}
	if e.State != "running" {
		found.ended = e.At
		found.result = clipText(toolMultiline(e.Result), 64<<10)
	}
	m.invalidateGroup(owner)
	m.act = m.toolActivity()
	if m.act == "" {
		m.act = "waiting for provider"
	}
}

// Keep activity truthful while other calls in a parallel chain are still running.
func (m *model) toolActivity() string {
	var label string
	n := 0
	for _, b := range m.blocks {
		if b.group != nil {
			for _, c := range b.group.calls {
				if c.state == "running" {
					n++
					label = toolLabel(c)
				}
			}
		}
	}
	if n > 1 {
		return fmt.Sprintf("%d tools running", n)
	}
	return label
}
func (m *model) finishTools(state string) {
	for _, b := range m.toolGroups() {
		for _, c := range b.group.calls {
			if c.state == "running" {
				c.state = state
				c.ended = time.Now()
				m.invalidateGroup(b)
			}
		}
	}
}
func (m *model) openTools() {
	if m.permPick != nil || m.pick != nil {
		return
	}
	v := viewport.New()
	v.MouseWheelEnabled = true
	m.toolsPane = &toolInspector{vp: v, selected: max(0, len(m.toolGroups())-1)}
}
func (m *model) toolDetails() string {
	groups := m.toolGroups()
	if len(groups) == 0 {
		return "No tool activity in this view. Earlier sessions retain their existing message-only replay."
	}
	p := m.toolsPane
	p.selected = max(0, min(p.selected, len(groups)-1))
	g := groups[p.selected].group
	var out strings.Builder
	fmt.Fprintf(&out, "Group %d/%d · %s\n\n", p.selected+1, len(groups), g.summary())
	out.WriteString(toolGroupDetails(g))
	return out.String()
}

func toolGroupDetails(g *toolGroup) string {
	var out strings.Builder
	for _, c := range g.calls {
		fmt.Fprintf(&out, "%s %s · %s\n", toolMark(c.state), toolLabel(c), c.state)
		if c.name != "" {
			fmt.Fprintf(&out, "Tool: %s\n", statusText(c.name))
		}
		if !c.ended.IsZero() && !c.started.IsZero() {
			fmt.Fprintf(&out, "Elapsed: %s\n", c.ended.Sub(c.started).Round(time.Millisecond))
		}
		if c.command != "" {
			fmt.Fprintf(&out, "Input:\n%s\n", toolMultiline(c.command))
		}
		if c.result != "" {
			fmt.Fprintf(&out, "Output (retained excerpt):\n%s\n", c.result)
		} else if c.state != "running" {
			out.WriteString("No output retained.\n")
		}
		out.WriteString("\n")
	}
	return out.String()
}

// Keep exit and expansion controls discoverable on a narrow terminal.
func (m *model) toolsHint() []string {
	action := "expand"
	groups := m.toolGroups()
	if len(groups) > 0 && groups[max(0, min(m.toolsPane.selected, len(groups)-1))].group.expanded {
		action = "collapse"
	}
	if m.width >= 76 {
		return []string{"↑↓/PgUp/PgDn scroll · [/] group · Enter " + action + " · a toggle all · Esc back"}
	}
	if m.width >= 40 {
		return []string{"[/] group · Enter " + action + " · a all", "↑↓/PgUp/PgDn scroll · Esc back"}
	}
	if m.width >= 28 {
		return []string{"[/] group · Enter " + action, "↑↓ scroll · a all · Esc back"}
	}
	return []string{"Enter " + action + " · Esc", "↑↓ scroll · [/] group · a all"}
}
func (m *model) toolsView() tea.View {
	p := m.toolsPane
	p.vp.SetWidth(max(1, m.width))
	hint := m.toolsHint()
	p.vp.SetHeight(max(1, m.height-1-len(hint)))
	offset := p.vp.YOffset()
	p.vp.SetContent(lipgloss.NewStyle().Width(max(1, m.width)).Render(m.toolDetails()))
	p.vp.SetYOffset(offset)
	for i := range hint {
		hint[i] = dim.Render(ansi.Truncate(hint[i], m.width, "…"))
	}
	v := tea.NewView(fitScreen(accent.Render(ansi.Truncate("Tool activity · read only", m.width, "…"))+"\n"+p.vp.View()+"\n"+strings.Join(hint, "\n"), m.width, m.height))
	v.AltScreen, v.ReportFocus, v.MouseMode = true, true, tea.MouseModeCellMotion
	return v
}
func (m *model) toolsInput(msg tea.Msg) (tea.Cmd, bool) {
	p := m.toolsPane
	if p == nil {
		return nil, false
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "alt+esc", "ctrl+o":
			m.toolsPane = nil
			return nil, true
		case "ctrl+c":
			if m.running && m.cancel != nil {
				m.cancel()
				m.act = "interrupting…"
			} else {
				m.toolsPane = nil
			}
			return nil, true
		case "[", "]":
			if msg.String() == "[" {
				p.selected--
			} else {
				p.selected++
			}
			p.selected = max(0, min(p.selected, len(m.toolGroups())-1))
			p.vp.GotoTop()
			return nil, true
		case "enter", "a":
			groups := m.toolGroups()
			if len(groups) > 0 {
				p.selected = max(0, min(p.selected, len(groups)-1))
				expanded := !groups[p.selected].group.expanded
				for i, b := range groups {
					if msg.String() == "a" || i == p.selected {
						b.group.expanded = expanded
						m.invalidateGroup(b)
					}
				}
			}
			return nil, true
		}
		var cmd tea.Cmd
		p.vp, cmd = p.vp.Update(msg)
		return cmd, true
	case tea.MouseMsg:
		var cmd tea.Cmd
		p.vp, cmd = p.vp.Update(msg)
		return cmd, true
	case tea.PasteMsg:
		return nil, true
	}
	return nil, false
}
