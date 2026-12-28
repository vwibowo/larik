// Package tui is the Bubble Tea interface: a scrollable message view above, and below it the input box and the
// meter, pinned to the bottom of the screen. It uses the alternate screen, so the conversation scrolls inside the
// program (mouse wheel, PgUp/PgDn) rather than in the terminal's scrollback.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"larik/internal/agent"
	"larik/internal/attach"
	"larik/internal/catalog"
	"larik/internal/config"
	"larik/internal/configui"
	"larik/internal/provider"
	"larik/internal/sandbox"
	"larik/internal/session"
	"larik/internal/setup"
	"larik/internal/snapshots"
	"larik/internal/telemetry"
	"larik/internal/theme"
)

// Options configures the UI.
type Options struct {
	// Config enables the shared settings editor; nil keeps embedding optional.
	Config *configui.Options
	Agent  *agent.Agent
	// InitialPrompt is sent as the first input when the interface starts.
	InitialPrompt string
	// Build resolves "provider/model" (or just a model) for /model; nil disables switching.
	Build func(spec string) (*setup.Result, error)
	// ModelChanged records an accepted /model switch for the embedding.
	ModelChanged func(*setup.Result)
	// APIType of the running provider: switching across API types would break the native transcript.
	APIType string
	Runtime provider.RuntimeInfo // resolved, credential-free adapter settings
	Title   string
	Cwd     string
	// OpenTrace serves the session's trace to the browser and opens it, returning the address; nil disables /trace.
	OpenTrace func(sessionDir string) (string, error)
	// Undo takes back the last turn's file changes; nil when undo is unavailable.
	Undo func() (*snapshots.Result, error)
	// Sessions lists resumable sessions for this folder, newest first; Resume switches to one.
	Sessions func() []session.Listed
	Resume   func(session.Listed) error
	// NewSession starts a separate empty conversation on the current provider/model.
	NewSession func() error
	// Rename retitles the running session; Delete removes another one (never the running one).
	Rename func(title string) error
	Delete func(session.Listed) error
	// ShowHistory replays the conversation on start (a continued session).
	ShowHistory bool
	// History is earlier input, oldest first; SaveHistory is called with each message sent.
	History     []string
	SaveHistory func(string)
	// Startup is a hint shown under the header; Trust trusts the folder's AGENTS.md and says what happened.
	Startup string
	Trust   func() (string, error)
	// Providers lists every provider (agents first); NewProvider starts a new session on one and says what to tell the
	// person about it. The running session cannot move: its transcript is in the old provider's own format.
	Providers   func() []Choice
	NewProvider func(spec string) (*setup.Result, string, error)
	// Models lists what /model can switch to (same API type); Fork copies the session and moves into the copy.
	Models func() []Choice
	Fork   func() error
	// Untrusted says what project files were found but not loaded (empty when none); it is asked again after /trust,
	// and shown in the footer for as long as it is non-empty, since the startup hint scrolls away.
	Untrusted func() string
	// Safety describes the limits on the model's commands (empty when there are none); shown under the header.
	Safety string
	// Skills lists the skills the person can invoke as /name; read each time so a trust given meanwhile shows.
	Skills func() []Skill
	// Term tells the terminal what the program is doing and how to bring it back; nil tells it nothing.
	Term Term
}

// Term builds the reports the interface sends to the terminal as its state changes (OSC 7501 status, OSC 7577
// resume). Each method returns the bytes to write, or "" to send nothing.
type Term interface {
	// Status reports a state (idle, working, blocked, done, error), a blocked kind and a one-line reason.
	Status(state, kind, msg string) string
	// Resume reports how to bring back the running session; it is asked again whenever the session changes.
	Resume() string
	// Quit is sent as the interface ends: byPerson is true when the person quit, false for a signal or a failure.
	Quit(byPerson bool) string
}

// Skill is one invocable skill: /Name [task] asks the model to read Path and then do the task.
type Skill struct{ Name, Desc, Path string }

// Messages delivered from the agent goroutine.
type (
	deltaMsg     string
	toolStartMsg struct{ cmd, desc string }
	toolEndMsg   string
	noticeMsg    string
	// permissionMsg is a delegated agent asking to run something; the agent goroutine waits on reply.
	permissionMsg struct {
		desc  string
		reply chan bool
	}
	meterMsg struct {
		meta   session.Meta
		window int
	}
	retryMsg struct {
		n    int
		wait time.Duration
		why  string
	}
	doneMsg struct {
		err error
	}
	bangMsg struct {
		cmd, out string
		err      error
	}
)

var (
	dim         = theme.Muted()
	accent      = theme.Accent()
	warnSty     = theme.Warning()
	errSty      = theme.Error()
	toolSt      = theme.Tool()
	boxSty      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	composerSty = theme.Composer()
)

type kind int

const (
	kUser kind = iota
	kAssistant
	kTool
	kOutput
	kInfo
	kError
	kToolGroup
)

// block is one entry of the message list. Its rendering is cached per width.
type block struct {
	gapBefore bool // one blank line at a tool/prose boundary; included in the cache
	invalid   bool
	group     *toolGroup
	k         kind
	text      string
	extra     string // a tool block's command
	out       string
	w         int
}

type model struct {
	runtime                                            provider.RuntimeInfo
	shellPolicy                                        sandbox.Summary
	statusCfg                                          config.Config
	statusPriced                                       bool
	statusInfo                                         session.Info
	statusDir                                          string
	statusPane                                         *viewport.Model
	toolsPane                                          *toolInspector
	messages                                           *messageSelection
	messageReview                                      *messageReview
	messagePress                                       *messagePress
	messageTap                                         messageTap
	restartFields                                      []string
	lastActivity                                       time.Time
	conf                                               *configui.Model
	configBase                                         config.Document
	configRestart                                      bool
	reload                                             bool // /reload: quit, and let the caller start again
	opt                                                Options
	ag                                                 *agent.Agent
	ta                                                 textarea.Model
	composerWidth                                      int // last requested textarea width; avoid duplicate height recalculation
	vp                                                 viewport.Model
	sp                                                 spinner.Model
	md                                                 *glamour.TermRenderer
	width                                              int
	height                                             int
	blocks                                             []*block
	fixed                                              string // the rendered blocks, joined; rebuilt when they change or the width does
	dirty                                              bool
	running                                            bool
	cancel                                             context.CancelFunc
	stream                                             strings.Builder
	delivery                                           *textDelivery
	taskStarted, stageStarted                          time.Time
	timingContext                                      context.Context
	rendered                                           bool
	renderedStreamLen, renderedFixedLen, renderedWidth int
	act                                                string
	meta                                               session.Meta
	ctrlC                                              time.Time
	hist                                               []string
	pick                                               *picker         // an open list that replaces the input box
	perms                                              []permissionMsg // permission requests waiting for the list
	permPick                                           *picker         // the open list is a permission request
	hi                                                 int             // position in hist while browsing; len(hist) when not
	sug                                                *suggest        // completions for "/", "@" and "!" shown above the input
	sugVal                                             string          // the input the suggestions were computed for
	sugOff                                             string          // the input whose suggestions the person closed with esc
	idx                                                []string        // paths under the working folder, for "@" search
	idxAt                                              time.Time
	idxRoot                                            string
	bang                                               bool      // a "!" command is running
	untrusted                                          bool      // project files were found but not loaded: the footer says so
	escAt                                              time.Time // the last esc on an empty input: a second one soon after opens /rewind
	draft                                              string    // what was typed before browsing history
	// The terminal reports: what was last sent (to send only changes), the permission being asked, and how the last
	// turn ended until the person looks (a key or focus turns done and error back to idle).
	termStatusKey, termResumeKey string
	permDesc                     string
	outcome, outcomeMsg          string
	// send delivers a message to the program from the agent goroutine; tests replace it.
	send func(tea.Msg)
	root context.Context
}

