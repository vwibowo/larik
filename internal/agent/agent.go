// Package agent is the loop: send the transcript, run the bash calls, append results and the meter line.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"larik/internal/attach"
	"larik/internal/compaction"
	"larik/internal/config"
	"larik/internal/provider"
	"larik/internal/sandbox"
	"larik/internal/session"
	"larik/internal/subagents"
	"larik/internal/telemetry"
	"larik/internal/trace"
)

// Prices are USD per million tokens.
type Prices struct{ In, Cached, Out float64 }

// Events lets a UI watch the loop. Any field may be nil.
type Events struct {
	ToolEvent  func(provider.ToolEvent)
	Stage      func(Stage)
	Timing     func(telemetry.Report)
	Text       func(string)
	ToolStart  func(cmd, description string)
	ToolEnd    func(result string)
	Meter      func(session.Meta) // always emitted, independent of status_line
	Status     func(line string)
	Transcript func(note string)
	Retry      func(attempt int, wait time.Duration, why string)
	Notice     func(text string) // framework news for the person: a compaction, ...
	// Permission asks the person whether a delegated agent may do what it describes (true allows). Nil denies.
	Permission func(ctx context.Context, description string) bool
}

// Snapshotter records the files around a turn so it can be undone.
type Snapshotter interface {
	CheckpointContext(ctx context.Context, label string) (string, error)
	FinishContext(ctx context.Context, commit string) error
}

// Agent runs turns against one provider.
type Agent struct {
	Cfg          config.Config
	Prov         provider.Provider
	Sess         *session.Session
	Prompt       string
	Prices       *Prices
	Ev           Events
	notes        []string
	pending      []string
	pendingNotes []string
	mu           sync.Mutex // guards pending and Prov/Prices, which the UI touches from another goroutine
	tool         provider.Tool
	User         string

	planWorkspace *subagents.Workspace // pinned only during a Plan task
	// Sleep replaces time-based waiting; tests set it to avoid real delays.
	Sleep func(ctx context.Context, d time.Duration) error
	// Snap, when set, checkpoints the files at the start of each Submit and records its end.
	Snap Snapshotter
	// FirstContext is added before the first message of a new session (which MCP servers exist, ...).
	FirstContext string
	// Vision: the model takes images. Without it, an @image reference stays a path in the text.
	Vision bool
	// Confine limits the model's commands (nil: they run with the person's full permissions).
	Confine                              *sandbox.Confinement
	subagentStarted                      int
	forkWorker                           func() (provider.Provider, error) // test seam; production always forks a supported native adapter
	callSeq                              int
	failedCompactSize, failedCompactTurn int
	taskStarted                          time.Time
	taskContext                          context.Context
	// windowLearned: Cfg.ContextWindow came from the delegated agent, not the person or the catalog, so a later
	// report (another model) may replace it.
	windowLearned bool
	gate          chan struct{} // closed once the turn's checkpoint is taken; commands wait for it
	gateWaited    atomic.Bool   // a command waited on gate this turn

	// The session trace (trace.go): the task's writer, what it has recorded, and the last bash state.
	traceW        atomic.Pointer[trace.Writer]
	traceStart    session.Meta
	traceTask     string
	traceSent     int
	traceInstr    string
	traceReply    string
	lastToolState string
}

// New builds an agent with the bash tool.
func New(cfg config.Config, p provider.Provider, s *session.Session, prompt string) *Agent {
	n, d, params := BashSpec("you")
	a := &Agent{Cfg: cfg, Prov: p, Sess: s, Prompt: prompt, tool: provider.Tool{Name: n, Description: d, Parameters: params}}
	a.restoreLearned()
	return a
}

// restoreLearned brings back what a delegated agent reported in an earlier run of the session, so a resumed
// session shows its window before the first new turn, and drops a context figure saved before it was measured per
// call (the turn's summed input: millions of tokens after a few tool-heavy turns). Callers hold a.mu or own a.
func (a *Agent) restoreLearned() {
	if !a.delegating() || a.Sess == nil {
		return
	}
	m := &a.Sess.Meta
	if r, ok := a.Prov.(provider.CallContextReporter); ok && r.ReportsCallContext() && m.ContextMeasure != "last_call" && m.LastContext > 0 {
		m.LastContext, m.ContextSource = 0, ""
	}
	if w := m.ContextWindow; w > 0 && (a.Cfg.ContextWindow == nil || a.windowLearned) {
		a.Cfg.ContextWindow, a.windowLearned = &w, true
	}
}

