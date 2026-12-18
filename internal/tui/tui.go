// Package tui is the Bubble Tea interface. It is inline (no alternate screen): finished output goes to the
// terminal's scrollback, and only a small live area (streaming text, activity, input, meter) is redrawn.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"

	"larik-rook/internal/agent"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
	"larik-rook/internal/setup"
	"larik-rook/internal/snapshots"
)

// Options configures the UI.
type Options struct {
	Agent *agent.Agent
	// Build resolves "provider/model" (or just a model) for /model; nil disables switching.
	Build func(spec string) (*setup.Result, error)
	// APIType of the running provider: switching across API types would break the native transcript.
	APIType string
	Title   string
	// Undo takes back the last turn's file changes; nil when undo is unavailable.
	Undo func() (*snapshots.Result, error)
	// Sessions lists resumable sessions for this folder, newest first; Resume switches to one.
	Sessions func() []session.Listed
	Resume   func(session.Listed) error
	// ShowHistory replays the conversation on start (a continued session).
	ShowHistory bool
}

// Messages delivered from the agent goroutine.
type (
	deltaMsg     string
	toolStartMsg struct{ cmd, desc string }
	toolEndMsg   string
	noticeMsg    string
	meterMsg     session.Meta
	retryMsg     struct {
		n    int
		wait time.Duration
		why  string
	}
	doneMsg struct {
		err error
	}
)

var (
	dim    = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF8A2A")).Bold(true)
	errSty = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF4A4A"))
	toolSt = lipgloss.NewStyle().Foreground(lipgloss.Color("#7AA2F7"))
)

type model struct {
	opt     Options
	ag      *agent.Agent
	in      textinput.Model
	sp      spinner.Model
	md      *glamour.TermRenderer
	width   int
	running bool
	cancel  context.CancelFunc
	stream  strings.Builder
	act     string
	meta    session.Meta
	quit    bool
	ctrlC   time.Time
	// send delivers a message to the program from the agent goroutine; tests replace it.
	send func(tea.Msg)
	root context.Context
}

func newModel(root context.Context, o Options) *model {
	in := textinput.New()
	in.Prompt = "› "
	in.Placeholder = "Ask for something, or /help"
	in.Focus()
	m := &model{opt: o, ag: o.Agent, in: in, sp: spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		width: 80, meta: o.Agent.Sess.Meta, root: root}
	m.resize(80)
	return m
}

// Run starts the interface and blocks until the user quits.
func Run(ctx context.Context, o Options) error {
	m := newModel(ctx, o)
	p := tea.NewProgram(m)
	m.send = p.Send
	m.hook()
	_, err := p.Run()
	if m.cancel != nil {
		m.cancel()
	}
	return err
}

// hook connects agent events to the program.
func (m *model) hook() {
	m.ag.Ev = agent.Events{
		Text:      func(s string) { m.send(deltaMsg(s)) },
		ToolStart: func(cmd, desc string) { m.send(toolStartMsg{cmd, desc}) },
		ToolEnd:   func(r string) { m.send(toolEndMsg(r)) },
		Notice:    func(t string) { m.send(noticeMsg(t)) },
		Status:    func(string) { m.send(meterMsg(m.ag.Sess.Meta)) }, // called on the agent goroutine
		Retry: func(n int, wait time.Duration, why string) {
			m.send(retryMsg{n, wait, why})
		},
	}
}

func (m *model) resize(w int) {
	m.width = max(w, 20)
	m.in.SetWidth(m.width - 4)
	if r, err := glamour.NewTermRenderer(glamour.WithStandardStyle("dark"), glamour.WithWordWrap(min(m.width-2, 100))); err == nil {
		m.md = r
	}
}

func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{textinput.Blink, m.sp.Tick}
	if m.opt.ShowHistory {
		cmds = append(cmds, m.replay())
	}
	return tea.Batch(cmds...)
}

// replay prints the end of the conversation so a continued session shows where it left off.
func (m *model) replay() tea.Cmd {
	type line struct{ role, text string }
	var all []line
	for _, it := range m.ag.Sess.Items {
		if role, text := m.ag.Prov.Text(it); role != "" && strings.TrimSpace(text) != "" {
			if strings.HasPrefix(text, provider.SummaryPrefix) {
				all = append(all, line{"note", "earlier conversation was compacted into a summary"})
				continue
			}
			all = append(all, line{role, text})
		}
	}
	if len(all) == 0 {
		return nil
	}
	const keep = 8
	var out []string
	if len(all) > keep {
		out = append(out, dim.Render(fmt.Sprintf("… %d earlier messages", len(all)-keep)))
		all = all[len(all)-keep:]
	}
	for _, l := range all {
		switch l.role {
		case "note":
			out = append(out, dim.Render("⟲ "+l.text))
		case "user":
			out = append(out, accent.Render("› ")+l.text)
		default:
			out = append(out, m.render(l.text))
		}
	}
	return tea.Println(strings.Join(out, "\n") + "\n" + dim.Render("— continuing —"))
}