func newModel(root context.Context, o Options) *model {
	ta := textarea.New()
	ta.SetPromptFunc(2, func(i textarea.PromptInfo) string {
		if i.LineNumber == 0 {
			return "› "
		}
		return "  " // continuation lines of a multi-line message
	})
	ta.Placeholder = "Ask for something · / commands · @ files · ! shell"
	ta.ShowLineNumbers = false
	ta.DynamicHeight, ta.MinHeight, ta.MaxHeight = true, 1, 8
	ta.SetVirtualCursor(true)
	// Enter sends; a newline is shift+enter, alt+enter or ctrl+j.
	ta.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "alt+enter", "ctrl+j"))
	st := theme.TextAreaStyles()
	st.Focused.CursorLine = lipgloss.NewStyle() // no highlighted line behind the text
	st.Focused.Prompt = accent
	ta.SetStyles(st)
	ta.Focus()
	vp := viewport.New()
	vp.MouseWheelEnabled = true
	m := &model{opt: o, ag: o.Agent, ta: ta, vp: vp, sp: spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		width: 80, height: 24, meta: o.Agent.Sess.Meta, root: root, hist: append([]string(nil), o.History...)}
	if o.Config != nil {
		if s, err := config.Read(o.Config.Home); err == nil {
			m.configBase = s.Document.Clone()
		}
	}
	m.runtime = o.Runtime
	if m.runtime.Auth == "" {
		m.runtime = provider.DescribeRuntime(m.ag.Prov)
	}
	m.shellPolicy = m.ag.Confine.Summary()
	m.captureStatus()
	m.hi = len(m.hist)
	m.checkTrust()
	m.resize(80, 24)
	m.add(kInfo, fmt.Sprintf("larik · %s%s\nenter send · shift+enter newline · shift+tab mode · /help",
		o.Title, map[bool]string{true: " · " + o.Cwd}[o.Cwd != ""]))
	if o.Safety != "" {
		safety := strings.SplitN(o.Safety, "\n", 2)[0]
		if strings.Contains(o.Safety, "process table") {
			safety += " · ⚠ secret environment variables may appear in process listings; keep keys in auth.json"
		}
		m.add(kInfo, safety)
	}
	if o.Startup != "" {
		m.add(kInfo, compactBanner(o.Startup, m.width-2))
	}
	return m
}