// delegating reports whether the provider runs its own agent loop and tools (an ACP agent such as agy).
func (a *Agent) delegating() bool {
	d, ok := a.Prov.(provider.Delegating)
	return ok && d.Delegating()
}

// Delegated reports whether the provider runs its own agent loop and tools.
func (a *Agent) Delegated() bool { return a.delegating() }

// ErrDelegated is why some commands do not work with a delegating provider.
var ErrDelegated = errors.New("not available with a delegated agent: it keeps its own history and tools")

// wire hands a delegating provider the session it works for and the person's eyes and hands. It runs at the start
// of every Submit, so a switched provider, a resumed session or a replaced Ev is picked up.
func (a *Agent) wire() {
	if b, ok := a.Prov.(provider.SessionBinder); ok {
		b.BindSession(a.Sess.Dir)
	}
	o, ok := a.Prov.(provider.Observable)
	if !ok {
		return
	}
	a.mu.Lock()
	taskStarted, taskCtx := a.taskStarted, a.taskContext
	a.mu.Unlock()
	emit := func(name string) {
		if a.Ev.Stage != nil {
			a.Ev.Stage(Stage{Name: name, TaskStarted: taskStarted, Started: time.Now(), Trace: taskCtx})
		}
	}
	o.SetObserver(provider.Observer{
		ToolEvent: func(e provider.ToolEvent) {
			if e.At.IsZero() {
				e.At = time.Now()
			}
			if e.State == "running" {
				emit("running_command")
			} else {
				emit("waiting_provider")
			}
			a.traceEvent(nil, "delegated_tool", map[string]any{"id": e.ID, "parent": e.ParentID, "name": e.Name,
				"command": e.Command, "description": e.Description, "state": e.State, "result": e.Result})
			if a.Ev.ToolEvent != nil {
				a.Ev.ToolEvent(e)
			}
		},
		ToolStart: func(cmd, desc string) {
			if a.Ev.ToolEvent == nil {
				emit("running_command")
			}
			if a.Ev.ToolStart != nil {
				a.Ev.ToolStart(cmd, desc)
			}
		},
		ToolEnd: func(res string) {
			if a.Ev.ToolEvent == nil {
				emit("waiting_provider")
			}
			if a.Ev.ToolEnd != nil {
				a.Ev.ToolEnd(res)
			}
		},
		Ask: func(ctx context.Context, desc string) bool {
			emit("awaiting_permission")
			done := telemetry.Start(ctx, "permission")
			allowed := a.Ev.Permission != nil && a.Ev.Permission(ctx, desc)
			done(ctx.Err())
			answer := "denied"
			if allowed {
				answer = "allowed"
			} else if a.Ev.Permission == nil {
				answer = "denied (no one to ask)"
			}
			a.traceEvent(nil, "permission", map[string]any{"description": desc, "answer": answer})
			emit("waiting_provider")
			return allowed
		},
		Notice: a.notice,
	})
}

// Steer queues a user message to be delivered before the next model call.
func (a *Agent) Steer(text string) {
	a.mu.Lock()
	a.pending = append(a.pending, text)
	a.mu.Unlock()
}

// Switch swaps the provider and prices between runs (the UI's /model).
func (a *Agent) Switch(p provider.Provider, prices *Prices, window *int) {
	a.mu.Lock()
	a.Prov, a.Prices, a.Cfg.ContextWindow = p, prices, window
	a.windowLearned = false
	a.Sess.Meta.ContextWindow, a.Sess.Meta.AgentModel = 0, "" // reported for the model before the switch
	a.mu.Unlock()
}

// StatusLine is the meter the model sees after every turn.
func (a *Agent) StatusLine() string {
	m := a.Sess.Meta
	cost := ""
	if m.CostKnown && (a.Prices != nil || m.CostUSD > 0) {
		cost = fmt.Sprintf(" | $%.2f", m.CostUSD)
	}
	win := ""
	if a.Cfg.ContextWindow != nil {
		win = fmt.Sprintf(" / %s", comma(*a.Cfg.ContextWindow))
	}
	return fmt.Sprintf("[harness] turn %d | context %s%s tokens | total in %s (cached %s) out %s%s | %.1f min session elapsed",
		m.Turn, comma(m.LastContext), win, comma(m.InputTokens), comma(m.CachedTokens), comma(m.OutputTokens), cost,
		time.Since(m.T0).Minutes())
}

