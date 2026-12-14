package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"larik/internal/config"
	"larik/internal/hooks"
	"larik/internal/llm"
	"larik/internal/mcp"
	"larik/internal/permission"
	"larik/internal/providers"
	"larik/internal/textutil"
)

var modeCycle = []permission.Mode{permission.ModeBuild, permission.ModePlan, permission.ModeChat}

func (m *model) sttLanguageCommand(arg string, info, fail func(string) tea.Cmd) tea.Cmd {
	if m.opts.Config == nil {
		return fail("audio configuration is unavailable")
	}
	if strings.TrimSpace(arg) == "" {
		language := m.opts.Config.Audio.STT.Language
		if language == "" {
			language = "auto"
		}
		return info("STT language: " + language)
	}

	var language string
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "id", "indonesian", "indonesia":
		language = "id"
	case "en", "english", "inggris":
		language = "en"
	case "auto":
		language = "" // detected per recording
	default:
		return fail("STT language must be id/indonesian, en/english or auto")
	}
	if err := m.opts.Config.SetSTTLanguage(language); err != nil {
		return fail("couldn't save STT language: " + err.Error())
	}
	m.opts.Config.Audio.STT.Language = language
	if m.opts.Audio != nil {
		m.opts.Audio.SetSTTLanguage(language)
	}
	if language == "" {
		return info("STT language set to auto · saved as default")
	}
	return info("STT language set to " + language + " · saved as default")
}

func (m *model) cycleMode() tea.Cmd {
	perms := m.agent.Perms()
	cur := perms.Mode()
	next := modeCycle[0]
	for i, md := range modeCycle {
		if md == cur {
			next = modeCycle[(i+1)%len(modeCycle)]
		}
	}
	if err := m.persistMode(next); err != nil {
		return m.println(m.st.err.Render("couldn't save mode: " + err.Error()))
	}
	return nil
}

// busyWhat says what keeps the agent busy, for commands that must wait.
func (m *model) busyWhat() string {
	switch {
	case m.compactCancel != nil:
		return "the conversation is being compacted"
	case m.shellCancel != nil:
		return "a ! command is running"
	}
	return "a turn is running"
}