// compactBanner keeps startup guidance to one readable terminal row. Full details remain available in config and
// command output, while the banner gives the first actionable safety facts without pushing the prompt off-screen.
func compactBanner(s string, width int) string {
	s = strings.Join(strings.Fields(s), " ")
	if width < 1 || lipgloss.Width(s) <= width {
		return s
	}
	runes := []rune(s)
	for len(runes) > 0 && lipgloss.Width(string(runes))+1 > width {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimRight(string(runes), " .,;·") + "…"
}

// Run starts the interface and blocks until the user quits.
func Run(ctx context.Context, o Options) error {
	m := newModel(ctx, o)
	p := tea.NewProgram(m)
	m.send = p.Send
	m.hook()
	_, err := p.Run()
	if o.Term != nil { // the program has stopped drawing: write straight to the terminal
		// A reload is not the person leaving: the terminal keeps the resume record for the session that starts next.
		_, _ = os.Stdout.WriteString(o.Term.Quit(err == nil && ctx.Err() == nil && !m.reload))
	}
	if m.delivery != nil {
		m.delivery.Close()
	}
	if m.conf != nil {
		m.conf.Shutdown()
	}
	if m.cancel != nil {
		m.cancel()
	}
	if err == nil && m.reload {
		return ErrReload
	}
	return err
}

// ErrReload is what Run returns after /reload: the program is to start again on the same session, with the saved
// settings. The caller does that once everything has been shut down.
var ErrReload = errors.New("reload requested")

// askNext opens the next waiting permission request, when no other list is open. Closing the list without a choice
// denies: the agent is waiting for an answer and must always get one.
func (m *model) askNext() {
	if m.pick != nil || len(m.perms) == 0 {
		return
	}
	req := m.perms[0]
	m.perms = m.perms[1:]
	answer := func(ok bool) { req.reply <- ok } // buffered: a closed turn cannot block it
	desc := strings.Join(strings.Fields(req.desc), " ")
	m.permDesc = desc
	m.pick = &picker{title: "the agent wants to run: " + clipText(desc, 100) + " —",
		all:    []Choice{{"allow", "run it this once"}, {"deny", "refuse it"}},
		onPick: func(c Choice) { answer(c.Spec == "allow") }, onClose: func() { answer(false) }}
	m.permPick = m.pick
	m.dirty = true
}

// denyPermissions closes a permission list and drops the waiting ones: the turn they belonged to is over.
func (m *model) denyPermissions() {
	for _, r := range m.perms {
		r.reply <- false
	}
	m.perms = nil
	if m.permPick != nil && m.pick == m.permPick {
		m.permPick.onClose()
		m.pick = nil
	}
	m.permPick = nil
}

// hook connects agent events to the program.
func (m *model) hook() {
	if m.delivery != nil {
		m.delivery.Close()
	}
	m.delivery = newTextDelivery(m.root, func(msg tea.Msg) { m.send(msg) })
	control := func(msg tea.Msg) { m.delivery.Flush(); m.send(msg) }
	m.ag.Ev = agent.Events{
		Text:      m.delivery.Write,
		Stage:     func(s agent.Stage) { control(stageMsg(s)) },
		Timing:    func(r telemetry.Report) { control(noticeMsg(telemetry.Summary(r))) },
		ToolEvent: func(e provider.ToolEvent) { control(e) },
		Notice:    func(t string) { control(noticeMsg(t)) },
		Permission: func(ctx context.Context, desc string) bool {
			reply := make(chan bool, 1)
			control(permissionMsg{desc, reply})
			select {
			case ok := <-reply:
				return ok
			case <-ctx.Done():
				return false
			}
		},
		Meter: func(meta session.Meta) {
			window := 0
			if w := m.ag.Cfg.ContextWindow; w != nil {
				window = *w
			}
			m.send(meterMsg{meta, window})
		}, // called on the agent goroutine
		Retry: func(n int, wait time.Duration, why string) {
			control(retryMsg{n, wait, why})
		},
	}
}

// ---- layout ----------------------------------------------------------------------------------------------- //

func (m *model) resize(w, h int) {
	m.width, m.height = max(w, 1), max(h, 1)
	if r, err := glamour.NewTermRenderer(glamour.WithStyles(theme.Markdown()),
		glamour.WithWordWrap(max(1, min(m.width-2, 100)))); err == nil {
		m.md = r
	}
	m.dirty = true
	m.layout()
}

// layout sizes the parts: the input box grows with its text, the message view takes what is left.
func (m *model) layout() {
	width := max(1, m.width-6) // border and padding
	if width != m.composerWidth {
		m.ta.SetWidth(width)
		m.composerWidth = width
	}
	box := m.ta.Height() + 2
	if m.messages != nil && m.messages.menu {
		box = m.messageMenuHeight()
	} else if m.pick != nil {
		box = m.pick.height()
	} else {
		box += m.sug.height()
	}
	m.vp.SetWidth(m.width)
	m.vp.SetHeight(max(1, m.height-box-2)) // an activity line above the box, the meter below
	m.refresh()
}

// refresh puts the blocks and the streaming text into the view, following the end unless the person scrolled up.
func (m *model) refresh() {
	if m.rendered && !m.dirty && m.renderedStreamLen == m.stream.Len() && m.renderedFixedLen == len(m.fixed) && m.renderedWidth == m.width {
		return
	}
	start := time.Now()
	defer func() {
		m.rendered = true
		m.renderedStreamLen = m.stream.Len()
		m.renderedFixedLen = len(m.fixed)
		m.renderedWidth = m.width
		if m.timingContext != nil {
			telemetry.Record(m.timingContext, "ui_refresh", start, time.Since(start), len(m.fixed)+m.stream.Len(), nil)
		}
	}()
	follow := m.vp.AtBottom() && m.messages == nil // selection pauses auto-follow while work continues
	var anchor *block
	intra, oldTop := 0, 0
	if !follow {
		for _, b := range m.blocks {
			h := strings.Count(b.out, "\n") + 1
			if oldTop+h > m.vp.YOffset() {
				anchor, intra = b, m.vp.YOffset()-oldTop
				break
			}
			oldTop += h
		}
	}
	if m.dirty {
		parts := make([]string, 0, len(m.blocks))
		for i, b := range m.blocks {
			gap := i > 0 && (b.group != nil || (m.blocks[i-1].group != nil && b.k != kUser))
			if gap != b.gapBefore {
				b.gapBefore = gap
				b.invalid = true
			}
			if b.invalid || b.w != m.width || b.out == "" {
				b.out, b.w = m.renderBlock(b), m.width
				if b.gapBefore {
					b.out = "\n" + b.out
				}
				b.invalid = false
			}
			parts = append(parts, b.out)
		}
		m.fixed, m.dirty = strings.Join(parts, "\n"), false
	}
	content := m.fixed
	if s := m.stream.String(); strings.TrimSpace(s) != "" {
		separator := "\n"
		if len(m.blocks) > 0 && m.blocks[len(m.blocks)-1].group != nil {
			separator = "\n\n"
		}
		content += separator + lipgloss.NewStyle().Width(m.width).Render(strings.TrimSpace(s))
	}
	m.vp.SetContent(content)
	if follow {
		m.vp.GotoBottom()
	} else if anchor != nil {
		top := 0
		for _, b := range m.blocks {
			if b == anchor {
				m.vp.SetYOffset(top + min(intra, strings.Count(b.out, "\n")))
				break
			}
			top += strings.Count(b.out, "\n") + 1
		}
	}
}

func (m *model) renderBlock(b *block) string {
	wrap := lipgloss.NewStyle().Width(m.width)
	switch b.k {
	case kToolGroup:
		return m.renderToolGroup(b.group)
	case kUser:
		return "\n" + wrap.Render(accent.Render("› ")+b.text)
	case kAssistant:
		return m.render(b.text)
	case kTool:
		return toolSt.Render("• "+b.text) + "\n" + dim.Render("  $ "+firstLines(b.extra, 3))
	case kOutput:
		return dim.Render(indent(tail(b.text, 8)))
	case kError:
		return wrap.Render(errSty.Render("✗ " + b.text))
	}
	return wrap.Render(dim.Render(b.text))
}

// add appends a block to the message list.
func (m *model) add(k kind, text string) *block {
	b := &block{k: k, text: text}
	m.blocks = append(m.blocks, b)
	m.dirty = true
	return b
}

// render turns markdown into styled terminal text.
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

// flush moves the streamed text into the message list.
func (m *model) flush() {
	t := strings.TrimSpace(m.stream.String())
	m.stream.Reset()
	if t != "" {
		m.add(kAssistant, t)
	}
}

// ---- update ----------------------------------------------------------------------------------------------- //

func (m *model) Init() tea.Cmd {
	if m.opt.ShowHistory {
		m.replay()
	}
	var first tea.Cmd
	if strings.TrimSpace(m.opt.InitialPrompt) != "" {
		m.ta.SetValue(m.opt.InitialPrompt)
		m.opt.InitialPrompt = ""
		first = m.submit()
	}
	return tea.Batch(textarea.Blink, m.sp.Tick, first)
}

// replay adds the end of the conversation so a continued session shows where it left off.
func (m *model) replay() {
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
		return
	}
	const keep = 8
	if len(all) > keep {
		m.add(kInfo, fmt.Sprintf("… %d earlier messages", len(all)-keep))
		all = all[len(all)-keep:]
	}
	for _, l := range all {
		switch l.role {
		case "note":
			m.add(kInfo, "⟲ "+l.text)
		case "user":
			m.add(kUser, l.text)
		default:
			m.add(kAssistant, l.text)
		}
	}
	m.add(kInfo, "— continuing —")
	m.refresh()
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.conf != nil {
		if size, ok := msg.(tea.WindowSizeMsg); ok {
			m.resize(size.Width, size.Height)
		}
		_, cmd := m.conf.Update(msg)
		if m.conf.Closed() {
			m.conf.Close()
			m.conf = nil
			m.checkTrust()
			m.refresh()
			return m, tea.Batch(cmd, m.ta.Focus())
		}
		return m, cmd
	}
	switch msg.(type) {
	case tea.KeyPressMsg, tea.FocusMsg: // the person is here: a finished turn's result has been seen
		m.outcome, m.outcomeMsg = "", ""
	}
	cmd := m.update(msg)
	if !m.running {
		m.captureStatus()
	}
	m.suggest()
	m.layout() // the input may have grown or shrunk, and content may have changed
	if t := m.termReport(); t != nil {
		cmd = tea.Batch(cmd, t)
	}
	return m, cmd
}

// termState is what the status report says now: waiting on a permission, working, or how the last turn ended.
func (m *model) termState() (state, kind, msg string) {
	switch {
	case m.permPick != nil && m.pick == m.permPick:
		return "blocked", "permission", "wants to run: " + m.permDesc
	case m.running:
		if m.act == "" {
			return "working", "", "working"
		}
		return "working", "", m.act
	case m.outcome != "":
		return m.outcome, "", m.outcomeMsg
	}
	return "idle", "", ""
}