// Submit appends the user's message and runs turns until the model replies without a tool call.
// It returns the final reply.
func (a *Agent) Submit(ctx context.Context, text string) (reply string, err error) {
	if err = ctx.Err(); err != nil {
		return "", err
	}
	// Claim the task before opening a workspace or invoking callbacks, so an
	// idle-time SetMode cannot race with task preparation or finalization.
	a.mu.Lock()
	if a.taskContext != nil {
		a.mu.Unlock()
		return "", errors.New("an agent task is already running")
	}
	if err = config.ValidateMode(a.Cfg.Mode); err != nil {
		a.mu.Unlock()
		return "", err
	}
	if a.planning() && a.delegating() {
		a.mu.Unlock()
		return "", errors.New("Plan mode is not supported by delegated agents")
	}
	a.taskContext = ctx
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.taskContext = nil; a.mu.Unlock() }()
	if a.planning() {
		w, e := a.openPlanWorkspace()
		if e != nil {
			return "", fmt.Errorf("Plan mode: %w", e)
		}
		a.planWorkspace = w
		defer func() { w.Close(); a.planWorkspace = nil }()
	}
	ctx, taskDone := a.beginTask(ctx, text)
	a.mu.Lock()
	a.taskContext = ctx
	a.mu.Unlock()
	defer func() { a.traceReply = reply; taskDone(err) }()
	a.stage("starting", 0)
	a.wire()
	if a.Sess.Info.Title == "" {
		a.Sess.Info.Title = clip(strings.Join(strings.Fields(text), " "), 80)
	}
	if a.Snap != nil && !a.planning() {
		a.stage("preparing_undo", 0)
		// The checkpoint runs while the model is first called, so it does not hold the model up; the first
		// command waits for it, so it can never run before the files are recorded.
		gate, commit := make(chan struct{}), ""
		budget := a.Cfg.SnapshotTimeoutS
		if budget <= 0 {
			budget = 30
		}
		checkpointCtx, stopCheckpoint := context.WithTimeout(ctx, time.Duration(budget)*time.Second)
		var cerr error
		a.gate = gate
		a.gateWaited.Store(false)
		go func() {
			done := telemetry.Start(checkpointCtx, "snapshot_prepare")
			commit, cerr = a.Snap.CheckpointContext(checkpointCtx, text)
			done(cerr)
			close(gate)
		}()
		defer func() {
			// The turn ended before the checkpoint did (the model answered without a command): stopping it
			// here is deliberate, not a failure, so it is not reported unless a command waited for it.
			stoppedHere := false
			select {
			case <-gate:
			default:
				stoppedHere = checkpointCtx.Err() == nil
			}
			stopCheckpoint()
			a.stage("finalizing_undo", 0)
			<-gate
			if cerr != nil {
				if stoppedHere && !a.gateWaited.Load() {
					return
				}
				a.notice("undo is not available for this turn: " + cerr.Error())
				return
			}
			// Also after an interrupt or an error: the turn's edits are still the turn's.
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(budget)*time.Second)
			defer cancel()
			if err := a.timed(cleanupCtx, "snapshot_finish", func() error { return a.Snap.FinishContext(cleanupCtx, commit) }); err != nil {
				a.notice("undo may not restore this turn: its end could not be recorded: " + err.Error())
			}
		}()
	}
	return a.submit(ctx, text)
}

// Note queues a framework note, delivered to the model before its next call.
func (a *Agent) Note(text string) {
	a.mu.Lock()
	a.pendingNotes = append(a.pendingNotes, text)
	a.mu.Unlock()
}

// Rebind points the agent at another session (the UI's /resume).
func (a *Agent) Rebind(s *session.Session, prompt string, snap Snapshotter) {
	a.mu.Lock()
	a.Sess, a.Prompt, a.Snap, a.pending, a.pendingNotes, a.notes = s, prompt, snap, nil, nil, nil
	a.traceSent, a.traceInstr = 0, ""
	a.failedCompactSize, a.failedCompactTurn = 0, 0
	if a.windowLearned { // the previous session's agent-reported window is not this session's
		a.Cfg.ContextWindow, a.windowLearned = nil, false
	}
	a.restoreLearned()
	a.mu.Unlock()
}