func (m *model) command(line string) tea.Cmd {
	fields := strings.Fields(line)
	name, args := fields[0], fields[1:]
	arg := strings.Join(args, " ")
	info := func(s string) tea.Cmd { return m.println(m.st.dim.Render(s)) }
	fail := func(s string) tea.Cmd { return m.println(m.st.err.Render(s)) }

	// Commands that would race with a running turn, "!" command or
	// compaction.
	if !m.idle() {
		switch name {
		case "/model", "/connect", "/providers", "/execution", "/db", "/reload", "/undo", "/compact", "/clear", "/sessions", "/resume", "/new", "/fork", "/rewind":
			return fail(name + " is unavailable while " + m.busyWhat() + m.interruptHint())
		}
	}

	switch name {
	case "/help", "/?":
		return info(helpText)

	case "/quit", "/exit", "/q":
		return tea.Quit

	case "/model":
		if arg == "" {
			return m.openModelPicker()
		}
		return m.switchModel(arg, m.agent.Effort())

	case "/providers":
		return m.openProviders()
	case "/db":
		return m.openDatabase()

	case "/permissions":
		return m.openPermissions()

	case "/statusline":
		return m.openStatusLineEditor()

	case "/sidebar-config":
		return m.openSidebarEditor()

	case "/keybindings":
		return m.openKeybindingsEditor()

	case "/web-search-config":
		return m.openWebSearchEditor()

	case "/mcp-config":
		return m.openMCPEditor()

	case "/lsp-config":
		return m.openLSPEditor()

	case "/models-config":
		return m.openModelsEditor()

	case "/hooks-config":
		return m.openHooksEditor()

	case "/stt-config":
		return m.openSTTEditor()

	case "/tts-config":
		return m.openTTSEditor()

	case "/keys":
		m.showKeys = true
		return nil

	case "/config", "/settings":
		if arg != "" {
			return m.configCommand(arg)
		}
		return m.openSettings("")

	case "/theme":
		if arg == "" {
			return m.openSettings("theme")
		}
		return m.setTheme(arg)

	case "/connect":
		if arg != "" {
			if _, ok := providers.ChoiceFor(arg); !ok {
				return fail("unknown provider " + arg + " (known: " + strings.Join(providers.Names(), ", ") + ")")
			}
		}
		return m.openWizard(arg)

	case "/routing":
		if arg == "" {
			return m.openRouting(rtPreset)
		}
		return m.routingCommand(args, info, fail)

	case "/effort":
		if arg == "" {
			e := string(m.agent.Effort())
			if e == "" {
				e = "default"
			}
			return info("effort: " + e)
		}
		if arg != "default" && arg != "low" && arg != "medium" && arg != "high" && arg != "xhigh" && arg != "max" {
			return fail("unknown effort " + arg)
		}
		effort := llm.Effort(arg)
		if arg == "default" {
			effort = llm.EffortDefault
		}
		if err := m.opts.Config.SetUserSetting("effort", string(effort)); err != nil {
			return fail("couldn't save effort: " + err.Error())
		}
		m.opts.Config.Effort = effort
		m.agent.SetEffort(effort)
		return info("effort set to " + arg + " · saved as default")

	case "/mode":
		if arg == "" {
			return m.openModePicker()
		}
		md, err := permission.ParseMode(arg)
		if err != nil {
			return fail(err.Error())
		}
		return m.setMode(md)

	case "/sampling":
		return m.samplingCommand(arg)

	case "/reload":
		if m.agent.RunningBackground() > 0 {
			return fail("wait for background tasks before reloading")
		}
		return m.askReload("Reload app services and start a fresh model context? (The session transcript stays saved)", m.reloadApp)

	case "/diff":
		return m.openChanges()

	case "/undo":
		paths, err := m.agent.Undo()
		if err != nil {
			return fail(err.Error())
		}
		return info("↶ restored " + m.shortPaths(strings.Join(paths, ", ")))

	case "/compact":
		ctx, cancel := context.WithCancel(context.Background())
		m.compactCancel = cancel
		m.busyLabel = "Compacting conversation…" + paren(m.keyHint(actInterrupt, "to cancel"))
		a := m.agent
		return tea.Batch(m.spin.Tick, func() tea.Msg {
			summary, compaction, err := a.Compact(ctx, nil)
			if err != nil && ctx.Err() != nil {
				err = context.Canceled // however the provider reported it
			}
			return compactedMsg{summary: summary, compaction: compaction, err: err}
		})

	case "/clear":
		m.agent.Clear()
		stateErr := m.agent.ClearCodeState() // a fresh start for scripts too
		m.stats = m.agent.Stats()
		m.resetConversation() // what is on screen matches what the model sees
		cleared := m.println(m.st.dim.Render("── context cleared ──"))
		if stateErr != nil {
			return tea.Sequence(cleared, fail("couldn't clear run_code state: "+stateErr.Error()))
		}
		return cleared

	case "/init":
		if !m.idle() {
			m.queue = append(m.queue, line)
			return info("/init will run when this turn ends")
		}
		return m.submit(line) // the agent expands it

	case "/export":
		return m.exportSession(arg, info, fail)

	case "/copy":
		return m.copyReply()

	case "/speak":
		if arg == "" {
			arg = m.lastReply
		}
		return m.speak(arg)

	case "/stt-language":
		return m.sttLanguageCommand(arg, info, fail)

	case "/debug":
		return m.debugCommand(arg)

	case "/trace":
		return m.openTrace(arg)

	case "/vim":
		if m.vim != nil {
			return m.configCommand("editor_mode=normal")
		}
		return m.configCommand("editor_mode=vim")

	case "/info":
		m.showInfo = !m.showInfo
		return nil

	case "/context":
		return m.contextMapCommand()

	case "/timeline":
		return m.timelineCommand()

	case "/cost":
		s := m.agent.Stats()
		cost := "unknown (model not in price catalog)"
		if s.CostUSD > 0 {
			cost = fmt.Sprintf("$%.4f", s.CostUSD)
		}
		out := fmt.Sprintf("input %d · output %d · cache read %d · cache write %d · cost %s",
			s.Total.Input, s.Total.Output, s.Total.CacheRead, s.Total.CacheWrite, cost)
		if c := m.opts.Config; c != nil && c.Routing().Budget.SessionUSD > 0 {
			b := c.Routing().Budget
			out += fmt.Sprintf(" of $%.2f budget", b.SessionUSD)
		}
		if s.DelegatedTasks > 0 {
			totalTokens := s.Total.Input + s.Total.Output
			delegatedTokens := s.Delegated.Input + s.Delegated.Output
			share := float64(0)
			if totalTokens > 0 {
				share = 100 * float64(delegatedTokens) / float64(totalTokens)
			}
			mainCost := max(s.CostUSD-s.DelegatedCostUSD, 0)
			out += fmt.Sprintf("\n  delegated %s · subagents %.0f%% of input/output tokens · main $%.4f / subagents $%.4f", textutil.Plural(s.DelegatedTasks, "task"), share, mainCost, s.DelegatedCostUSD)
		} else if r := m.opts.Config.Routing(); r.Delegation != config.DelegationManual && r.Delegation != "" {
			out += "\n  routing configured · 0 delegated tasks"
		}
		if line := compactionCostLine(s); line != "" {
			out += "\n  " + line
		}
		if spend := m.agent.SpendByModel(); len(spend) > 1 {
			for _, sp := range spend {
				c := "unpriced"
				if sp.Priced {
					c = fmt.Sprintf("$%.4f", sp.CostUSD)
				}
				out += fmt.Sprintf("\n  %-32s %9s · in %d · out %d · cache read %d", sp.Model, c, sp.Usage.Input, sp.Usage.Output, sp.Usage.CacheRead)
			}
			if note := routingSavingsNote(m.agent.Model(), s.Total, s.CostUSD); note != "" {
				out += "\n" + note
			}
		}
		return info(out)

	case "/mcp":
		return m.mcpCommand(args, info, fail)

	case "/hooks":
		return m.hooksCommand(args, info, fail)

	case "/trust":
		return m.trustCommand(args, info, fail)

	case "/skills":
		return m.skillsCommand(info)

	case "/memory":
		return m.memoryCommand(args, info, fail)

	case "/agents":
		return m.agentsCommand(info)

	case "/lsp":
		return m.lspCommand(info)

	case "/tasks":
		return m.tasksCommand(args, info, fail)

	case "/worktrees":
		return m.worktreesCommand(args, info, fail)

	case "/sessions", "/resume", "/new", "/fork", "/rewind":
		return m.sessionCommand(name, args, info, fail)

	case "/rename":
		return m.renameSession(arg, info, fail)

	case "/prompt":
		return m.promptCommand(args, info, fail)
	}
	if sk, ok := m.opts.Skills.Get(strings.TrimPrefix(name, "/")); ok && sk.UserInvocable {
		if !m.idle() {
			m.queue = append(m.queue, line)
			return nil
		}
		return m.submit(line) // the agent expands the skill
	}
	if strings.HasPrefix(name, "/"+mcp.Prefix) && m.opts.MCP != nil {
		for _, p := range m.opts.MCP.Prompts() {
			if "/"+p.Command == name {
				if !m.idle() {
					m.queue = append(m.queue, line)
					return nil
				}
				return m.submit(line) // the agent fetches the prompt
			}
		}
	}
	return fail("unknown command " + name + " (try /help or /skills)")
}