// termReport sends the status and resume reports that changed since the last ones sent.
func (m *model) termReport() tea.Cmd {
	if m.opt.Term == nil {
		return nil
	}
	var out string
	state, kind, msg := m.termState()
	if k := state + "\x00" + kind + "\x00" + msg; k != m.termStatusKey {
		m.termStatusKey = k
		out += m.opt.Term.Status(state, kind, msg)
	}
	// The transcript is the agent goroutine's while a turn runs; the session is looked at between turns only.
	if !m.running {
		if k := m.ag.Sess.Dir + "\x00" + strconv.FormatBool(len(m.ag.Sess.Items) > 0); k != m.termResumeKey {
			m.termResumeKey = k
			out += m.opt.Term.Resume()
		}
	}
	if out == "" {
		return nil
	}
	return tea.Raw(out)
}

func (m *model) update(msg tea.Msg) tea.Cmd {
	if cmd, handled := m.toolsInput(msg); handled {
		return cmd
	}
	if cmd, handled := m.statusInput(msg); handled {
		return cmd
	}
	if cmd, handled := m.messageInput(msg); handled {
		return cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return nil
	case spinner.TickMsg:
		var c tea.Cmd
		m.sp, c = m.sp.Update(msg)
		return c
	case stageMsg:
		if !m.running || (!m.taskStarted.IsZero() && msg.TaskStarted.Before(m.taskStarted)) {
			return nil
		}
		if msg.Trace != nil {
			telemetry.Record(msg.Trace, "ui_lag", msg.Started, time.Since(msg.Started), 0, nil)
		}
		m.lastActivity = time.Now()
		m.taskStarted = msg.TaskStarted
		m.stageStarted = msg.Started
		m.timingContext = msg.Trace
		m.act = stageLabel(msg.Name)
		if msg.Name == "waiting_provider" {
			if act := m.toolActivity(); act != "" {
				m.act = act
			}
		}
		return nil
	case deltaMsg:
		m.lastActivity = time.Now()
		m.stream.WriteString(string(msg))
		return nil
	case provider.ToolEvent:
		m.toolEvent(msg)
		return nil
	case toolStartMsg:
		m.flush()
		m.act = msg.desc
		m.add(kTool, msg.desc).extra = msg.cmd
		return nil
	case toolEndMsg:
		m.act = "waiting for provider"
		m.stageStarted = time.Now()
		m.add(kOutput, string(msg))
		return nil
	case noticeMsg:
		m.add(kInfo, "⟲ "+string(msg))
		return nil
	case permissionMsg:
		m.clearMessageUI()
		m.toolsPane = nil
		m.statusPane = nil // approvals take precedence over the read-only inspector
		m.perms = append(m.perms, msg)
		m.askNext()
		return nil
	case meterMsg:
		m.meta = msg.meta
		if msg.window > 0 {
			window := msg.window
			m.statusCfg.ContextWindow = &window
		} else {
			m.statusCfg.ContextWindow = nil
		}
		return nil
	case retryMsg:
		m.add(kInfo, fmt.Sprintf("↻ retry %d in %.1fs: %s", msg.n, msg.wait.Seconds(), msg.why))
		return nil
	case bangMsg:
		m.running, m.bang, m.act, m.cancel = false, false, "", nil
		m.add(kOutput, msg.out)
		if msg.err != nil {
			m.add(kError, msg.err.Error())
		}
		// The model did not see this command run; without a note it would not know what changed.
		m.ag.Note("[harness] the person ran `" + clipText(msg.cmd, 200) + "` in the shell themselves (not you); it printed:\n" +
			clipText(msg.out, 4000))
		return nil
	case doneMsg:
		toolState := "finished" // a missing end event is not an authoritative failure
		if errors.Is(msg.err, context.Canceled) {
			toolState = "interrupted"
		}
		m.finishTools(toolState)
		m.timingContext = nil
		m.meta = m.ag.Sess.Meta
		m.running, m.act, m.cancel = false, "", nil
		m.denyPermissions()
		m.flush()
		switch {
		case msg.err == nil:
			m.outcome, m.outcomeMsg = "done", "reply ready"
		case strings.Contains(msg.err.Error(), "context canceled"):
			m.add(kInfo, "— interrupted —") // an interrupted program is at rest: idle
		default:
			m.add(kError, msg.err.Error())
			m.outcome, m.outcomeMsg = "error", msg.err.Error()
		}
		return nil
	case tea.BlurMsg:
		// The window lost focus: stop the cursor blinking and hide it, as other terminal programs do.
		m.ta.Blur()
		return nil
	case tea.FocusMsg:
		return m.ta.Focus()
	case tea.PasteMsg:
		m.refocus()
		if m.pick != nil {
			m.pick.filter += msg.Content
			m.pick.sel = 0
			return nil
		}
		if p, ok := pastedImage(msg.Content, m.cwd()); ok {
			m.ta.InsertString(attach.Quote(p) + " ")
			return nil
		}
	case tea.KeyPressMsg:
		blink := m.refocus()
		return tea.Batch(blink, m.key(msg))
	case tea.MouseMsg:
		var c tea.Cmd
		m.vp, c = m.vp.Update(msg) // wheel scrolling
		return c
	}
	var c tea.Cmd
	m.ta, c = m.ta.Update(msg) // paste and cursor blink
	return c
}

func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	if m.pick != nil {
		p := m.pick
		if p.key(msg) {
			if m.pick == p { // onPick may have opened another list
				m.pick = nil
			}
			m.askNext()
		}
		return nil
	}
	// Mode switching is an idle composer action, not completion or submission.
	// Pickers above and review/inspector routing retain ownership of their keys.
	if msg.String() == "shift+tab" || msg.String() == "f4" {
		if m.messages != nil {
			return nil
		}
		if m.runtime.Delegated && m.statusConfig().EffectiveMode() != "plan" {
			m.add(kInfo, "Plan mode is not available here: "+m.opt.Title+" runs its own tools. Use a native model provider for Plan.")
			return nil
		}
		mode := "plan"
		if m.statusConfig().EffectiveMode() == "plan" {
			mode = "build"
		}
		return m.command("/" + mode)
	}
	if c, ok := m.sugKey(msg); ok {
		return c
	}
	switch msg.String() {
	case "ctrl+g", "f6":
		m.selectMessages()
		return nil
	case "ctrl+o":
		m.openTools()
		return nil
	case "ctrl+c":
		switch {
		case m.running:
			m.cancel()
			m.act = "interrupting…"
		case m.ta.Value() != "":
			m.ta.Reset()
		case time.Since(m.ctrlC) < 2*time.Second:
			return tea.Quit
		default:
			m.ctrlC = time.Now()
			m.add(kInfo, "press ctrl+c again to quit")
		}
		return nil
	case "esc", "alt+esc":
		// esc on an empty input, twice quickly, goes back in the conversation; once only hints at it. Two escapes
		// that arrive together reach the program as one alt+esc, which counts as both.
		if m.running || m.ta.Value() != "" {
			break
		}
		if msg.String() == "alt+esc" || time.Since(m.escAt) < 1500*time.Millisecond {
			m.escAt = time.Time{}
			return m.rewind()
		}
		m.escAt = time.Now()
		return nil
	case "ctrl+d":
		if !m.running && m.ta.Value() == "" {
			return tea.Quit
		}
	case "pgup":
		m.vp.PageUp()
		return nil
	case "pgdown":
		m.vp.PageDown()
		return nil
	case "up":
		if m.ta.Line() == 0 && m.browse(-1) {
			return nil
		}
	case "down":
		if m.ta.Line() == m.ta.LineCount()-1 && m.browse(1) {
			return nil
		}
	case "enter":
		return m.submit()
	}
	var c tea.Cmd
	m.ta, c = m.ta.Update(msg)
	return c
}

