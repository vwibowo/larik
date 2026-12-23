package tui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"larik/internal/config"
	"larik/internal/provider"
	"larik/internal/theme"
)

// statusText prevents terminal controls and multiline values from escaping a status field.
func statusText(s string) string {
	s = ansi.Strip(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// captureStatus is called only while idle, before launching the agent goroutine.
// Running views use these copies and meter events, never mutable session/provider state.
func (m *model) captureStatus() {
	m.statusCfg = m.ag.Cfg
	m.statusPriced = m.ag.Prices != nil
	m.statusInfo, m.statusDir = m.ag.Sess.Info, m.ag.Sess.Dir
	if m.runtime.Delegated {
		m.runtime.Reported = provider.ReportedModel(m.ag.Prov)
		if m.runtime.Reported == "" { // resumed: what the agent said last time, until it says again
			m.runtime.Reported = m.ag.Sess.Meta.AgentModel
		}
	}
}

// permissionLabel is what happens to the delegated agent's tool requests: its own bypass mode means none reach us.
func (m *model) permissionLabel() string {
	switch {
	case m.runtime.Bypassed():
		return "bypass"
	case m.runtime.Policy == "rook":
		// Sandbox off: everything approved. On: project edits and sandboxed Bash approved, the rest asked; the
		// shell label beside it ("agent bash sandboxed") already says which, so it is not repeated here.
		return "auto"
	case m.runtime.AgentPermissionMode != "":
		return m.runtime.Permission + " · " + m.runtime.AgentPermissionMode
	}
	return m.runtime.Permission
}

// titleLabel names the model in use: the requested alias, and the model the agent reports for it once known.
func (m *model) titleLabel() string {
	title := statusText(m.opt.Title)
	if m.runtime.ModelOverride {
		title = statusText(m.runtime.Model)
	}
	if r := statusText(m.runtime.Reported); r != "" && !strings.HasSuffix(title, "/"+r) {
		title += " (" + r + ")"
	}
	return title
}
func (m *model) statusConfig() config.Config {
	if !m.running {
		return m.ag.Cfg
	}
	return m.statusCfg
}

func (m *model) shellLabel() string {
	if m.statusConfig().EffectiveMode() == "plan" && !m.bang {
		return "shell disabled"
	}
	if m.bang {
		return "user shell unrestricted"
	}
	if m.runtime.Delegated {
		if m.runtime.AgentSandboxed {
			return "agent bash sandboxed" // Claude Code's own sandbox; its other tools are not confined
		}
		return "agent unconfined"
	}
	if m.shellPolicy.Mode != "project" {
		return "shell unrestricted"
	}
	if len(m.shellPolicy.Write)+len(m.shellPolicy.AllowRead)+len(m.shellPolicy.AllowSockets) > 0 {
		return "shell project+"
	}
	return "shell project"
}
func (m *model) contextLabel() (string, string) {
	cfg, n := m.statusConfig(), m.meta.LastContext
	if n <= 0 && m.meta.ContextSource == "" {
		return "ctx —", "ctx —"
	}
	prefix := ""
	if m.meta.ContextSource != "reported" {
		prefix = "~"
	}
	if w := cfg.ContextWindow; w != nil && *w > 0 {
		percent := fmt.Sprintf("%s%.0f%%", prefix, 100*float64(n)/float64(*w))
		return fmt.Sprintf("ctx %s %s/%s", percent, prefix+short(n), short(*w)), "ctx " + percent
	}
	return "ctx " + prefix + short(n), "ctx " + prefix + short(n)
}
func (m *model) costLabel() string {
	priced := m.statusPriced
	if !m.running {
		priced = m.ag.Prices != nil
	}
	if !m.meta.CostKnown {
		if m.meta.CostUSD > 0 {
			return fmt.Sprintf("partial $%.2f", m.meta.CostUSD)
		}
		return "cost unknown"
	}
	if !priced && m.meta.CostUSD <= 0 {
		if m.meta.Turn > 0 {
			return "cost unknown"
		}
		return ""
	}
	prefix := "cost"
	switch m.meta.CostSource {
	case "estimated":
		prefix = "est"
	case "reported":
		prefix = "reported"
	case "mixed":
		prefix = "mixed"
	default:
		if priced && m.meta.CostUSD == 0 {
			prefix = "est"
		}
	}
	text := fmt.Sprintf("%s $%.2f", prefix, m.meta.CostUSD)
	if limit := m.statusConfig().MaxCostUSD; limit != nil {
		text += fmt.Sprintf("/$%.2f", *limit)
	}
	return text
}
func (m *model) statusWarnings() []string {
	var out []string
	if m.untrusted {
		out = append(out, "instructions off · /trust")
	}
	if m.configRestart {
		out = append(out, "restart required")
	}
	if m.runtime.ModelOverride {
		out = append(out, "model override · prices/window may differ")
	}
	cfg := m.statusConfig()
	if cfg.MaxCostUSD != nil {
		if !m.meta.CostKnown {
			out = append(out, "cost guard: usage incomplete")
		} else if *cfg.MaxCostUSD > 0 && m.meta.CostUSD >= *cfg.MaxCostUSD*.9 {
			out = append(out, "cost guard near/reached")
		}
	}
	if limit, ok := cfg.Compaction.Threshold(cfg.ContextWindow); ok && m.meta.LastContext >= limit && !m.runtime.Delegated {
		if cfg.Compaction.Enabled {
			out = append(out, "context compaction threshold")
		} else {
			out = append(out, "context reserve low")
		}
	}
	return out
}

type statusSegment struct {
	full, compact string
	priority      int
	warning       bool
}

// fitStatus selects by priority, then renders in the supplied reading order. Every
// segment is independently measured; marker space is reserved only if fields must be omitted.
func fitStatus(width int, segments []statusSegment) string {
	return fitStatusStyled(width, segments, nil)
}

// Style only after choosing and measuring plain text. Themes must not add
// padding/borders: terminal cell widths and narrow-screen priorities stay exact.
func fitStatusStyled(width int, segments []statusSegment, styleFor func(statusSegment) lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	order := make([]int, len(segments))
	fullText, compactText := make([]string, len(segments)), make([]string, len(segments))
	minimumWidth, fields := 0, 0
	for i, s := range segments {
		order[i] = i
		fullText[i] = statusText(s.full)
		if fullText[i] == "" {
			continue
		}
		compactText[i] = statusText(s.compact)
		if compactText[i] == "" || lipgloss.Width(fullText[i]) < lipgloss.Width(compactText[i]) {
			compactText[i] = fullText[i]
		}
		if fields > 0 {
			minimumWidth += 3
		}
		minimumWidth += lipgloss.Width(compactText[i])
		fields++
	}
	sort.SliceStable(order, func(i, j int) bool { return segments[order[i]].priority > segments[order[j]].priority })
	chosen := make([]string, len(segments))
	used, count, omitted := 0, 0, false
	budget := width
	if minimumWidth > width {
		budget = max(0, width-4)
	} // reserve " · +" only for actual overflow
	for _, i := range order {
		if fullText[i] == "" {
			continue
		}
		space := budget - used
		if count > 0 {
			space -= 3
		}
		// Fit compact forms first so one verbose field cannot crowd out several
		// useful ones. Expand selected fields only after their space is reserved.
		text := compactText[i]
		if text == "" || lipgloss.Width(text) > space {
			omitted = true
			continue
		}
		chosen[i] = text
		used += lipgloss.Width(text)
		if count > 0 {
			used += 3
		}
		count++
	}
	for _, i := range order {
		if chosen[i] == "" {
			continue
		}
		full := fullText[i]
		extra := lipgloss.Width(full) - lipgloss.Width(chosen[i])
		if extra >= 0 && used+extra <= budget {
			chosen[i] = full
			used += extra
		}
	}
	var out []string
	for i, text := range chosen {
		if text == "" {
			continue
		}
		if segments[i].warning {
			text = warnSty.Render(text)
		} else if styleFor != nil {
			text = styleFor(segments[i]).Render(text)
		} else {
			text = dim.Render(text)
		}
		out = append(out, text)
	}
	if omitted {
		out = append(out, dim.Render("+"))
	}
	return strings.Join(out, dim.Render(" · "))
}

// statusSegmentStyle gives the footer a small semantic palette rather than
// coloring everything equally. Literal labels retain meaning without color.
func (m *model) statusSegmentStyle(s statusSegment) lipgloss.Style {
	switch {
	case s.priority == 99: // provider/model
		return theme.Default().Bold(true)
	case strings.HasPrefix(s.full, "PLAN ["):
		return theme.Plan()
	case strings.HasPrefix(s.full, "BUILD ["):
		return theme.Build()
	case strings.HasPrefix(s.full, "ctx "):
		return m.contextStatusStyle()
	case s.full == "shell disabled" || s.full == "shell project" || s.full == "shell project+":
		return theme.Success()
	case strings.Contains(s.full, "unrestricted") || strings.Contains(s.full, "unconfined"):
		return warnSty
	case strings.HasPrefix(s.full, "effort "):
		return theme.Reasoning()
	case strings.Contains(s.full, "$"):
		return theme.Default()
	case strings.HasPrefix(s.full, "Ctrl+O"):
		return toolSt
	default:
		return dim
	}
}

func (m *model) contextStatusStyle() lipgloss.Style {
	cfg := m.statusConfig()
	if m.meta.LastContext <= 0 || cfg.ContextWindow == nil || *cfg.ContextWindow <= 0 {
		return dim
	}
	used := float64(m.meta.LastContext) / float64(*cfg.ContextWindow)
	switch {
	case used >= .9:
		return theme.Error().Bold(true)
	case used >= .7:
		return theme.Warning()
	default:
		return theme.Tool()
	}
}

// meter always occupies one row; overflow remains available in /status.
func (m *model) meter() string {
	title := m.titleLabel()
	base := statusText(m.opt.Title)
	if m.runtime.ModelOverride {
		base = statusText(m.runtime.Model)
	}
	shortTitle := ansi.Truncate(base, max(6, min(24, m.width/4)), "…")
	mode := strings.ToUpper(m.statusConfig().EffectiveMode())
	runtime := []statusSegment{
		{title, shortTitle, 99, false},
	}
	if !m.runtime.Delegated { // Plan mode is refused for agents that run their own tools: BUILD is always static
		runtime = append(runtime, statusSegment{mode + " [Shift+Tab]", mode, 98, false})
	}
	if m.runtime.Effort != "" {
		runtime = append(runtime, statusSegment{"effort " + m.runtime.Effort, "eff " + m.runtime.Effort, 80, false})
	}
	shellCompact := m.shellLabel()
	switch shellCompact {
	case "shell unrestricted":
		shellCompact = "shell OFF"
	case "shell project":
		shellCompact = "shell proj"
	case "shell project+":
		shellCompact = "shell proj+"
	case "user shell unrestricted":
		shellCompact = "user shell open"
	case "agent bash sandboxed":
		shellCompact = "agent sbx"
	case "agent unconfined":
		shellCompact = "agent open"
	}
	runtime = append(runtime, statusSegment{m.shellLabel(), shellCompact, 95, (m.runtime.Delegated && !m.runtime.AgentSandboxed) || m.bang})
	if m.shellPolicy.Mode == "project" && !m.runtime.Delegated && !m.bang {
		priority := 65
		if m.shellPolicy.Network != "all" {
			priority = 85
		}
		runtime = append(runtime, statusSegment{"net " + m.shellPolicy.Network, "net " + m.shellPolicy.Network, priority, false})
	}
	if m.runtime.Delegated {
		label := "requests " + m.permissionLabel()
		compact := label
		if m.runtime.AgentPermissionMode != "" && !m.runtime.Bypassed() && m.runtime.Policy == "" {
			compact = "requests " + m.runtime.Permission + "+"
		}
		bypass := m.runtime.Bypassed()
		priority := 66
		if bypass {
			priority = 94 // nothing is asked: as important as the unconfined label itself
		}
		runtime = append(runtime, statusSegment{label, compact, priority, bypass})
	}
	if m.width >= 110 {
		runtime = append(runtime, statusSegment{"env " + m.shellPolicy.Environment, "", 20, false})
	}
	warnings := m.statusWarnings()
	if len(warnings) > 0 {
		text := "WARN " + strings.Join(warnings, "; ")
		compact := fmt.Sprintf("WARN %d", len(warnings))
		runtime = append([]statusSegment{{text, compact, 100, true}}, runtime...)
	}
	ctx, compactCtx := m.contextLabel()
	costText := m.costLabel()
	if m.runtime.Delegated && costText == "cost unknown" {
		costText = ""
	}
	usage := []statusSegment{{ctx, compactCtx, 90, false}, {costText, "", 70, false}}
	elapsedText := ""
	if m.running && !m.taskStarted.IsZero() {
		elapsedText = "task " + elapsed(time.Since(m.taskStarted))
	} else if !m.meta.T0.IsZero() {
		elapsedText = fmt.Sprintf("session %.1fm", time.Since(m.meta.T0).Minutes())
	}
	if m.hasToolActivity() {
		usage = append(usage, statusSegment{"Ctrl+O details", "Ctrl+O", 97, false})
	}
	usage = append(usage, statusSegment{elapsedText, "", 40, false}, statusSegment{"/status", "", 30, false})
	return fitStatusStyled(m.width, append(runtime, usage...), m.statusSegmentStyle)
}

func (m *model) openStatus() {
	if m.permPick != nil {
		return
	} // the person must be able to answer pending approval first
	if !m.running {
		m.captureStatus()
	}
	v := viewport.New()
	v.MouseWheelEnabled = true
	m.statusPane = &v
	m.refreshStatusPane()
}
func (m *model) refreshStatusPane() {
	if m.statusPane == nil {
		return
	}
	m.statusPane.SetWidth(m.width)
	m.statusPane.SetHeight(max(1, m.height-2))
	offset := m.statusPane.YOffset()
	m.statusPane.SetContent(lipgloss.NewStyle().Width(m.width).Render(m.statusDetails()))
	m.statusPane.SetYOffset(offset)
}
func (m *model) statusView() tea.View {
	m.refreshStatusPane()
	head := ansi.Truncate("Status · read only", m.width, "…")
	hint := ansi.Truncate("↑↓/PgUp/PgDn scroll · Esc back · /config edits", m.width, "…")
	v := tea.NewView(fitScreen(accent.Render(head)+"\n"+m.statusPane.View()+"\n"+dim.Render(hint), m.width, m.height))
	v.AltScreen, v.ReportFocus, v.MouseMode = true, true, tea.MouseModeCellMotion
	return v
}
func (m *model) statusInput(msg tea.Msg) (tea.Cmd, bool) {
	if m.statusPane == nil {
		return nil, false
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "alt+esc":
			m.statusPane = nil
			return nil, true
		case "ctrl+c":
			if m.running && m.cancel != nil {
				m.cancel()
				m.act = "interrupting…"
			} else {
				m.statusPane = nil
			}
			return nil, true
		}
		var c tea.Cmd
		*m.statusPane, c = m.statusPane.Update(msg)
		return c, true
	case tea.MouseMsg:
		var c tea.Cmd
		*m.statusPane, c = m.statusPane.Update(msg)
		return c, true
	case tea.PasteMsg:
		return nil, true
	}
	return nil, false // lifecycle/meter messages continue to reach the chat model
}

func (m *model) statusDetails() string {
	cfg := m.statusConfig()
	var b strings.Builder
	field := func(k, v string) { fmt.Fprintf(&b, "%s: %s\n", k, statusText(v)) }
	b.WriteString("RUNTIME\n")
	field("Provider/model", m.opt.Title)
	if m.runtime.Delegated {
		reported := m.runtime.Reported
		if reported == "" {
			reported = "not reported yet (known after the agent's first turn)"
		}
		field("Model in use (agent-reported)", reported)
	}
	field("API route", m.opt.APIType)
	field("Authentication", m.runtime.Auth)
	if m.runtime.ModelOverride {
		field("Request model override", m.runtime.Model+" (context/prices may refer to selected model)")
	}
	effort := m.runtime.Effort
	if effort == "" {
		effort = "not managed here"
	}
	field("Requested effort", effort)
	field("Effort source", m.runtime.EffortSource+"; remote support/acceptance is not verified")
	b.WriteString("\nAUTHORITY\n")
	field("Execution", m.shellLabel())
	field("Environment", m.shellPolicy.Environment)
	if m.runtime.Delegated {
		field("Delegated tools", "not confined by the model-shell sandbox")
		field("Permission requests", m.runtime.Permission+" (only requests the external agent makes)")
		if m.runtime.Policy == "rook" {
			if m.runtime.AgentSandboxed {
				field("Permission policy", "match larik (sandbox on): Claude Code runs Bash in its own sandbox and accepts project edits without asking; requests outside that are asked")
			} else {
				field("Permission policy", "match larik (sandbox off): every request is approved, as larik's own shell runs commands without asking")
			}
		}
		if m.runtime.Bypassed() {
			field("Agent permission mode", "bypassPermissions from the agent's arguments: it runs every tool without asking; the policy above never applies")
		} else if m.runtime.AgentPermissionMode != "" && m.runtime.Policy == "" {
			field("Agent permission mode", m.runtime.AgentPermissionMode+" from the agent's arguments; requests it settles itself never reach the policy above")
		}
		field("Agent's own allow rules", "tools the agent's own settings already allow run without a request reaching here")
		field("Agent environment", "agent-specific sign-in variables are retained when filtering")
	} else if cfg.EffectiveMode() != "plan" {
		field("Native shell approvals", "none; model commands do not ask first")
	}
	if cfg.EffectiveMode() == "plan" {
		field("Model-shell network", "no model shell is exposed; model API traffic is still permitted")
	} else if m.shellPolicy.Mode == "project" && !m.runtime.Delegated {
		field("Model-shell network", m.shellPolicy.Network+"; does not restrict harness model API traffic")
		field("Shell writes", "project, session, temporary and tool-cache folders, plus configured exceptions")
		field("Shell reads/sockets", "credential folders and Unix sockets restricted, subject to exceptions")
	} else {
		field("Model-shell network", "not restricted by larik for this execution route")
	}
	paths := func(label string, ps []string) {
		if len(ps) > 0 {
			field(label, strings.Join(ps, ", "))
		}
	}
	paths("Configured extra writes", m.shellPolicy.Write)
	paths("Configured extra denied reads", m.shellPolicy.DenyRead)
	paths("Configured read exceptions", m.shellPolicy.AllowRead)
	paths("Configured socket exceptions", m.shellPolicy.AllowSockets)
	field("Mode", cfg.EffectiveMode())
	if cfg.EffectiveMode() == "plan" {
		field("Plan authority", "scoped read_file, list_files, search_files only; no shell, MCP or subagents")
		field("User !commands", "disabled in Plan mode; switch to /build first")
	} else {
		field("User !commands", "always outside the model-shell sandbox")
	}
	field("Boundary", "sandbox/environment filtering is not a strong security boundary; use a VM for untrusted code")
	field("Environment caveat", "commands may still see parent environment secrets through process listings; keep keys in auth.json and launch without exported secrets")
	b.WriteString("\nUSAGE & LIMITS\n")
	ctx, _ := m.contextLabel()
	field("Context", ctx)
	source := m.meta.ContextSource
	if source == "" {
		source = "unknown (no measurement or legacy session)"
	}
	field("Context source", fmt.Sprintf("%s; updated at session turn %d", source, m.meta.ContextTurn))
	field("Context meaning", "last-request input or an estimate; later tool results and unsent input may not be included")
	cost := m.costLabel()
	if cost == "" {
		cost = "unknown; no usage/pricing yet"
	}
	field("Cost", cost)
	costSource := m.meta.CostSource
	if costSource == "" {
		costSource = "unknown (no pricing yet or legacy session)"
	}
	field("Cost source", costSource)
	field("Cost meaning", "accounted usage, not guaranteed billing; failed, unreported or in-flight work may be missing")
	if m.runtime.Auth == "ChatGPT" {
		field("ChatGPT route", "catalog cost estimate, not subscription billing or remaining quota")
	}
	if cfg.MaxCostUSD != nil {
		field("Cost guard", fmt.Sprintf("$%.2f session-accounted guard; not a hard billing ceiling", *cfg.MaxCostUSD))
	} else {
		field("Cost guard", "off")
	}
	field("Model-call cap", fmt.Sprintf("%d per user task (0 means unlimited; delegated internal calls are not counted)", cfg.MaxTurns))
	field("Task deadline", fmt.Sprintf("%ds (0 means off)", cfg.TaskTimeoutS))
	field("Command timeout", fmt.Sprintf("%ds", cfg.BashTimeoutS))
	compaction := "overflow only (early compaction off)"
	if cfg.Compaction.Enabled {
		compaction = "early threshold and overflow"
	}
	if m.runtime.Delegated {
		compaction = "agent-managed"
	}
	field("Compaction", compaction)
	if !m.runtime.Delegated {
		if threshold, ok := cfg.Compaction.Threshold(cfg.ContextWindow); ok {
			field("Compaction threshold", fmt.Sprintf("%d tokens; reserve %d", threshold, cfg.Compaction.Fill().ReserveTokens))
		}
	}
	field("Session token totals", fmt.Sprintf("in %d; cached %d; out %d", m.meta.InputTokens, m.meta.CachedTokens, m.meta.OutputTokens))
	field("Read-only subagents", fmt.Sprintf("enabled %t; parallel %d; task allowance %d; session workers %d / requests %d", cfg.Subagents.Enabled && !m.runtime.Delegated && cfg.EffectiveMode() != "plan", cfg.Subagents.MaxParallel, cfg.Subagents.MaxTasks, m.meta.SubagentCalls, m.meta.SubagentRequests))
	b.WriteString("\nWORKSPACE / SESSION\n")
	field("Workdir", cfg.Workdir)
	field("Session", filepath.Base(m.statusDir))
	field("Title", m.statusInfo.Title)
	field("Session turn", fmt.Sprint(m.meta.Turn))
	if m.running {
		field("Activity", m.act)
	}
	if warnings := m.statusWarnings(); len(warnings) > 0 {
		b.WriteString("\nWARNINGS\n")
		for _, w := range warnings {
			field("Warning", w)
		}
	}
	b.WriteString("\nSAVED CHANGES REQUIRING RESTART\n")
	if !m.configRestart {
		b.WriteString("None.\n")
	} else if len(m.restartFields) > 0 {
		for _, path := range m.restartFields {
			field("Pending", path)
		}
	} else {
		b.WriteString("Settings saved; restart required.\n")
	}
	b.WriteString("Active values above remain unchanged by pending restart settings. Use /config to edit settings.\n")
	return b.String()
}

// fitScreen also handles physical terminals smaller than the input/picker minimum.
// Keep the bottom (input and safety meter) rather than overflowing the alternate screen.
func fitScreen(content string, width, height int) string {
	lines := strings.Split(content, "\n")
	if len(lines) > height {
		lines = lines[len(lines)-height:]
	}
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], width, "")
	}
	for len(lines) < height {
		lines = append([]string{""}, lines...)
	}
	return strings.Join(lines, "\n")
}