// render turns markdown into styled terminal text for the scrollback.
func (m *model) render(s string) string {
	if m.md == nil {
		return s
	}
	out, err := m.md.Render(s)
	if err != nil {
		return s
	}
	return strings.Trim(out, "\n")
}

// flush moves the streamed text into the scrollback.
func (m *model) flush() tea.Cmd {
	t := strings.TrimSpace(m.stream.String())
	m.stream.Reset()
	if t == "" {
		return nil
	}
	return tea.Println(m.render(t))
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width)
		return m, nil
	case spinner.TickMsg:
		var c tea.Cmd
		m.sp, c = m.sp.Update(msg)
		return m, c
	case deltaMsg:
		m.stream.WriteString(string(msg))
		return m, nil
	case toolStartMsg:
		m.act = msg.desc
		return m, tea.Sequence(m.flush(), tea.Println(toolSt.Render("• "+msg.desc)+"\n"+dim.Render("  $ "+firstLines(msg.cmd, 3))))
	case toolEndMsg:
		return m, tea.Println(dim.Render(indent(tail(string(msg), 8))))
	case noticeMsg:
		return m, tea.Println(dim.Render("⟲ " + string(msg)))
	case meterMsg:
		m.meta = session.Meta(msg)
		return m, nil
	case retryMsg:
		return m, tea.Println(dim.Render(fmt.Sprintf("↻ retry %d in %.1fs: %s", msg.n, msg.wait.Seconds(), msg.why)))
	case doneMsg:
		m.running, m.act, m.cancel = false, "", nil
		cmds := []tea.Cmd{m.flush()}
		switch {
		case msg.err == nil:
		case strings.Contains(msg.err.Error(), "context canceled"):
			cmds = append(cmds, tea.Println(dim.Render("— interrupted —")))
		default:
			cmds = append(cmds, tea.Println(errSty.Render("✗ "+msg.err.Error())))
		}
		return m, tea.Sequence(cmds...)
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	var c tea.Cmd
	m.in, c = m.in.Update(msg)
	return m, c
}

func (m *model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		switch {
		case m.running:
			m.cancel()
			m.act = "interrupting…"
		case m.in.Value() != "":
			m.in.Reset()
		case time.Since(m.ctrlC) < 2*time.Second:
			return m, tea.Quit
		default:
			m.ctrlC = time.Now()
			return m, tea.Println(dim.Render("press ctrl+c again to quit"))
		}
		return m, nil
	case "ctrl+d":
		if !m.running && m.in.Value() == "" {
			return m, tea.Quit
		}
	case "enter":
		text := strings.TrimSpace(m.in.Value())
		m.in.Reset()
		if text == "" {
			return m, nil
		}
		if m.running && strings.HasPrefix(text, "/") {
			return m, tea.Println(dim.Render("commands wait until the turn ends (ctrl+c interrupts it)"))
		}
		if m.running {
			m.ag.Steer(text) // delivered before the model's next call
			return m, tea.Println(dim.Render("↳ queued: " + text))
		}
		if strings.HasPrefix(text, "/") {
			return m.command(text)
		}
		return m, tea.Sequence(tea.Println(accent.Render("› ")+text), m.start(text))
	}
	var c tea.Cmd
	m.in, c = m.in.Update(msg)
	return m, c
}

// start runs the agent on text in its own goroutine.
func (m *model) start(text string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.root)
	m.cancel, m.running, m.act = cancel, true, ""
	ag, send := m.ag, m.send
	go func() {
		_, err := ag.Submit(ctx, text)
		send(doneMsg{err})
	}()
	return nil
}

func (m *model) command(text string) (tea.Model, tea.Cmd) {
	f := strings.Fields(text)
	say := func(s string) (tea.Model, tea.Cmd) { return m, tea.Println(dim.Render(s)) }
	switch f[0] {
	case "/quit", "/exit":
		return m, tea.Quit
	case "/help":
		return say("/model <provider/model>  switch model (same API type)\n/undo  take back the last turn's file changes\n" +
			"/resume [N]  list or continue an earlier session here\n/quit  leave   ctrl+c  interrupt a turn\n" +
			"While the model works, anything you type is queued and delivered before its next call.")
	case "/model":
		if len(f) < 2 {
			return say("current: " + m.opt.Title + "\nusage: /model <provider/model>")
		}
		if m.opt.Build == nil {
			return say("model switching is not available here")
		}
		r, err := m.opt.Build(f[1])
		if err != nil {
			return m, tea.Println(errSty.Render("✗ " + err.Error()))
		}
		if string(r.Target.APIType) != m.opt.APIType {
			return m, tea.Println(errSty.Render(fmt.Sprintf("✗ %s speaks %s, this session %s; its transcript cannot be "+
				"carried over. Start a new session.", f[1], r.Target.APIType, m.opt.APIType)))
		}
		w := int(r.Target.Model.ContextWindow)
		m.ag.Switch(r.Provider, r.Prices, &w)
		m.opt.Title = r.Target.ProviderID + "/" + r.Target.Model.ID
		return say("model: " + m.opt.Title)
	case "/undo":
		if m.opt.Undo == nil {
			return say("undo is not available here")
		}
		res, err := m.opt.Undo()
		if err != nil {
			return m, tea.Println(errSty.Render("✗ " + err.Error()))
		}
		msg := undoMessage(res)
		// The model must know its edits are gone, or its next command works from files that no longer exist.
		m.ag.Note("[harness] the person undid your last turn (" + clipText(res.Label, 60) + "): " + undoFacts(res))
		return say(msg)
	case "/resume":
		return m.resume(f[1:])
	}
	return say("unknown command " + f[0] + " (try /help)")
}