// browse moves through earlier input; it reports whether it did, so the arrow keys otherwise move the cursor.
func (m *model) browse(d int) bool {
	next := m.hi + d
	if next < 0 || next > len(m.hist) || (d > 0 && m.hi == len(m.hist)) || len(m.hist) == 0 {
		return false
	}
	if m.hi == len(m.hist) {
		m.draft = m.ta.Value()
	}
	m.hi = next
	if m.hi == len(m.hist) {
		m.ta.SetValue(m.draft)
	} else {
		m.ta.SetValue(m.hist[m.hi])
	}
	return true
}

func (m *model) submit() tea.Cmd {
	text := strings.TrimSpace(m.ta.Value())
	if text == "" {
		return nil
	}
	if text == "/messages" {
		m.ta.Reset()
		m.selectMessages()
		return nil
	}
	if text == "/tools" {
		m.ta.Reset()
		m.openTools()
		return nil
	}
	if text == "/status" {
		m.ta.Reset()
		m.openStatus()
		return nil
	}
	if m.running && (m.bang || strings.HasPrefix(text, "/")) {
		m.add(kInfo, "wait until the current task finishes, then press Enter to send this message")
		return nil
	}
	m.ta.Reset()
	if len(m.hist) == 0 || m.hist[len(m.hist)-1] != text {
		m.hist = append(m.hist, text)
		if m.opt.SaveHistory != nil {
			m.opt.SaveHistory(text)
		}
	}
	m.hi = len(m.hist)
	if m.bang {
		m.add(kInfo, "wait for your shell command to finish (ctrl+c stops it)")
		return nil
	}
	if strings.HasPrefix(text, "!") {
		return m.shell(strings.TrimSpace(text[1:]))
	}
	if m.running {
		m.ag.Steer(text) // delivered before the model's next call
		m.add(kInfo, "↳ queued: "+text)
		return nil
	}
	if strings.HasPrefix(text, "/") {
		return m.command(text)
	}
	m.add(kUser, text)
	m.vp.GotoBottom()
	return m.start(text)
}

// start runs the agent on text in its own goroutine.
func (m *model) start(text string) tea.Cmd {
	m.captureStatus()
	ctx, cancel := context.WithCancel(m.root)
	m.cancel, m.running, m.act = cancel, true, ""
	m.taskStarted = time.Now()
	m.stageStarted = m.taskStarted
	m.lastActivity = m.taskStarted
	m.timingContext = nil
	ag, send := m.ag, m.send
	go func() {
		_, err := ag.Submit(ctx, text)
		if m.delivery != nil {
			m.delivery.Flush()
		}
		send(doneMsg{err})
	}()
	return nil
}

func (m *model) command(text string) tea.Cmd {
	f := strings.Fields(text)
	say := func(s string) tea.Cmd { m.add(kInfo, s); return nil }
	fail := func(s string) tea.Cmd { m.add(kError, s); return nil }
	switch f[0] {
	case "/quit", "/exit":
		return tea.Quit
	case "/plan", "/build":
		if m.running {
			return say("Wait for the current task to finish before switching modes.")
		}
		if len(f) != 1 {
			return fail("usage: " + f[0])
		}
		mode := strings.TrimPrefix(f[0], "/")
		if err := m.ag.SetMode(mode); err != nil {
			return fail(err.Error())
		}
		if m.opt.Config != nil {
			if m.opt.Config.Sources == nil {
				m.opt.Config.Sources = map[string]string{}
			}
			m.opt.Config.Sources["mode"] = "session " + f[0] + " switch"
		}
		m.captureStatus()
		if mode == "plan" {
			return say("Plan mode · read-only workspace tools only. Use /build when you are ready to implement.")
		}
		return say("Build mode · implementation and commands enabled under existing permissions and limits.")
	case "/status":
		m.openStatus()
		return nil
	case "/trace":
		return m.traceCommand(f[1:], say, fail)
	case "/reload":
		if m.running {
			return say("Wait for the current task to finish, or press Ctrl+C to stop it.")
		}
		if len(f) != 1 {
			return fail("usage: /reload")
		}
		m.reload = true
		return tea.Quit
	case "/sandbox", "/env", "/approvals":
		m.quickSet(f)
		return nil
	case "/config":
		if m.running {
			return say("Wait for the current task to finish, or press Ctrl+C to stop it.")
		}
		if m.opt.Config == nil {
			return say("Configuration is not available in this embedding.")
		}
		opt := *m.opt.Config
		opt.LaunchDocument = m.configBase.Clone()
		runtimeCfg := m.ag.Cfg
		if m.ag.Sess.Info.Provider != "" {
			runtimeCfg.Provider = m.ag.Sess.Info.Provider
		}
		if m.ag.Sess.Info.Model != "" {
			runtimeCfg.Model = m.ag.Sess.Info.Model
		}
		runtimeCfg.APIType = m.opt.APIType
		if target, err := catalog.Resolve(runtimeCfg.Provider, runtimeCfg.Model); err == nil {
			if !runtimeCfg.HasOverride("api_base") && runtimeCfg.APIBase == config.Default().APIBase {
				runtimeCfg.APIBase = target.BaseURL
			}
			if !runtimeCfg.HasOverride("api_key_env") && runtimeCfg.APIKeyEnv == config.Default().APIKeyEnv {
				runtimeCfg.APIKeyEnv = target.KeyEnv
			}
		}
		opt.Runtime = &runtimeCfg
		saved := opt.OnSave
		opt.OnSave = func(d config.Document) {
			if saved != nil {
				saved(d)
			}
			m.updateConfigRestart(d)
			if next, e := config.NextTaskConfig(runtimeCfg, d); e == nil {
				runtimeCfg = next
			}
			runtimeCfg.BashTimeoutS = m.ag.Cfg.BashTimeoutS
			runtimeCfg.ToolOutputMaxChars = m.ag.Cfg.ToolOutputMaxChars
			runtimeCfg.StatusLine = m.ag.Cfg.StatusLine
			runtimeCfg.RequestMaxRetries = m.ag.Cfg.RequestMaxRetries
			runtimeCfg.MaxTurns = m.ag.Cfg.MaxTurns
			runtimeCfg.MaxCostUSD = m.ag.Cfg.MaxCostUSD
			runtimeCfg.Compaction = m.ag.Cfg.Compaction
		}
		m.conf = configui.New(opt)
		m.conf.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
		return m.conf.Init()
	case "/messages":
		m.selectMessages()
		return nil
	case "/tools":
		m.openTools()
		return nil
	case "/help":
		var sb strings.Builder
		for _, c := range commands {
			fmt.Fprintf(&sb, "%-24s %s\n", strings.TrimSpace(c.name+" "+c.args), c.desc)
		}
		sb.WriteString("@path                    name a file or folder (type @ to search)\n" +
			"!command                 run a shell command yourself; the model is told its output\n" +
			"shift+tab / F4 toggle Plan/Build (idle only)\n" +
			"ctrl+g / F6 select messages · click message for actions\n" +
			"ctrl+o tool activity · ctrl+c interrupts · ↑/↓ earlier input · pgup/pgdn scroll\n" +
			"While the model works, anything you type is queued and delivered before its next call.")
		return say(sb.String())
	case "/model":
		if len(f) < 2 {
			if m.opt.Models == nil {
				return say("current: " + m.opt.Title + "\nusage: /model <provider/model>")
			}
			m.pick = &picker{title: "model (now " + m.opt.Title + ")", all: m.opt.Models(),
				onPick: func(c Choice) { m.command("/model " + c.Spec) }}
			return nil
		}
		if m.opt.Build == nil {
			return say("model switching is not available here")
		}
		r, err := m.opt.Build(f[1])
		if err != nil {
			return fail(err.Error())
		}
		if string(r.Target.APIType) != m.opt.APIType {
			return fail(fmt.Sprintf("%s speaks %s, this session %s; its transcript cannot be carried over. "+
				"Start a new session.", f[1], r.Target.APIType, m.opt.APIType))
		}
		var win *int // an agent that picks its own window (ACP) reports it later
		if w := int(r.Target.Model.ContextWindow); w > 0 {
			win = &w
		}
		m.ag.Switch(r.Provider, r.Prices, win)
		m.ag.Vision = r.Vision
		if m.opt.ModelChanged != nil {
			m.opt.ModelChanged(r)
		}
		if m.opt.Config != nil {
			if m.opt.Config.Sources == nil {
				m.opt.Config.Sources = map[string]string{}
			}
			m.opt.Config.Sources["provider"] = "session /model switch"
			m.opt.Config.Sources["model"] = "session /model switch"
		}
		m.opt.Title = r.Target.ProviderID + "/" + r.Target.Model.ID
		m.runtime = r.Runtime()
		// Lists and -c go by what the session last used, so record the switch now rather than at the next turn.
		m.ag.Sess.Info.Provider, m.ag.Sess.Info.Model = r.Target.ProviderID, r.Target.Model.ID
		if m.ag.Sess.Info.Title != "" {
			_ = m.ag.Sess.SaveInfo()
		}
		m.persistSelection(r, false)
		return say("model: " + m.opt.Title)
	case "/undo":
		if m.opt.Undo == nil {
			return say("undo is not available here")
		}
		res, err := m.opt.Undo()
		if err != nil {
			return fail(err.Error())
		}
		// The model must know its edits are gone, or its next command works from files that no longer exist.
		m.ag.Note("[harness] the person undid your last turn (" + clipText(res.Label, 60) + "): " + undoFacts(res))
		return say(undoMessage(res))
	case "/clear":
		return m.clearChat(f[1:])
	case "/resume":
		return m.resume(f[1:])
	case "/provider":
		return m.provider(f[1:])
	case "/fork":
		if m.opt.Fork == nil {
			return say("fork is not available here")
		}
		if err := m.opt.Fork(); err != nil {
			return fail(err.Error())
		}
		m.meta = m.ag.Sess.Meta
		return say("forked: you are now in a copy of this session; the original is unchanged (/resume goes back)")
	case "/rewind":
		return m.rewind()
	case "/rename":
		if m.opt.Rename == nil {
			return say("rename is not available here")
		}
		title := strings.TrimSpace(strings.TrimPrefix(text, f[0]))
		if title == "" { // start from the current title, so a small change is a small edit
			m.ta.SetValue("/rename " + m.ag.Sess.Info.Title)
			return nil
		}
		if err := m.opt.Rename(title); err != nil {
			return fail(err.Error())
		}
		return say("renamed: " + m.ag.Sess.Info.Title)
	case "/delete":
		return m.deleteSession()
	case "/skills":
		list := m.skills()
		if len(list) == 0 {
			return say("no skills. Put one in ~/.config/larik/skills/<name>/SKILL.md (a project's .larik/skills needs /trust)")
		}
		var sb strings.Builder
		for _, k := range list {
			fmt.Fprintf(&sb, "/%-20s %s\n", k.Name, clipText(k.Desc, 90))
		}
		return say(strings.TrimRight(sb.String(), "\n"))
	case "/trust":
		if m.opt.Trust == nil {
			return say("trust is not available here")
		}
		msg, err := m.opt.Trust()
		if err != nil {
			return fail(err.Error())
		}
		m.checkTrust()
		return say(msg)
	}
	for _, k := range m.skills() {
		if f[0] == "/"+k.Name {
			task := strings.TrimSpace(strings.TrimPrefix(text, f[0]))
			msg := fmt.Sprintf("Use the %q skill: read %s first.", k.Name, k.Path)
			if task != "" {
				msg += " " + task
			}
			m.add(kUser, text)
			m.vp.GotoBottom()
			return m.start(msg)
		}
	}
	return say("unknown command " + f[0] + " (try /help)")
}

// provider lists the providers, or starts a new session on the named one.
func (m *model) provider(args []string) tea.Cmd {
	if m.opt.NewProvider == nil || m.opt.Providers == nil {
		m.add(kInfo, "switching provider is not available here")
		return nil
	}
	if m.running {
		m.add(kInfo, "wait until the turn ends (ctrl+c interrupts it)")
		return nil
	}
	if len(args) == 0 {
		m.pick = &picker{title: "provider (now " + m.opt.Title + ") — starts a new session", all: m.opt.Providers(),
			onPick: func(c Choice) { m.provider([]string{c.Spec}) }}
		return nil
	}
	r, notice, err := m.opt.NewProvider(args[0])
	if err != nil {
		m.add(kError, err.Error())
		return nil
	}
	if m.opt.Config != nil {
		if m.opt.Config.Sources == nil {
			m.opt.Config.Sources = map[string]string{}
		}
		m.opt.Config.Sources["provider"] = "session /provider switch"
		m.opt.Config.Sources["model"] = "session /provider switch"
	}
	m.opt.APIType = string(r.Target.APIType)
	m.opt.Title = r.Target.ProviderID + "/" + r.Target.Model.ID
	m.runtime = r.Runtime()
	m.meta = m.ag.Sess.Meta
	m.clearMessageUI()
	m.blocks, m.dirty = nil, true // a new conversation replaces the old one on screen
	m.add(kInfo, "new session on "+m.opt.Title+" (/resume goes back to an earlier one)")
	m.persistSelection(r, true)
	if notice != "" {
		m.add(kInfo, "🔒 "+notice)
	}
	return nil
}

func (m *model) resume(args []string) tea.Cmd {
	if m.opt.Sessions == nil || m.opt.Resume == nil {
		m.add(kInfo, "resume is not available here")
		return nil
	}
	list := m.opt.Sessions()
	if len(args) == 0 {
		if len(list) == 0 {
			m.add(kInfo, "no earlier sessions in this folder")
			return nil
		}
		choices := make([]Choice, len(list))
		for i, l := range list {
			choices[i] = Choice{Spec: fmt.Sprint(i + 1), Detail: sessionDetail(l)}
		}
		m.pick = &picker{title: "resume", all: choices, onPick: func(c Choice) { m.resume([]string{c.Spec}) }}
		return nil
	}
	var n int
	if _, err := fmt.Sscan(args[0], &n); err != nil || n < 1 || n > len(list) {
		m.add(kError, "no session "+args[0]+" (see /resume)")
		return nil
	}
	if err := m.opt.Resume(list[n-1]); err != nil {
		m.add(kError, err.Error())
		return nil
	}
	m.meta = m.ag.Sess.Meta
	m.clearMessageUI()
	m.blocks, m.dirty = nil, true // the other conversation replaces this one on screen
	m.add(kInfo, "resumed: "+clipText(list[n-1].Info.Title, 70))
	m.replay()
	return nil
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

// ---- view ------------------------------------------------------------------------------------------------- //

func (m *model) View() tea.View {
	if m.conf != nil {
		return m.conf.View()
	}
	if m.messageReview != nil {
		return m.messageReviewView()
	}
	if m.toolsPane != nil {
		return m.toolsView()
	}
	if m.statusPane != nil {
		return m.statusView()
	}
	act := ""
	if m.running {
		a := m.act
		if m.bang {
			a = "user shell · not sandboxed"
		}
		if a == "" {
			a = "thinking…"
		}
		if !m.stageStarted.IsZero() {
			a += " · " + elapsed(time.Since(m.stageStarted))
		}
		if !m.lastActivity.IsZero() && time.Since(m.lastActivity) > 5*time.Second {
			a += " · quiet " + elapsed(time.Since(m.lastActivity))
		}
		act = lipgloss.NewStyle().MaxWidth(m.width).Render(m.sp.View() + " " + dim.Render(a+"  (ctrl+c to interrupt)"))
	} else if time.Since(m.escAt) < 1500*time.Millisecond {
		act = dim.Render("esc again to go back to an earlier message")
	} else if !m.vp.AtBottom() {
		act = dim.Render(fmt.Sprintf("↓ scrolled up · %d%% · pgdn / wheel to follow", int(m.vp.ScrollPercent()*100)))
	}
	if m.messages != nil {
		act = dim.Render(ansi.Truncate(m.messageSelectionHint(), m.width, "…"))
	}
	box := composerSty.Width(m.width).Render(m.ta.View())
	if m.messages != nil && m.messages.menu {
		box = m.messageMenuView()
	} else if m.pick != nil {
		box = m.pick.view(m.width)
	} else if m.sug != nil {
		box = m.sug.view(m.width) + "\n" + box
	}
	v := tea.NewView(fitScreen(strings.Join([]string{m.selectedMessagesView(), act, box, m.meter()}, "\n"), m.width, m.height))
	v.AltScreen = true
	v.ReportFocus = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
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

// ---- suggestions and "!" ---------------------------------------------------------------------------------- //

// suggest recomputes the list when the input changed; the choice restarts at the top for new text.
func (m *model) suggest() {
	v := m.ta.Value()
	if m.pick != nil || v == m.sugOff {
		m.sug, m.sugVal = nil, v
		return
	}
	if v == m.sugVal && m.sug != nil {
		return
	}
	if v != m.sugOff {
		m.sugOff = ""
	}
	m.sug, m.sugVal = m.compute(), v
}

// sugKey handles the keys that act on the open list; ok is false when the key is for the input.
func (m *model) sugKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	s := m.sug
	if s == nil || len(s.items) == 0 {
		return nil, false
	}
	switch msg.String() {
	case "up", "ctrl+p":
		s.sel = (s.sel + len(s.items) - 1) % len(s.items)
	case "down", "ctrl+n":
		s.sel = (s.sel + 1) % len(s.items)
	case "esc":
		m.sugOff = m.ta.Value()
		m.sug = nil
	case "tab":
		m.accept(s.items[s.sel])
	case "enter":
		it := s.items[s.sel]
		switch {
		case s.kind == '!':
			return nil, false // enter runs what was typed; tab takes an earlier command
		case it.run:
			m.accept(it)
			return m.submit(), true
		case s.kind == '/':
			m.accept(it) // a command with arguments: fill in the name and wait for them
		default:
			m.accept(it) // a file: put it in the text; a second enter sends
		}
	default:
		return nil, false
	}
	return nil, true
}

// accept puts the chosen item into the input in place of the token being completed.
func (m *model) accept(it item) {
	v := m.ta.Value()
	switch m.sug.kind {
	case '/':
		m.ta.SetValue(it.insert + " ")
	case 'm':
		m.ta.SetValue(v[:m.sug.from] + it.insert)
	case '!':
		m.ta.SetValue(it.insert)
	default:
		tail := " "
		if it.dir {
			tail = "" // keep completing inside the folder
		}
		ref := "@" + it.insert
		if !it.dir {
			ref = attach.Quote(it.insert) // a path with spaces needs quotes to stay one reference
		}
		m.ta.SetValue(v[:m.sug.from] + ref + tail)
	}
	m.sug, m.sugVal, m.sugOff = nil, "", ""
}

// shell runs a command the person typed after "!", shows what it printed, and tells the model about it.
func (m *model) shell(cmd string) tea.Cmd {
	if m.statusConfig().EffectiveMode() == "plan" {
		m.add(kInfo, "Plan mode does not execute commands. Switch to /build first.")
		return nil
	}
	if cmd == "" {
		m.add(kInfo, "usage: !<command>  runs it in "+m.cwd()+" and tells the model what it printed")
		return nil
	}
	if m.running {
		m.add(kInfo, "wait until the turn ends (ctrl+c interrupts it)")
		return nil
	}
	m.captureStatus()
	m.add(kTool, "you ran").extra = cmd
	ctx, cancel := context.WithCancel(m.root)
	m.cancel, m.running, m.bang, m.act = cancel, true, true, "running !"+clipText(cmd, 40)
	m.taskStarted = time.Now()
	m.stageStarted, m.lastActivity = m.taskStarted, m.taskStarted
	m.timingContext = nil
	send, dir := m.send, m.ag.Cfg.Workdir
	out := filepath.Join(m.ag.Sess.Dir, "outputs", fmt.Sprintf("user_%d.txt", time.Now().UnixNano()))
	go func() {
		defer cancel()
		_ = os.MkdirAll(filepath.Dir(out), 0o700)
		text, err := agent.RunBash(ctx, cmd, dir, out, 2*time.Minute, 20000)
		if errors.Is(err, context.Canceled) {
			text, err = "[stopped]", nil
		}
		send(bangMsg{cmd: cmd, out: text, err: err})
	}()
	return nil
}

// skills are the invocable skills, minus any whose name a built-in command already uses.
func (m *model) skills() []Skill {
	if m.opt.Skills == nil {
		return nil
	}
	var out []Skill
next:
	for _, k := range m.opt.Skills() {
		for _, c := range commands {
			if c.name == "/"+k.Name {
				continue next
			}
		}
		out = append(out, k)
	}
	return out
}

// pastedImage recognizes what a terminal pastes when an image file is dropped on it: its path, possibly quoted,
// backslash-escaped or as a file:// address.
func pastedImage(content, cwd string) (string, bool) {
	p := strings.TrimSpace(content)
	if p == "" || strings.Contains(p, "\n") {
		return "", false
	}
	p = strings.TrimPrefix(p, "file://")
	if len(p) > 1 && (p[0] == '\'' || p[0] == '"') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	} else {
		p = strings.NewReplacer("\\ ", " ", "\\(", "(", "\\)", ")").Replace(p)
	}
	if !attach.IsImagePath(p) {
		return "", false
	}
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, abs)
	}
	if st, err := os.Stat(abs); err != nil || st.IsDir() {
		return "", false
	}
	return abs, true
}