func (m *model) mcpCommand(args []string, info, fail func(string) tea.Cmd) tea.Cmd {
	mgr := m.opts.MCP
	if mgr == nil {
		return fail("MCP is not available")
	}
	if len(args) >= 2 && args[0] == "login" {
		return m.mcpLogin(args[1])
	}
	if len(args) >= 2 && args[0] == "logout" {
		if err := mgr.Logout(args[1]); err != nil {
			return fail(err.Error())
		}
		return info("signed out of " + args[1] + "; its tools leave at the next fresh context (/clear)")
	}
	if len(args) >= 2 && args[0] == "approve" {
		name := args[1]
		cfg, ok := mgr.Config(name)
		if !ok {
			return fail("no MCP server named " + name)
		}
		if err := mgr.Approve(name); err != nil {
			return fail(err.Error())
		}
		what := cfg.URL
		if cfg.Transport() == "stdio" {
			what = strings.TrimSpace(cfg.Command + " " + strings.Join(cfg.Args, " "))
		}
		return info(fmt.Sprintf("approved %s (%s); starting it now. Its tools join the next fresh context (/clear or a new session).", name, what))
	}
	statuses := mgr.Statuses()
	if len(statuses) == 0 {
		return info("no MCP servers configured (add mcp_servers to .larik/settings.json or ~/.config/larik/config.json, or a .mcp.json)")
	}
	var b strings.Builder
	for _, st := range statuses {
		mark := map[mcp.State]string{mcp.StateConnected: "●", mcp.StateFailed: "✗", mcp.StateConnecting: "…", mcp.StateNeedsApproval: "?", mcp.StateDisabled: "○"}[st.State]
		fmt.Fprintf(&b, "%s %s  [%s] %s", mark, st.Name, st.Transport, st.State)
		if st.State == mcp.StateConnected {
			fmt.Fprintf(&b, " · %s", textutil.Plural(len(st.Tools), "tool"))
			if len(st.Prompts) > 0 {
				fmt.Fprintf(&b, " · %s", textutil.Plural(len(st.Prompts), "prompt"))
			}
			if st.Resources {
				b.WriteString(" · resources (@" + st.Name + ":…)")
			}
		}
		b.WriteString("\n")
		if st.Err != "" {
			fmt.Fprintf(&b, "    %s\n", st.Err)
		}
		if st.State == mcp.StateNeedsAuth {
			fmt.Fprintf(&b, "    /mcp login %s\n", st.Name)
		}
		if st.State == mcp.StateNeedsApproval {
			fmt.Fprintf(&b, "    defined in %s · /mcp approve %s\n", st.Source, st.Name)
		}
		for _, t := range st.Tools {
			fmt.Fprintf(&b, "    %s\n", t)
		}
		for _, p := range st.Prompts {
			fmt.Fprintf(&b, "    %s\n", p)
		}
	}
	return info(strings.TrimRight(b.String(), "\n"))
}