func (a *Agent) submit(ctx context.Context, text string) (string, error) {
	if len(a.Sess.Items) == 0 && a.FirstContext != "" {
		a.Sess.Items = append(a.Sess.Items, a.Prov.User(a.FirstContext))
		a.Sess.Info.ContextSum = sum(a.FirstContext)
	}
	a.Sess.Items = append(a.Sess.Items, a.userItem(text))
	start := a.Sess.Meta.Turn
	empty, compacted := 0, false
	for {
		if a.Cfg.MaxTurns > 0 && a.Sess.Meta.Turn-start >= a.Cfg.MaxTurns {
			return "", fmt.Errorf("max_turns=%d reached", a.Cfg.MaxTurns)
		}
		if mc := a.Cfg.MaxCostUSD; mc != nil && a.Sess.Meta.CostUSD >= *mc {
			return "", fmt.Errorf("max_cost_usd=%g reached", *mc)
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !a.delegating() { // a delegated agent keeps its own history: an edited transcript.json would not reach it
			if ok, note := a.checkEdits(ctx); note != "" {
				a.notes = append(a.notes, note)
				a.traceEvent(ctx, "transcript", map[string]any{"adopted": ok, "note": note})
			}
		}
		a.mu.Lock()
		pending := a.pending
		a.pending = nil
		a.notes = append(a.notes, a.pendingNotes...)
		a.pendingNotes = nil
		a.mu.Unlock()
		for _, p := range pending {
			a.Sess.Items = append(a.Sess.Items, a.userItem(p))
		}
		a.flushNotes()
		a.Sess.Meta.Turn++
		if !compacted && !a.delegating() && a.overThreshold() {
			if _, err := a.compact(ctx, "threshold"); err != nil && ctx.Err() != nil {
				return "", err
			} // a failed compaction is told and the call goes on with the context as it is
		}
		ctx = telemetry.Scope(ctx, a.Sess.Meta.Turn, 0)
		req := provider.Request{Instructions: a.instructions(), Items: a.Sess.Items, Tools: a.tools(),
			SessionID: a.Sess.Meta.SessionID}
		if a.delegating() {
			req.Tools = nil
			// The agent edits files on its own: the undo checkpoint must exist before it starts.
			if err := a.waitSnapshot(ctx); err != nil {
				return "", err
			}
		}
		onText := a.Ev.Text
		if !a.Cfg.Stream {
			onText = nil
		}
		resp, err := a.call(ctx, req, onText)
		if err == nil && !a.Cfg.Stream && a.Ev.Text != nil && resp.Reply != "" {
			a.Ev.Text(resp.Reply)
		}
		if err != nil {
			var pe *provider.Error
			// A 400 after a model edit means the edit was invalid: restore the last accepted transcript.
			if errors.As(err, &pe) && pe.Status == 400 && a.Sess.EditPending && !IsContextFull(err) &&
				a.Sess.RestoreGood() == nil {
				a.Sess.Meta.LastContext = compaction.Estimate(a.Sess.Items)
				a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = "estimated", a.Sess.Meta.Turn
				a.traceSent = 0
				a.traceEvent(ctx, "transcript", map[string]any{"restored": true, "note": "the API rejected the edited transcript (HTTP 400); restored transcript.last_good.json", "body": clip(pe.Body, 4000)})
				a.notes = append(a.notes, "[harness] the API rejected your edited transcript; the last accepted one "+
					"was restored. Error: "+clip(pe.Body, 1500))
				continue
			}
			if IsContextFull(err) && !compacted && !a.delegating() {
				// Last resort: summarize the older context once and try again.
				compacted = true
				if ok, cerr := a.compact(ctx, "overflow"); ok {
					continue
				} else if cerr != nil && ctx.Err() != nil {
					return "", cerr
				}
			}
			if IsContextFull(err) {
				return "", fmt.Errorf("%w (last request: %s tokens)", ErrContextFull, comma(a.Sess.Meta.LastContext))
			}
			return "", &explainedError{message: a.FailureText(err), cause: err}
		}
		if resp.Refusal != "" && len(resp.Calls) == 0 {
			a.Sess.Items = append(a.Sess.Items, resp.Items...)
			_ = a.timed(ctx, "transcript_save", a.Sess.Save)
			return "", fmt.Errorf("the model refused: %s", resp.Refusal)
		}
		if len(resp.Calls) == 0 && strings.TrimSpace(resp.Reply) == "" && !resp.Incomplete {
			// A completed request can contain no answer. Retry without adding empty turns to the context.
			if empty++; empty >= 3 {
				return "", errors.New("the model returned no text or tool calls in 3 consecutive responses")
			}
			a.account(resp.Usage)
			if err := a.sleep(ctx, 200*time.Millisecond); err != nil {
				return "", err
			}
			continue
		}
		empty = 0
		a.Sess.EditPending = false // the API accepted what we sent
		compacted = false
		a.account(resp.Usage)
		a.Sess.Items = append(a.Sess.Items, resp.Items...)
		for k, c := range resp.Calls {
			// Every call needs a result even when interrupted, or the API rejects the next request.
			result := "[not run: the turn was interrupted]"
			if ctx.Err() == nil {
				span, started := a.traceToolStart(ctx, k+1, c), time.Now()
				result = a.runCall(withTraceParent(ctx, span), k+1, c)
				if ctx.Err() != nil {
					result = "[interrupted]"
					a.lastToolState = "interrupted"
				}
				a.traceToolEnd(ctx, span, k+1, c, started, result)
			}
			a.Sess.Items = append(a.Sess.Items, a.Prov.ToolResult(c.ID, result))
		}
		if err := ctx.Err(); err != nil {
			_ = a.timed(ctx, "transcript_save", a.Sess.Save)
			return "", err
		}
		if !a.delegating() {
			if ok, note := a.checkEdits(ctx); ok { // edited through bash during this turn
				a.notes = append(a.notes, note)
				a.traceEvent(ctx, "transcript", map[string]any{"adopted": true, "note": note})
			}
		}
		a.flushNotes()
		a.learnWindow()
		a.learnAgent()
		if a.Cfg.StatusLine {
			if !a.delegating() { // the meter line is for the model; a delegated agent has no use for it
				a.Sess.Items = append(a.Sess.Items, a.Prov.User(a.StatusLine()))
			}
			if a.Ev.Status != nil {
				a.Ev.Status(a.StatusLine())
			}
		}
		if a.Ev.Meter != nil {
			a.Ev.Meter(a.Sess.Meta)
		}
		a.stage("saving", 0)
		if err := a.timed(ctx, "transcript_save", a.Sess.Save); err != nil {
			return "", err
		}
		if err := a.timed(ctx, "recovery_copy", a.Sess.MarkGood); err != nil {
			a.notice("could not record the recovery copy of the transcript: " + err.Error())
		}
		if len(resp.Calls) == 0 && !resp.Incomplete {
			a.mu.Lock()
			queued := len(a.pending)
			a.mu.Unlock()
			if queued == 0 { // a message typed during the last call starts the next one instead of being lost
				return resp.Reply, nil
			}
		}
	}
}

func (a *Agent) runCall(ctx context.Context, k int, c provider.Call) string {
	if a.planning() {
		if c.ID == "" {
			c.ID = fmt.Sprintf("plan-%d-%d", a.Sess.Meta.Turn, k)
		}
		return a.runPlanCall(ctx, c)
	}
	if c.Name == "subagents" {
		return a.runSubagents(ctx, k, c)
	}
	if c.Name != "bash" {
		return "unknown tool " + c.Name
	}
	var args struct {
		Command     string   `json:"command"`
		TimeoutS    *float64 `json:"timeout_s"`
		Description string   `json:"description"`
	}
	if err := json.Unmarshal([]byte(c.Arguments), &args); err != nil {
		return fmt.Sprintf("bash: arguments are not valid JSON (%v)", err)
	}
	timeout := a.Cfg.BashTimeoutS
	if args.TimeoutS != nil {
		timeout = int(*args.TimeoutS)
	}
	if timeout < 1 || timeout > 86400 {
		return fmt.Sprintf("bash: timeout_s must be between 1 and 86400 seconds, got %d; the command was not run", timeout)
	}
	if err := a.waitSnapshot(ctx); err != nil {
		return "[interrupted]"
	}
	toolID := c.ID
	if toolID == "" {
		toolID = fmt.Sprintf("bash-%d-%d", a.Sess.Meta.Turn, k)
	}
	a.toolEvent(provider.ToolEvent{ID: toolID, Name: "bash", Command: args.Command, Description: args.Description, State: "running"})
	if a.Ev.ToolStart != nil {
		a.Ev.ToolStart(args.Command, args.Description)
	}
	a.stage("running_command", 0)
	toolDone := telemetry.Start(ctx, "tool")
	a.Sess.Meta.BashCalls++
	state := "failed"
	out, err := runBash(ctx, a.Confine, a.Sess.Dir, args.Command, a.Cfg.Workdir, a.Sess.OutPath(k), time.Duration(timeout)*time.Second,
		a.Cfg.ToolOutputMaxChars, a.tr().Env(traceParent(ctx)), func(s string) { state = s })
	if ctx.Err() != nil {
		state = "interrupted"
	}
	if err != nil {
		out = fmt.Sprintf("bash: the tool call failed (%v)", err)
	}
	a.toolEvent(provider.ToolEvent{ID: toolID, State: state, Result: out})
	a.lastToolState = state
	toolDone(err)
	a.stage("waiting_provider", 0)
	if a.Ev.ToolEnd != nil {
		a.Ev.ToolEnd(out)
	}
	return out
}

// learnWindow takes the context size a delegated agent reports, when the config does not set one. A size learned
// earlier follows later reports: the agent may have changed model.
func (a *Agent) learnWindow() {
	w, ok := a.Prov.(interface{ ContextWindow() int })
	if !ok {
		return
	}
	n := w.ContextWindow()
	if n <= 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Cfg.ContextWindow == nil || (a.windowLearned && *a.Cfg.ContextWindow != n) {
		a.Cfg.ContextWindow = &n
		a.windowLearned = true
	}
}

// learnAgent records what a delegated agent reported this turn in the session, for a later resume.
func (a *Agent) learnAgent() {
	if !a.delegating() {
		return
	}
	if w, ok := a.Prov.(interface{ ContextWindow() int }); ok && w.ContextWindow() > 0 {
		a.Sess.Meta.ContextWindow = w.ContextWindow()
	}
	if m := provider.ReportedModel(a.Prov); m != "" {
		a.Sess.Meta.AgentModel = m
	}
}

func (a *Agent) account(u provider.Usage) {
	m := &a.Sess.Meta
	m.InputTokens += u.Input
	m.CachedTokens += u.Cached
	m.OutputTokens += u.Output
	m.LastContext = u.Input
	if u.Context > 0 { // a delegated turn's Input sums several calls; Context is the last one's prompt
		m.LastContext, m.ContextMeasure = u.Context, "last_call"
	}
	m.ContextSource, m.ContextTurn = "reported", m.Turn
	if m.LastContext <= 0 {
		m.ContextSource = ""
	} // absent usage is not a measured zero-sized context
	if u.CostIncomplete {
		m.CostKnown = false
	}
	source := ""
	if u.CostUSD > 0 {
		source = "reported"
	} else if a.Prices != nil {
		source = "estimated"
	}
	if source != "" {
		if m.CostSource == "" && m.CostUSD == 0 {
			m.CostSource = source
		} else if m.CostSource != source {
			m.CostSource = "mixed"
		}
	} else if u.Input > 0 || u.Output > 0 {
		m.CostKnown = false
	}
	switch {
	case u.CostUSD > 0:
		m.CostUSD += u.CostUSD
	case a.Prices != nil:
		m.CostUSD += (float64(u.Input-u.Cached)*a.Prices.In + float64(u.Cached)*a.Prices.Cached +
			float64(u.Output)*a.Prices.Out) / 1e6
	}
}

func (a *Agent) flushNotes() {
	for _, n := range a.notes {
		a.Sess.Items = append(a.Sess.Items, a.Prov.User(n))
	}
	a.notes = nil
}

func comma(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (a *Agent) notice(text string) {
	a.traceEvent(nil, "notice", map[string]any{"text": text})
	if a.Ev.Notice != nil {
		a.Ev.Notice(text)
	}
}

// overThreshold is the opt-in check: compaction at a size, not only at overflow.
func (a *Agent) overThreshold() bool {
	if !a.Cfg.Compaction.Enabled {
		return false
	}
	limit, ok := a.Cfg.Compaction.Threshold(a.Cfg.ContextWindow)
	return ok && max(a.Sess.Meta.LastContext, compaction.Estimate(a.Sess.Items)) > limit
}

// compact replaces the older part of the transcript with a summary the model writes. It reports whether it did.
// On failure the transcript is left exactly as it was and the person is told why.
func (a *Agent) compact(ctx context.Context, reason string) (changed bool, err error) {
	ctx = context.WithValue(ctx, callPurposeKey{}, "compaction")
	size := compaction.Estimate(a.Sess.Items)
	if reason == "threshold" && a.failedCompactSize > 0 && a.Sess.Meta.Turn-a.failedCompactTurn < 3 && size < a.failedCompactSize+max(4096, a.failedCompactSize/10) {
		return false, nil
	}
	a.stage("compacting", 0)
	done := telemetry.Start(ctx, "compaction")
	span, started := "", time.Now()
	if w := a.tr(); w != nil {
		span = w.NewSpan()
		w.Emit(scoped(ctx, trace.Event{Type: "compaction_start", Span: span, Data: map[string]any{"reason": reason, "tokens_before": size, "items_before": len(a.Sess.Items)}}))
	}
	defer func() {
		if w := a.tr(); w != nil {
			d := map[string]any{"reason": reason, "changed": changed, "tokens_after": compaction.Estimate(a.Sess.Items), "items_after": len(a.Sess.Items)}
			if err != nil {
				d["error"] = a.failureOf(err)
			}
			w.Emit(scoped(ctx, trace.Event{Type: "compaction_end", Span: span, DurMS: ms(time.Since(started)), Outcome: outcomeOf(err), Data: d}))
		}
		if changed {
			a.traceSent = 0 // the next request is all new
		}
		done(err)
		if err != nil && reason == "threshold" {
			a.failedCompactSize = size
			a.failedCompactTurn = a.Sess.Meta.Turn
		} else if changed {
			a.failedCompactSize = 0
		}
	}()
	set := a.Cfg.Compaction.Fill()
	plan := compaction.Prepare(a.Prov, a.Sess.Items, set.KeepRecentTokens)
	if plan == nil {
		// Nowhere to cut (one message and one huge result, say): what can still be done is to cut down the
		// oversized texts themselves.
		return a.shrink(ctx, reason), nil
	}
	budget := 400_000 // characters; with a known window, what fits after the reply and the instructions
	if w := a.Cfg.ContextWindow; w != nil && *w > 0 {
		budget = max(20_000, (*w-set.ReserveTokens-4000)*3)
	}
	before := compaction.Estimate(a.Sess.Items)
	a.notice(fmt.Sprintf("compacting context (%s): about %s tokens…", reason, comma(before)))
	ctxTokens, meta := a.Sess.Meta.LastContext, a.Sess.Meta
	resp, err := a.call(ctx, compaction.Request(a.Prov, plan, budget), nil) // the summary is not shown as it streams
	if err == nil {
		a.account(resp.Usage) // billed like any call
		if len(resp.Calls) > 0 || strings.TrimSpace(resp.Reply) == "" || resp.Refusal != "" || resp.Incomplete {
			err = errors.New("the summary was empty, cut off, refused or contained tool calls")
		}
	}
	a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = meta.ContextSource, meta.ContextTurn
	a.Sess.Meta.LastContext = ctxTokens // the summary call's size is not the conversation's
	if err != nil {
		a.Sess.Meta.Turn = meta.Turn
		a.notice("compaction failed: " + a.failureOf(err) + ". The context is unchanged.")
		return false, err
	}
	archive := filepath.Join(a.Sess.Dir, "outputs", fmt.Sprintf("compaction-%04d.json", a.Sess.Meta.Turn))
	if b, merr := json.Marshal(map[string]any{"items": a.Sess.Items}); merr == nil {
		_ = os.WriteFile(archive, b, 0o600)
	} else {
		archive = ""
	}
	repl := compaction.Replacement(a.Prov, plan, resp.Reply, archive)
	if after := compaction.Estimate(repl); after >= before {
		a.notice("compaction failed: the summary would not make the context smaller. The context is unchanged.")
		return false, errors.New("the summary would not reduce the context")
	}
	// The part kept as it was can itself be too big for the window; then the summary alone would not help.
	if w := a.Cfg.ContextWindow; w != nil && *w > 0 && compaction.Estimate(repl) > *w-set.ReserveTokens {
		if cut, n := a.shrinkItems(repl, *w); n > 0 {
			repl = cut
		}
	}
	a.Sess.Items = repl
	a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = "estimated", a.Sess.Meta.Turn
	a.Sess.Meta.LastContext = compaction.Estimate(repl) // until the next request reports the real size
	if err := a.timed(ctx, "transcript_save", a.Sess.Save); err != nil {
		return false, err
	}
	a.notice(fmt.Sprintf("context compacted: about %s → %s tokens", comma(before), comma(a.Sess.Meta.LastContext)))
	return true, nil
}

func (a *Agent) failureOf(err error) string {
	var pe *provider.Error
	if errors.As(err, &pe) {
		return a.FailureText(err)
	}
	return err.Error()
}

// userItem makes the transcript item for a message from the person, attaching the images it refers to.
func (a *Agent) userItem(text string) provider.Item {
	imgs, problems := attach.Find(text, a.Cfg.Workdir)
	say := func(t string) {
		if a.Ev.Notice != nil {
			a.Ev.Notice(t)
		}
	}
	for _, p := range problems {
		say("not attached: " + p)
	}
	if len(imgs) == 0 {
		return a.Prov.User(text)
	}
	iu, ok := a.Prov.(provider.ImageUser)
	if !ok || !a.Vision {
		say("this model does not take images; the path is sent as text and it can look at the file with bash")
		return a.Prov.User(text)
	}
	names := make([]string, len(imgs))
	for i, im := range imgs {
		names[i] = fmt.Sprintf("%s (%d KB)", im.Name, (len(im.Data)+1023)/1024)
	}
	say("attached " + strings.Join(names, ", "))
	return iu.UserImages(text, imgs)
}

// shrink cuts oversized texts out of the transcript when there is no point to summarize at. It reports whether it
// changed anything; the person is told either way.
func (a *Agent) shrink(ctx context.Context, reason string) bool {
	w := 0
	if a.Cfg.ContextWindow != nil {
		w = *a.Cfg.ContextWindow
	}
	before := compaction.Estimate(a.Sess.Items)
	items, n := a.shrinkItems(a.Sess.Items, w)
	if n == 0 {
		a.notice("compaction is not possible: there is nothing to cut at and no single text is oversized.")
		return false
	}
	a.Sess.Items = items
	a.Sess.Meta.LastContext = compaction.Estimate(items)
	a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = "estimated", a.Sess.Meta.Turn
	if err := a.timed(ctx, "transcript_save", a.Sess.Save); err != nil {
		return false
	}
	a.notice(fmt.Sprintf("context shortened (%s): %d oversized text(s) cut, about %s → %s tokens; the full texts are in outputs/",
		reason, n, comma(before), comma(a.Sess.Meta.LastContext)))
	return true
}

// shrinkItems cuts texts longer than a quarter of the window, or, if none is, longer than a sixteenth. The full text
// of each goes to outputs/, where the model can read it with bash.
func (a *Agent) shrinkItems(items []provider.Item, window int) ([]provider.Item, int) {
	limit := 200_000 // characters, when the window is not known
	if window > 0 {
		limit = window // a window of N tokens is about 4N characters: this is a quarter of it
	}
	k := 0
	save := func(full string) string {
		k++
		p := filepath.Join(a.Sess.Dir, "outputs", fmt.Sprintf("cut-%04d-%d.txt", a.Sess.Meta.Turn, k))
		if os.WriteFile(p, []byte(full), 0o600) != nil {
			return ""
		}
		return p
	}
	for _, lim := range []int{limit, max(4000, limit/4)} {
		if out, n := compaction.Shrink(items, lim, save); n > 0 {
			return out, n
		}
	}
	return items, 0
}

func (a *Agent) toolEvent(e provider.ToolEvent) {
	if a.Ev.ToolEvent != nil {
		e.At = time.Now()
		a.Ev.ToolEvent(e)
	}
}