// rewind opens the list of earlier messages; choosing one takes the conversation (and, if wanted, the files) back to
// before it and puts the message in the input to be edited.
func (m *model) rewind() tea.Cmd {
	if m.ag.Delegated() {
		m.add(kInfo, "rewind is not available here: the agent keeps its own history")
		return nil
	}
	if m.running {
		m.add(kInfo, "wait until the turn ends (ctrl+c interrupts it)")
		return nil
	}
	turns := m.ag.Turns()
	if len(turns) == 0 {
		m.add(kInfo, "nothing to go back to yet")
		return nil
	}
	byID := map[string]agent.Turn{}
	var choices []Choice
	for i := len(turns) - 1; i >= 0; i-- { // newest first
		t := turns[i]
		id := fmt.Sprintf("#%d %s", i+1, clipText(strings.Join(strings.Fields(t.Text), " "), 60))
		byID[id] = t
		detail := "conversation"
		if t.Commit != "" {
			detail = "conversation + files"
		}
		choices = append(choices, Choice{Spec: id, Detail: detail})
	}
	m.pick = &picker{title: "go back to before…", all: choices, onPick: func(c Choice) {
		t := byID[c.Spec]
		if t.Commit == "" {
			m.doRewind(t, false)
			return
		}
		m.pick = &picker{title: "restore", all: []Choice{
			{Spec: "conversation and files", Detail: "undo the file changes of this turn and every later one"},
			{Spec: "conversation only", Detail: "keep the files as they are now"},
		}, onPick: func(c Choice) { m.doRewind(t, c.Spec == "conversation and files") }}
	}}
	return nil
}

func (m *model) doRewind(t agent.Turn, files bool) {
	res, err := m.ag.Rewind(t, files)
	if err != nil {
		m.add(kError, err.Error())
		return
	}
	m.meta = m.ag.Sess.Meta
	m.clearMessageUI()
	m.blocks, m.dirty = nil, true
	m.replay()
	msg := "went back to before that message; it is in the input, ready to edit"
	if res != nil {
		msg += fmt.Sprintf(" (files: %d restored, %d kept around your edits, %d left alone)",
			len(res.Restored), len(res.Kept), len(res.Conflicts))
	}
	m.add(kInfo, "⟲ "+msg)
	m.ta.SetValue(t.Text)
}

// deleteSession lists the other sessions of this folder and, after a confirmation, removes the chosen one.
func (m *model) deleteSession() tea.Cmd {
	if m.opt.Sessions == nil || m.opt.Delete == nil {
		m.add(kInfo, "delete is not available here")
		return nil
	}
	list := m.opt.Sessions()
	if len(list) == 0 {
		m.add(kInfo, "no other sessions in this folder (the one you are in cannot be deleted)")
		return nil
	}
	choices := make([]Choice, len(list))
	for i, l := range list {
		choices[i] = Choice{Spec: fmt.Sprint(i + 1), Detail: sessionDetail(l)}
	}
	m.pick = &picker{title: "delete which session?", all: choices, onPick: func(c Choice) {
		var n int
		fmt.Sscan(c.Spec, &n)
		l := list[n-1]
		// Nothing can bring it back, so the safe answer comes first.
		m.pick = &picker{title: "delete “" + clipText(l.Info.Title, 50) + "”? this cannot be undone", all: []Choice{
			{Spec: "keep it", Detail: ""}, {Spec: "delete it", Detail: "its conversation and outputs are removed"}},
			onPick: func(c Choice) {
				if c.Spec != "delete it" {
					return
				}
				if err := m.opt.Delete(l); err != nil {
					m.add(kError, err.Error())
					return
				}
				m.add(kInfo, "deleted: "+clipText(l.Info.Title, 70))
			}}
	}}
	return nil
}

// refocus undoes a blur when input arrives anyway: some terminals, and programs that type into a pane, deliver keys to a
// window they report as unfocused, and the input must keep working then.
func (m *model) refocus() tea.Cmd {
	if m.ta.Focused() {
		return nil
	}
	return m.ta.Focus()
}

// sessionDetail is a session's line in the resume and delete lists: when, which model, and what it was about.
func sessionDetail(l session.Listed) string {
	parts := []string{ago(l.Info.Updated)}
	if l.Info.Model != "" {
		parts = append(parts, l.Info.Model)
	}
	return strings.Join(parts, "  ") + "  " + clipText(l.Info.Title, 70)
}

// checkTrust asks whether project files are waiting for trust, for the footer.
func (m *model) checkTrust() {
	m.untrusted = m.opt.Untrusted != nil && m.opt.Untrusted() != ""
}

// traceCommand is /trace: with no argument it opens the session's trace in the browser; with a level it sets what
// the next task records, for this session only (debug_trace in config.json is the saved default).
func (m *model) traceCommand(args []string, say, fail func(string) tea.Cmd) tea.Cmd {
	if len(args) > 1 {
		return fail("usage: /trace [full|meta|off]")
	}
	if len(args) == 1 {
		level := args[0]
		if level == "on" {
			level = "full"
		}
		if err := m.ag.SetTraceLevel(level); err != nil {
			return fail("/trace " + args[0] + ": " + err.Error())
		}
		switch level {
		case "off":
			return say("Tracing off from the next task. The trace recorded so far stays in the session.")
		case "meta":
			return say("Tracing on from the next task: ids, outcomes, sizes and timings, no content. /trace opens it.")
		}
		return say("Tracing on from the next task, with prompts, commands, outputs and replies (known secrets redacted). /trace opens it.")
	}
	if m.opt.OpenTrace == nil {
		return say("the trace inspector is not available here; run `larik trace` in a terminal")
	}
	u, err := m.opt.OpenTrace(m.ag.Sess.Dir)
	if err != nil {
		return fail("could not start the trace inspector: " + err.Error())
	}
	msg := "Trace inspector (this machine only): " + u
	if lvl := m.ag.TraceLevel(); lvl == "off" {
		msg += "\nThis session is not being traced; /trace full (or meta) records from the next task."
	}
	return say(msg)
}