func (m *model) trustCommand(args []string, info, fail func(string) tea.Cmd) tea.Cmd {
	cfg := m.opts.Config
	if len(args) == 0 {
		switch {
		case cfg.InstructionsTrusted():
			return info("this folder is trusted: its AGENTS.md/CLAUDE.md and project skills reach the model · /trust off to stop")
		case cfg.InstructionTrustDecided():
			return info("this folder is not trusted (you declined) · /trust on to load its instructions and project skills")
		}
		var skipped []string
		if m.opts.App != nil {
			skipped = m.opts.App.ProjectContent()
		}
		if len(skipped) == 0 {
			return info("this folder is not trusted, and has no instruction files or project skills to load")
		}
		return info("this folder is not trusted; not given to the model: " + strings.Join(skipped, ", ") + " · review them, then /trust on")
	}
	var on bool
	switch args[0] {
	case "on", "yes":
		on = true
	case "off", "no", "never":
	default:
		return fail("usage: /trust [on|off]")
	}
	if err := cfg.SetInstructionTrust(on); err != nil {
		return fail(err.Error())
	}
	m.opts.Skills.HideProject(!on)
	if on {
		return info("folder trusted: its instruction files join the prompt from the next fresh context (/clear); project skills are available now")
	}
	return info("folder not trusted: its instruction files leave the prompt from the next fresh context (/clear); project skills are hidden from the model now")
}

func (m *model) hooksCommand(args []string, info, fail func(string) tea.Cmd) tea.Cmd {
	cfg := m.opts.Config
	if len(args) >= 1 && args[0] == "approve" {
		if cfg.ProjectHooks.Empty() {
			return info("no project hooks to approve")
		}
		if err := cfg.ApproveProjectHooks(); err != nil {
			return fail(err.Error())
		}
		m.opts.Hooks.SetConfig(cfg.ActiveHooks())
		return info("project hooks approved (pinned to their current content) and active now")
	}
	var b strings.Builder
	list := func(title string, c hooks.Config) {
		if c.Empty() {
			return
		}
		b.WriteString(title + "\n")
		for _, ev := range hooks.Events {
			for _, mt := range c[ev] {
				matcher := mt.Matcher
				if matcher == "" {
					matcher = "*"
				}
				for _, h := range mt.Hooks {
					what := h.Command
					if h.Type == "prompt" {
						what = "prompt: " + textutil.OneLine(h.Prompt, 70)
						if h.Model != "" {
							what += " (" + h.Model + ")"
						}
					}
					fmt.Fprintf(&b, "  %-16s %-12s %s\n", ev, matcher, what)
				}
			}
		}
	}
	list("personal (~/.config/larik/config.json, private project settings):", cfg.TrustedHooks)
	if !cfg.ProjectHooks.Empty() {
		state := "approved"
		if !cfg.ProjectHooksApproved() {
			state = "NOT approved; they will not run until you run /hooks approve"
		}
		list("project (.larik/settings.json), "+state+":", cfg.ProjectHooks)
	}
	if b.Len() == 0 {
		return info("no hooks configured (add \"hooks\" to ~/.config/larik/config.json or .larik/settings.json)")
	}
	return info(strings.TrimRight(b.String(), "\n"))
}

func (m *model) skillsCommand(info func(string) tea.Cmd) tea.Cmd {
	set := m.opts.Skills
	if set == nil || len(set.List()) == 0 {
		return info("no skills or commands found (add <name>/SKILL.md under .larik/skills, ~/.config/larik/skills or .claude/skills, or a command as <name>.md under .claude/commands or ~/.claude/commands)")
	}
	var b strings.Builder
	for _, sk := range set.List() {
		flags := []string{sk.Scope}
		if sk.Command {
			flags[0] += " command"
		}
		switch {
		case sk.Hidden:
			flags = append(flags, "hidden by skills.hide")
		case !sk.ModelInvocable:
			flags = append(flags, "manual only")
		}
		if !sk.UserInvocable {
			flags = append(flags, "model only")
		}
		desc := textutil.OneLine(sk.Description, 90)
		fmt.Fprintf(&b, "/%-24s %s  [%s]\n", strings.TrimSpace(sk.Name+" "+sk.ArgumentHint), desc, strings.Join(flags, ", "))
	}
	for _, sk := range set.Shadowed {
		fmt.Fprintf(&b, "  shadowed: %s (%s)\n", sk.Name, sk.Path)
	}
	for _, w := range set.Warnings {
		fmt.Fprintf(&b, "  ! %s\n", w)
	}
	return info(strings.TrimRight(b.String(), "\n"))
}

func (m *model) agentsCommand(info func(string) tea.Cmd) tea.Cmd {
	set := m.opts.Agents
	if set == nil {
		return info("subagents are disabled")
	}
	var b strings.Builder
	if !m.taskToolAvailable() {
		b.WriteString("delegation unavailable: this session has no task tool\n\n")
	}
	for _, d := range set.List() {
		tools, model := "all tools", "inherits model"
		if d.Tools != nil {
			tools = strings.Join(d.Tools, ", ")
		}
		if d.Model != "" && d.Model != "inherit" {
			model = d.Model
		}
		desc := textutil.OneLine(d.Description, 90)
		fmt.Fprintf(&b, "%-18s %s\n  %s · %s · %s\n", d.Name, desc, tools, model, d.Source)
	}
	for _, w := range set.Warnings {
		fmt.Fprintf(&b, "  ! %s\n", w)
	}
	b.WriteString("define more in .larik/agents/<name>.md or .claude/agents/<name>.md")
	return info(b.String())
}

func (m *model) lspCommand(info func(string) tea.Cmd) tea.Cmd {
	statuses := m.opts.LSP.Statuses()
	if len(statuses) == 0 {
		return info("no language servers found on PATH (gopls, typescript-language-server, pyright-langserver, rust-analyzer, clangd), and none configured under \"lsp\"")
	}
	var b strings.Builder
	for _, st := range statuses {
		state := "idle (starts on first matching file)"
		if len(st.Running) > 0 {
			state = "running in " + strings.Join(st.Running, ", ")
		}
		if len(st.Failed) > 0 {
			state = "failed: " + strings.Join(st.Failed, "; ")
		}
		fmt.Fprintf(&b, "%-11s %s\n  %s · %s\n", st.Name, st.Command, st.Languages, state)
	}
	b.WriteString("server logs: ~/.local/share/larik/logs/lsp-<name>.log")
	return info(b.String())
}

func (m *model) tasksCommand(args []string, info, fail func(string) tea.Cmd) tea.Cmd {
	if len(args) >= 2 && args[0] == "stop" {
		if err := m.agent.StopBackground(args[1]); err != nil {
			return fail(err.Error())
		}
		return info("stopped " + args[1])
	}
	tasks := m.agent.BackgroundTasks()
	if len(tasks) == 0 {
		return info("no background tasks (the model starts them with task(background: true))")
	}
	var b strings.Builder
	for _, t := range tasks {
		elapsed := time.Since(t.Started)
		if !t.Finished.IsZero() {
			elapsed = t.Finished.Sub(t.Started)
		}
		fmt.Fprintf(&b, "%-6s %-10s %6s  %s\n", t.ID, t.Status, elapsed.Round(time.Second), t.Label)
	}
	return info(strings.TrimRight(b.String(), "\n"))
}

// routingCommand handles "/routing role=provider/model …", "role=" to
// make a role inherit again, "budget=2.50", "tokens=2000000" and "show", saving to the user
// config.
func (m *model) routingCommand(args []string, info, fail func(string) tea.Cmd) tea.Cmd {
	cfg := m.opts.Config
	if len(args) == 1 && args[0] == "show" {
		return info("model routing (main model " + m.agent.ProviderName() + "/" + m.agent.Model() + "):\n" + routingSummary(cfg))
	}
	r := cfg.Routing()
	for _, a := range args {
		key, val, ok := strings.Cut(a, "=")
		if !ok || key == "" {
			return fail("usage: /routing [show | policy=manual|balanced|aggressive | role=provider/model | role= | role.isolation=worktree | role.max_turns=<n> | budget=<usd> | tokens=<n>]")
		}
		val = strings.TrimSpace(val)
		if role, opt, ok := strings.Cut(key, "."); ok {
			o := r.Options[role]
			switch opt {
			case "isolation":
				if val != "" && val != "worktree" && val != "none" {
					return fail("isolation is worktree or none")
				}
				o.Isolation = val
			case "max_turns":
				n := 0
				if val != "" {
					var err error
					if n, err = strconv.Atoi(val); err != nil || n < 1 {
						return fail("max_turns is a positive number")
					}
				}
				o.MaxTurns = n
			case "context":
				if val != "" && val != "minimal" {
					return fail("context is minimal or empty")
				}
				o.Context = val
			default:
				return fail("unknown role option " + opt + " (isolation, max_turns, context)")
			}
			r.Options[role] = o
			continue
		}
		switch key {
		case "policy":
			p := config.DelegationPolicy(val)
			if p != config.DelegationManual && p != config.DelegationBalanced && p != config.DelegationAggressive {
				return fail("policy is manual, balanced, or aggressive")
			}
			r.Delegation = p
		case "budget":
			b, err := parseBudget(val, "")
			if err != nil {
				return fail(err.Error())
			}
			r.Budget.SessionUSD = b.SessionUSD
		case "tokens":
			n := int64(0)
			if val != "" {
				var err error
				if n, err = strconv.ParseInt(val, 10, 64); err != nil || n < 0 {
					return fail("tokens is a whole number of tokens, like 2000000 (empty or 0 removes the cap)")
				}
			}
			r.Budget.SessionTokens = n
		case "fallbacks", "fallback":
			return fail("set fallbacks with /routing (no arguments)")
		default:
			if val != "" && providers.IsRole(cfg, val) {
				return fail(key + " must name a provider/model, not the role " + val)
			}
			if val != "" {
				if _, err := providers.Resolve(cfg, val); err != nil {
					return fail(key + ": " + err.Error())
				}
			}
			if val == "" {
				delete(r.Roles, key)
				delete(r.Fallbacks, key)
			} else {
				r.Roles[key] = val
			}
		}
	}
	if err := cfg.SaveRouting(cfg.UserConfigPath(), r); err != nil {
		return fail(err.Error())
	}
	return info("✓ saved to " + tildePath(cfg.UserConfigPath()) + " · role destinations apply to the next task; policy applies after /clear\n" + routingSummary(cfg))
}

// routingSavingsNote compares what this session actually spent against
// what running every request on mainModel alone would have cost, so
// routing to cheaper models shows its payoff. It says nothing when the
// main model itself has no known price, since there is nothing to
// compare against.
func routingSavingsNote(mainModel string, total llm.Usage, actualUSD float64) string {
	info := llm.Lookup(mainModel)
	if info.InputPrice+info.OutputPrice == 0 {
		return ""
	}
	counterfactual := info.Cost(total)
	if counterfactual <= 0 {
		return ""
	}
	saved := counterfactual - actualUSD
	if saved <= 0 {
		return fmt.Sprintf("  (on %s alone this would have cost $%.4f)", mainModel, counterfactual)
	}
	return fmt.Sprintf("  estimated routing saving $%.4f (%.0f%%) versus pricing the same tokens on %s ($%.4f); actual direct-run token use may differ",
		saved, 100*saved/counterfactual, mainModel, counterfactual)
}

type (
	mcpSignInURLMsg struct{ server, url string }
	mcpLoginDoneMsg struct{ server string }
)

// mcpLogin signs in to an http or sse MCP server: Larik opens the sign-in page
// in the browser and prints its URL, in case none opens.
func (m *model) mcpLogin(name string) tea.Cmd {
	mgr := m.opts.MCP
	urls := make(chan string, 1)
	mgr.SetSignInHook(func(server, url string) {
		if server == name {
			select {
			case urls <- url:
			default:
			}
		}
	})
	done, err := mgr.Login(name)
	if err != nil {
		return m.println(m.st.err.Render(err.Error()))
	}
	waitURL := func() tea.Msg {
		select {
		case u := <-urls:
			return mcpSignInURLMsg{name, u}
		case <-done:
			return nil
		}
	}
	waitDone := func() tea.Msg {
		<-done
		return mcpLoginDoneMsg{name}
	}
	return tea.Batch(m.println(m.st.dim.Render("connecting to "+name+"…")), waitURL, waitDone)
}

func (m *model) mcpLoginDone(name string) tea.Cmd {
	for _, st := range m.opts.MCP.Statuses() {
		if st.Name != name {
			continue
		}
		switch st.State {
		case mcp.StateConnected:
			return m.println(m.st.ok.Render("✓ connected to "+name) + m.st.dim.Render(" · "+textutil.Plural(len(st.Tools), "tool")+"; they join the next fresh context (/clear or a new session)"))
		default:
			return m.println(m.st.err.Render(name + ": " + st.Err))
		}
	}
	return nil
}