func (m *model) resume(args []string) (tea.Model, tea.Cmd) {
	if m.opt.Sessions == nil || m.opt.Resume == nil {
		return m, tea.Println(dim.Render("resume is not available here"))
	}
	list := m.opt.Sessions()
	if len(args) == 0 {
		if len(list) == 0 {
			return m, tea.Println(dim.Render("no earlier sessions in this folder"))
		}
		var b strings.Builder
		for i, l := range list {
			fmt.Fprintf(&b, "%2d  %-9s %s\n", i+1, ago(l.Info.Updated), clipText(l.Info.Title, 70))
		}
		return m, tea.Println(dim.Render(strings.TrimRight(b.String(), "\n") + "\n/resume N to continue one"))
	}
	var n int
	if _, err := fmt.Sscan(args[0], &n); err != nil || n < 1 || n > len(list) {
		return m, tea.Println(errSty.Render("✗ no session " + args[0] + " (see /resume)"))
	}
	if err := m.opt.Resume(list[n-1]); err != nil {
		return m, tea.Println(errSty.Render("✗ " + err.Error()))
	}
	m.meta = m.ag.Sess.Meta
	return m, tea.Sequence(tea.Println(dim.Render("resumed: "+clipText(list[n-1].Info.Title, 70))), m.replay())
}

func undoFacts(r *snapshots.Result) string {
	var parts []string
	if len(r.Restored) > 0 {
		parts = append(parts, "restored to before it: "+strings.Join(limit(r.Restored, 20), ", "))
	}
	if len(r.Kept) > 0 {
		parts = append(parts, "taken back around the person's later edits: "+strings.Join(limit(r.Kept, 20), ", "))
	}
	if len(r.Conflicts) > 0 {
		parts = append(parts, "left as they are because the person changed them afterwards: "+strings.Join(limit(r.Conflicts, 20), ", "))
	}
	if len(parts) == 0 {
		return "no files had changed."
	}
	return strings.Join(parts, "; ") + "."
}

func undoMessage(r *snapshots.Result) string {
	return fmt.Sprintf("undid “%s”: %d restored, %d kept around your edits, %d left alone\n%s",
		clipText(r.Label, 50), len(r.Restored), len(r.Kept), len(r.Conflicts), undoFacts(r))
}

func limit(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(append([]string(nil), s[:n]...), fmt.Sprintf("and %d more", len(s)-n))
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func (m *model) View() tea.View {
	var b strings.Builder
	if s := m.stream.String(); strings.TrimSpace(s) != "" {
		b.WriteString(lipgloss.NewStyle().Width(m.width).Render(tail(s, 10)) + "\n")
	}
	if m.running {
		act := m.act
		if act == "" {
			act = "thinking…"
		}
		b.WriteString(m.sp.View() + " " + dim.Render(act+"  (ctrl+c to interrupt)") + "\n")
	}
	b.WriteString(m.in.View() + "\n")
	b.WriteString(m.meter())
	return tea.NewView(b.String())
}

// meter is the footer: model, context bar, cost and time.
func (m *model) meter() string {
	var parts []string
	parts = append(parts, m.opt.Title)
	if w := m.ag.Cfg.ContextWindow; w != nil && *w > 0 {
		frac := float64(m.meta.LastContext) / float64(*w)
		parts = append(parts, fmt.Sprintf("ctx %s %s/%s", bar(frac, 10), short(m.meta.LastContext), short(*w)))
	} else {
		parts = append(parts, "ctx "+short(m.meta.LastContext))
	}
	if m.ag.Prices != nil {
		parts = append(parts, fmt.Sprintf("$%.2f", m.meta.CostUSD))
	}
	parts = append(parts, fmt.Sprintf("%.1fm", time.Since(m.meta.T0).Minutes()))
	return dim.Render(strings.Join(parts, " · "))
}

func bar(frac float64, n int) string {
	frac = max(0, min(1, frac))
	full := int(frac*float64(n) + 0.5)
	return accent.Render(strings.Repeat("█", full)) + dim.Render(strings.Repeat("░", n-full))
}

func short(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

// tail keeps the last n lines, marking what was cut.
func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= n {
		return strings.Join(lines, "\n")
	}
	return fmt.Sprintf("… %d earlier lines\n", len(lines)-n) + strings.Join(lines[len(lines)-n:], "\n")
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[:n], "\n  ") + fmt.Sprintf("\n  … %d more lines", len(lines)-n)
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }
