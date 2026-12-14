// Package agent runs the model ↔ tool loop. It knows nothing about the UI:
// front ends consume the Event stream returned by Run.
package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"larik/internal/checkpoint"
	"larik/internal/hooks"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/session"
	"larik/internal/skills"
	"larik/internal/textutil"
	"larik/internal/tools"
	"larik/internal/trace"
)

// compactThreshold is the fraction of the context window that triggers
// automatic compaction before the next request.
const compactThreshold = 0.85

// Limits on how long a summary may be. 32k leaves room for a detailed
// summary of a long conversation; the window share keeps a model with a
// small context from being asked for a summary that wouldn't fit in the
// context it is meant to free, and the floor keeps that share from
// shrinking the allowance below any useful summary.
const (
	compactMaxOutput   = 8_000
	compactWindowShare = 0.25
	compactMinOutput   = 1_000
)

type Options struct {
	RuntimeMeter bool
	Executor     ToolExecutor
	TaskControl  tools.Tool
	Provider     llm.Provider
	Runtime      llm.AgentRuntime
	Model        string
	Effort       llm.Effort
	System       string
	Cwd          string
	MaxTurns     int
	Tools        *tools.Registry
	Perms        *permission.Checker
	Session      Transcript              // optional
	Checkpoints  *checkpoint.Store       // optional
	WillWrite    func()                  // optional; see tools.Env
	NewTurn      func()                  // optional; told of each prompt of the main agent
	OnAllowRule  func(rule string) error // persists "always allow" answers
	// RawOutputDir optionally supplies storage for agents without a transcript.
	RawOutputDir string

	// Subagents inherit credential policy, including personal passthrough.
	SecretPaths []string
	SecretEnv   []string
	SanitizeEnv func([]string) []string

	// SamplingFor, if set, gives the decoding parameters for a provider
	// and model. It is consulted per request, so a model change and a
	// subagent on another model each get their own. Nil sends none.
	SamplingFor func(provider, model string) *llm.Sampling

	// LoadTools, if set, supplies the tool set at the start of each fresh
	// context (first prompt, and after Clear). The set then stays fixed so
	// the prompt prefix, and provider caches, remain stable. notify reports
	// progress or problems (e.g. an MCP server failing).
	LoadTools func(ctx context.Context, notify func(string)) *tools.Registry

	// Hooks runs user lifecycle hooks; nil disables them.
	Hooks *hooks.Runner

	// Skills expands "/skill-name args" prompts; nil disables that.
	Skills *skills.Set
	// MCP, if set, reads MCP resources for @server:uri mentions and runs
	// /mcp__server__prompt commands.
	MCP MCPContent

	// LSP feeds language-server diagnostics back after edits; nil disables.
	LSP LanguageServices

	// Subagent is the agent type when this agent runs as a subagent; it
	// switches off session-level hooks and uses SubagentStop.
	Subagent string

	// Observer, if set, is told every event this agent emits (see Observer).
	Observer Observer

	// Unattended marks a run nobody is watching (print mode, the server),
	// where a root agent that repeats itself is stopped rather than left
	// to run until MaxTurns or the budget ends it.
	Unattended bool

	// NoAutoCompact turns off summarizing the conversation when the
	// context is nearly full; /compact still works.
	NoAutoCompact bool
	TokenSaver    bool

	// ProgressUpdates asks a silent model for a one-line status now and
	// then (progress.go). It applies only to a root agent someone is
	// watching: never to subagents or unattended runs.
	ProgressUpdates bool
	// Clock, if set, replaces time.Now for progress reminders (tests).
	Clock func() time.Time

	// Language, if set, is what the model replies in. It becomes part of
	// the system prompt.
	Language string

	// CompactWith, if set, picks the model that summarizes the
	// conversation; a nil provider means the agent's own model.
	CompactWith func() (llm.Provider, string)

	// Budget, if set, returns the session's spending cap in USD (0 for
	// none) and the fraction of it at which to warn. Subagents are held
	// to their parent's budget and total.
	Budget func() (capUSD, warnAt float64)
	// TokenBudget, if set, returns the session's cap on processed tokens
	// (0 for none) and the fraction of it at which to warn.
	TokenBudget func() (capTokens int64, warnAt float64)

	// BuildSystem, if set, rebuilds System (without the language line) at
	// each fresh context, so edits to instruction files and new skills
	// apply after Clear. The prompt stays fixed within a context.
	BuildSystem func() string

	// Trace records requests, responses and tool calls in debug mode;
	// nil records nothing. SetTrace changes it.
	Trace *trace.Tracer
}

type Agent struct {
	turnCancel context.CancelFunc
	started    time.Time

	pendingContext   []llm.Message
	editable         contextSnapshot
	compactRequested atomic.Bool
	opts             Options
	env              *tools.Env
	tokenSaver       *atomic.Bool
	// trace mirrors opts.Trace, and savePending says saveErr is waiting to
	// be reported: both are read for every streamed event, without mu.
	trace       atomic.Pointer[trace.Tracer]
	savePending atomic.Bool
	// cacheKey names this conversation to providers that route prompt
	// caching by key (see llm.Request.CacheKey).
	cacheKey string

	mu                     sync.Mutex
	messages               []llm.Message
	usage                  llm.Usage
	cost                   float64
	lastContext            int
	compactions            int
	compactionMeasurements int
	compactionSavedTokens  int
	notes                  []string // prepended to the next user message
	planNoted              bool     // the model was last told plan mode is on
	// saveErr is the first failure to write the session transcript, and
	// saveReported whether the user has been told about it.
	saveErr      error
	saveReported bool
	pending      []llm.Block // attached to the next user message, e.g. "!" output
	toolsLoaded  bool
	// prefixEst is the estimated size of the part of a request that stays
	// the same within a context (see estimate.go), kept with the inputs it
	// was computed from so it is recomputed only when they change.
	prefixEst    int
	msgEst       messageEstimate
	prefixEstFor struct {
		system string
		tools  *tools.Registry
	}

	sessionStarted bool
	startSource    string // SessionStart source: startup, resume, clear
	halted         bool   // a hook returned continue:false
	haltReason     string

	bg *background // lazily created; see background.go

	parent *Agent // set for subagents; spend counts against its budget
	origin Origin // what an Observer is told about this agent
	// owner identifies a subagent to tools that keep per-agent state (the
	// browser's tabs); "" for the main agent.
	owner string
	// undoUnit owns this subagent's edits independently of foreground turns.
	undoUnit       *checkpoint.Unit
	budgetWarned   bool
	tokensWarned   bool
	byModel        map[string]llm.Usage // spend per model, subagents included
	delegated      llm.Usage
	delegatedCost  float64
	delegatedTasks int
	codeState      map[string]json.RawMessage // run_code store/load values
	codeStateMu    sync.Mutex                 // serializes commits to codeState

	// baseSystem is opts.System without the language line. In a nonempty
	// context, a language change waits in nextLang for the next fresh context,
	// so the prompt prefix and provider caches stay stable meanwhile.
	baseSystem string
	nextLang   *string

	// Runtime facts from providers that can report them (see probe.go).
	windows map[string]int  // model -> context window actually in use
	probed  map[string]bool // model -> tool support already checked
	warned  map[string]bool // model -> truncation warning already shown
	// resolved is the catalog window for the concrete model a whole-turn
	// runtime reported for the selected name (an alias like "sonnet" is
	// not a catalog key). Kept apart from windows, which holds what a
	// provider measured, and dropped whenever the model changes.
	resolved struct {
		model  string
		window int
	}
}

func New(opts Options) *Agent {
	if opts.Cwd == "" {
		opts.Cwd, _ = os.Getwd()
	}
	if opts.Perms == nil {
		root := GitRoot(opts.Cwd)
		if root == "" {
			root = opts.Cwd
		}
		opts.Perms = permission.NewChecker(permission.ModeBuild, permission.Rules{}, root)
	}
	if opts.Session != nil && opts.Session.FilePath() == "" {
		opts.Session = nil
	}
	if opts.MaxTurns == 0 {
		opts.MaxTurns = 200
	}
	a := &Agent{started: time.Now(), opts: opts, env: tools.NewEnv(opts.Cwd), startSource: "startup", baseSystem: opts.System}
	a.tokenSaver = &atomic.Bool{}
	a.tokenSaver.Store(opts.TokenSaver)
	a.trace.Store(opts.Trace)
	a.cacheKey = conversationKey(opts.Session)
	a.env.TokenSaver = a.tokenSaver
	if opts.Tools != nil {
		_, raw := opts.Tools.Get(tools.AddonRawOutput)
		a.env.DisableRawOutputTool = false
		a.env.KeepTruncatedBashOutput = true
		_ = raw
	}
	a.env.AcceptsDocument = func(mediaType string) bool { return llm.AcceptsDocuments(a.Provider(), mediaType) }
	a.env.RawOutputDir = opts.RawOutputDir
	if opts.Session != nil {
		scratch := opts.Session.FilePath() + ".scratch"
		if err := os.MkdirAll(scratch, 0700); err != nil {
			a.saveFailed(err)
		} else if opts.Perms != nil {
			opts.Perms.SetScratchPath(scratch)
			opts.Perms.SetContextPath(opts.Session.FilePath() + ".context.json")
		}
		a.env.RawOutputDir = session.RawDir(opts.Session.FilePath())
	}
	a.composeSystemLocked()
	if opts.Checkpoints != nil {
		a.env.BeforeWrite = opts.Checkpoints.Capture
		a.env.RecordOriginal = opts.Checkpoints.Record
	}
	a.env.WillWrite = opts.WillWrite
	a.env.SecretPaths = append([]string(nil), opts.SecretPaths...)
	a.env.SecretEnv = append([]string(nil), opts.SecretEnv...)
	a.env.SanitizeEnv = opts.SanitizeEnv
	a.env.NoReadDedup.Store(opts.Runtime != nil)
	if opts.Executor == nil {
		a.opts.Executor = localExecutor{}
	}
	if opts.LSP != nil && opts.LSP.Enabled() {
		a.env.Diagnostics = opts.LSP.Diagnostics
		a.env.Touch = opts.LSP.Touch
	}
	return a
}

// Restore loads a resumed session's state.
func (a *Agent) Restore(st *session.State) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.messages = st.Messages
	a.env.ForgetShown()
	a.usage = st.Usage
	a.cost = st.Cost
	a.byModel = maps.Clone(st.ByModel)
	a.delegated, a.delegatedCost, a.delegatedTasks = st.Delegated, st.DelegatedCost, st.DelegatedTasks
	a.compactions, a.compactionMeasurements, a.compactionSavedTokens = st.Compactions, st.CompactionMeasurements, st.CompactionSavedTokens
	a.codeState = cloneCodeState(st.CodeState)
	a.startSource = "resume"
}

// Model and Provider can change (SetModel) while other goroutines read
// them, e.g. the server answering a status request mid-turn.
func (a *Agent) Model() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.Model
}

func (a *Agent) Provider() llm.Provider {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.Provider
}

func (a *Agent) ProviderName() string { return a.Provider().Name() }

func (a *Agent) Cwd() string                { return a.opts.Cwd }
func (a *Agent) Perms() *permission.Checker { return a.opts.Perms }
func (a *Agent) SessionPath() string {
	if a.opts.Session == nil {
		return ""
	}
	return a.opts.Session.FilePath()
}
func (a *Agent) SessionID() string {
	if a.opts.Session == nil {
		return ""
	}
	return a.opts.Session.SessionID()
}

// SetTokenSaver applies a settings change to subsequent tool calls, including children.
func (a *Agent) SetTokenSaver(on bool) { a.tokenSaver.Store(on) }

func (a *Agent) TokenSaverOn() bool { return a.tokenSaver.Load() }

// SetModel switches provider/model for subsequent turns. Provider-bound
// blocks (thinking, reasoning items) are filtered out automatically.
func (a *Agent) SetModel(p llm.Provider, model string, runtime ...llm.AgentRuntime) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.opts.Model != model {
		a.resolved.model, a.resolved.window = "", 0
	}
	a.opts.Provider, a.opts.Model = p, model
	a.opts.Runtime = nil
	if len(runtime) > 0 {
		a.opts.Runtime = runtime[0]
	}
	// A runtime compacts its own context, unseen: reads can't be known
	// to still be in it.
	a.env.NoReadDedup.Store(a.opts.Runtime != nil)
}

func (a *Agent) SetEffort(e llm.Effort) {
	a.mu.Lock()
	a.opts.Effort = e
	a.mu.Unlock()
}

// SetAutoCompact turns auto-compaction on or off.
func (a *Agent) SetAutoCompact(on bool) {
	a.mu.Lock()
	a.opts.NoAutoCompact = !on
	a.mu.Unlock()
}

// SetProgressUpdates turns progress reminders on or off from the next turn.
func (a *Agent) SetProgressUpdates(on bool) {
	a.mu.Lock()
	a.opts.ProgressUpdates = on
	a.mu.Unlock()
}

// SetLanguage sets the reply language immediately when the context is empty.
// Otherwise it takes effect after Clear so the prompt prefix stays stable.
func (a *Agent) SetLanguage(lang string) {
	a.mu.Lock()
	if len(a.messages) == 0 {
		a.opts.Language = lang
		a.nextLang = nil
		a.composeSystemLocked()
	} else {
		a.nextLang = &lang
	}
	a.mu.Unlock()
}

// HasContext reports whether the agent has conversation messages that would
// be discarded by Clear.
func (a *Agent) HasContext() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.messages) > 0
}

func (a *Agent) Effort() llm.Effort {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.Effort
}

// Stats reports session totals for the status bar.
func (a *Agent) Stats() UsageInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	return UsageInfo{Total: a.usage, CostUSD: a.cost, ContextTokens: a.lastContext, ContextWindow: a.windowLocked(), Delegated: a.delegated, DelegatedCostUSD: a.delegatedCost, DelegatedTasks: a.delegatedTasks, Compactions: a.compactions, CompactionMeasurements: a.compactionMeasurements, CompactionSavedTokens: a.compactionSavedTokens}
}

// Clear drops the conversation context (the session file keeps history)
// and rebuilds the system prompt for the fresh context.
func (a *Agent) Clear() {
	var base string
	if a.opts.BuildSystem != nil {
		base = a.opts.BuildSystem() // reads files; done outside the lock
	}
	a.mu.Lock()
	a.messages, a.lastContext, a.toolsLoaded = nil, 0, false
	a.env.ForgetShown()
	a.sessionStarted, a.startSource = false, "clear"
	if a.opts.BuildSystem != nil {
		a.baseSystem = base
	}
	if a.nextLang != nil {
		a.opts.Language, a.nextLang = *a.nextLang, nil
	}
	a.composeSystemLocked()
	a.mu.Unlock()
}

// composeSystemLocked builds the system prompt from the base prompt, the
// execution's section and the reply language. a.mu must be held.
func (a *Agent) composeSystemLocked() {
	system := a.baseSystem
	if a.opts.RuntimeMeter && a.opts.Perms != nil {
		system += "\nMode at context creation: " + string(a.opts.Perms.Mode()) + "."
	}
	if a.opts.Runtime != nil {
		system += "\nThis backend owns its inner context. File edits and Larik compaction apply between outer turns; native in-turn compaction is backend-managed."
	}
	if path := a.ContextPath(); path != "" {
		system += "\nEditable active context: " + path + ". Edit its messages array, retain revision and complete tool pairs; changes load after the tool batch. History is separate."
	}

	a.opts.System = WithLanguage(system, a.opts.Language)
}

// Tools returns the current tool registry.
func (a *Agent) Tools() *tools.Registry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opts.Tools
}

// activeTools returns the registry the model sees and calls resolve in.
func (a *Agent) activeTools() *tools.Registry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activeLocked()
}

func (a *Agent) activeLocked() *tools.Registry { return a.opts.Tools }

// Execution reports how the model carries out actions.
func (a *Agent) Execution() tools.Execution { return tools.ExecTools }

func (a *Agent) loadTools(ctx context.Context, emit func(Event)) {
	a.mu.Lock()
	load := a.opts.LoadTools
	needed := !a.toolsLoaded && load != nil
	a.toolsLoaded = true
	a.mu.Unlock()
	if !needed {
		return
	}
	reg := load(ctx, func(msg string) { emit(Event{Kind: EvNotice, Text: msg}) })
	if reg != nil {
		a.mu.Lock()
		a.opts.Tools = reg
		a.mu.Unlock()
	}
}

// Undo reverts the last turn's file changes and tells the model about it
// on the next message, keeping the transcript append-only.
func (a *Agent) Undo() ([]string, error) {
	if a.opts.Checkpoints == nil {
		return nil, errors.New("checkpoints are disabled")
	}
	paths, err := a.opts.Checkpoints.Undo()
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.notes = append(a.notes, "The user reverted your most recent file changes to: "+strings.Join(paths, ", ")+". Re-read these files before editing them.")
	a.mu.Unlock()
	return paths, nil
}

// Changes lists the file changes kept for undo, newest turn first.
func (a *Agent) Changes() []checkpoint.ChangeSet {
	if a.opts.Checkpoints == nil {
		return nil
	}
	return a.opts.Checkpoints.Changes()
}

// RejectChange replaces c's file with content, or removes it, and tells the
// model on the next message.
func (a *Agent) RejectChange(c checkpoint.Change, content []byte, remove bool) error {
	if a.opts.Checkpoints == nil {
		return errors.New("checkpoints are disabled")
	}
	if err := a.opts.Checkpoints.Replace(c, content, remove); err != nil {
		return err
	}
	a.mu.Lock()
	a.notes = append(a.notes, "The user rejected part of your changes to "+c.Path+". Re-read it before editing it, and don't make the rejected change again unless asked.")
	a.mu.Unlock()
	return nil
}

// FilesSince lists the files whose changes UndoSince(since) would revert.
func (a *Agent) FilesSince(since time.Time) []string {
	if a.opts.Checkpoints == nil {
		return nil
	}
	return a.opts.Checkpoints.Since(since)
}

// UndoSince reverts every file change made at or after since. It queues no
// note: it is for rewinding, where the branch that follows starts from a
// context that already predates those changes.
func (a *Agent) UndoSince(since time.Time) ([]string, error) {
	if a.opts.Checkpoints == nil {
		return nil, errors.New("checkpoints are disabled")
	}
	return a.opts.Checkpoints.UndoSince(since)
}

// Run processes one user prompt. The returned channel is closed after EvDone.
// Callers must drain it and answer every EvPermission.
func (a *Agent) Run(ctx context.Context, prompt string) <-chan Event {
	ch := make(chan Event, 64)
	go func() {
		defer close(ch)
		// A consumer that stops draining after cancelling must not strand
		// this goroutine: once ctx is done, give it a moment, then drop.
		send := func(e Event) {
			select {
			case ch <- e:
				return
			case <-ctx.Done():
			}
			select {
			case ch <- e:
			case <-time.After(2 * time.Second):
			}
		}
		reason := a.runWith(ctx, prompt, false, send)
		a.reportSaveError(send) // a write at the very end of the turn
		send(Event{Kind: EvDone, StopReason: reason})
	}()
	return ch
}

// runWith runs one turn. system marks Larik-generated prompts (background
// notifications), which skip prompt hooks and skill expansion.
func (a *Agent) runWith(ctx context.Context, prompt string, system bool, emit func(Event)) string {
	ctx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	a.turnCancel = cancel
	a.mu.Unlock()
	defer func() { cancel(); a.mu.Lock(); a.turnCancel = nil; a.mu.Unlock() }()
	defer a.EndCheckpoint()
	emit = a.traceEvents(a.reportingSaveErrors(emit))
	// A subagent a script started runs its own tools for its model.
	ctx = tools.OutsideScript(ctx)
	stop := a.runTurn(ctx, prompt, system, emit)
	a.tracer().TurnEnd(stop)
	a.observe(Event{Kind: EvDone, StopReason: stop})
	return stop
}

func (a *Agent) runTurn(ctx context.Context, prompt string, system bool, emit func(Event)) string {
	typed := prompt
	a.loadTools(ctx, emit)
	sub := a.opts.Subagent != ""
	quiet := sub || system // no session/prompt hooks or skill expansion
	if !quiet {
		a.sessionStart(ctx, emit)
	}
	a.takeHalt() // clear any stale request

	var res hooks.Result
	if !quiet {
		res = a.runHook(ctx, emit, hooks.Input{HookEventName: hooks.UserPromptSubmit, Prompt: prompt}, "")
	}
	switch {
	case res.Halt:
		emit(Event{Kind: EvNotice, Text: "stopped by UserPromptSubmit hook: " + res.HaltReason})
		return "hook_stopped"
	case res.Block:
		emit(Event{Kind: EvNotice, Text: "prompt blocked by hook: " + res.Reason})
		return "blocked"
	}
	var attached []llm.Block
	if !quiet { // mentions in the prompt as typed, not in a skill's body
		attached = a.resolveMentions(ctx, prompt, emit)
	}
	if rest, ok := strings.CutPrefix(prompt, InitCommand); ok && !quiet && (rest == "" || rest[0] == ' ') {
		emit(Event{Kind: EvNotice, Text: "running /init"})
		prompt = a.initPrompt(rest)
	} else if a.opts.MCP != nil && !quiet && strings.HasPrefix(prompt, "/mcp__") {
		text, ok, err := a.opts.MCP.ExpandPrompt(ctx, prompt)
		switch {
		case err != nil:
			emit(Event{Kind: EvError, Text: err.Error()})
			return "error"
		case ok:
			name, _, _ := strings.Cut(strings.TrimPrefix(prompt, "/"), " ")
			emit(Event{Kind: EvNotice, Text: "running /" + name})
			prompt = text
		}
	} else if expanded, ok := a.opts.Skills.Expand(prompt); ok && !quiet {
		name, _, _ := strings.Cut(strings.TrimPrefix(prompt, "/"), " ")
		emit(Event{Kind: EvNotice, Text: "running /" + name})
		if sk, _ := a.opts.Skills.Get(name); sk.Builtin {
			// A built-in command has no inline commands; its changes
			// marker is filled here, and the diff must never go through
			// runInline, which would run any !`command` quoted in it.
			_, args, _ := strings.Cut(prompt, " ")
			prompt = strings.Replace(expanded, skills.ChangesMarker, a.reviewChanges(ctx, strings.TrimSpace(args), emit), 1)
		} else {
			prompt = a.runInline(ctx, name, expanded, emit)
		}
	}
	if len(res.Context) > 0 {
		prompt += "\n\n" + hookContext("UserPromptSubmit", res.Context)
	}

	if a.opts.Checkpoints != nil && !sub { // subagents write to their own checkpoint unit (undo.go)
		a.opts.Checkpoints.BeginTurn()
	}
	if a.opts.NewTurn != nil && !sub {
		a.opts.NewTurn()
	}
	// Size the request that is about to be sent, not only the transcript
	// already retained from earlier turns. Compact the old conversation before
	// appending this prompt so the prompt itself remains an explicit request.
	upcoming := llm.UserText(prompt)
	if !quiet {
		a.mu.Lock()
		upcoming.Blocks = append(upcoming.Blocks, a.pending...)
		a.mu.Unlock()
		upcoming.Blocks = append(upcoming.Blocks, attached...)
	}
	if a.needsCompaction(upcoming) {
		// A compaction refused by the budget is not a failure to report:
		// the budget check before the first request ends the turn.
		if err := a.compact(ctx, emit, false, "auto"); err != nil && !isBudgetError(err) {
			emit(Event{Kind: EvNotice, Text: "auto-compaction failed: " + err.Error()})
		}
	}

	a.mu.Lock()
	a.planNotesLocked()
	if len(a.notes) > 0 {
		prompt = "<system-note>\n" + strings.Join(a.notes, "\n") + "\n</system-note>\n\n" + prompt
		a.notes = nil
	}
	user := llm.UserText(prompt)
	if !quiet {
		user.Blocks = append(append(user.Blocks, a.pending...), attached...)
		a.pending = nil
	}
	a.mu.Unlock()
	a.answerDangling()
	a.tracer().TurnStart(typed, user.Text(), attachmentNames(attached))
	a.appendMessage(user, nil)
	if a.opts.Runtime != nil {
		a.syncEditableContext(emit)
		defer a.syncEditableContext(emit)
		if a.compactRequested.Swap(false) {
			if err := a.compact(ctx, emit, false, "model"); err != nil {
				emit(Event{Kind: EvNotice, Text: err.Error()})
			}
		}
		return a.runRuntime(ctx, emit)
	}

	// compactedThisTurn marks a compaction that succeeded and may not have
	// freed enough; compactFailed one that errored. They are separate
	// because a failed threshold compaction must not disarm the overflow
	// recovery below, which is the last thing standing between an
	// oversized request and a failed turn.
	compactedThisTurn, compactFailed := false, false
	stopContinuations := 0
	var loops loopGuard
	loopWarned := false
	var progress *progressNudge
	a.mu.Lock()
	nudges := a.opts.ProgressUpdates
	a.mu.Unlock()
	if nudges && !sub && !a.opts.Unattended {
		progress = newProgressNudge(a.now())
	}
	for turn := 0; turn < a.opts.MaxTurns; turn++ {
		a.syncEditableContext(emit)
		if a.compactRequested.Swap(false) {
			if err := a.compact(ctx, emit, true, "model"); err != nil {
				emit(Event{Kind: EvNotice, Text: "compaction failed: " + err.Error()})
			}
		}
		if turn > 0 && a.needsCompaction() && !compactedThisTurn && !compactFailed {
			if err := a.compact(ctx, emit, true, "auto"); err != nil {
				// Reporting this on every request of a long turn would be
				// noise; it isn't attempted again until one succeeds. One
				// the budget refused is reported by the check below.
				if !isBudgetError(err) {
					emit(Event{Kind: EvNotice, Text: "auto-compaction failed: " + err.Error()})
				}
				compactFailed = true
			} else {
				compactedThisTurn = true
			}
		}

		// Background results that finished mid-turn ride along with the
		// next request, appended after the latest user content.
		if note := a.takeNotifications(); note != "" {
			a.appendMessage(llm.UserText(note), nil)
		}

		if err := a.checkBudget(emit); err != nil {
			emit(Event{Kind: EvError, Text: err.Error()})
			return "budget"
		}
		msg, stop, err := a.stream(ctx, emit)
		if a.restoreRejectedContext(err, emit) {
			msg, stop, err = a.stream(ctx, emit)
		}
		if err == nil {
			a.mu.Lock()
			a.pendingContext = nil
			a.mu.Unlock()
		}
		if errors.Is(err, llm.ErrContextOverflow) && !compactedThisTurn {
			emit(Event{Kind: EvNotice, Text: "context window full; compacting"})
			// There is no way to continue the turn without this one, so
			// unlike the threshold compaction above its failure is fatal.
			if cerr := a.compact(ctx, emit, true, "overflow"); cerr != nil {
				emit(Event{Kind: EvError, Text: cerr.Error()})
				if isBudgetError(cerr) {
					return "budget"
				}
				if ctx.Err() != nil {
					return "interrupted"
				}
				return "error"
			}
			compactedThisTurn, compactFailed = true, false
			// The summary was spent from the same budget, so the retry is
			// admitted like any other request.
			if berr := a.checkBudget(emit); berr != nil {
				emit(Event{Kind: EvError, Text: berr.Error()})
				return "budget"
			}
			msg, stop, err = a.stream(ctx, emit)
		}
		if err != nil {
			if ctx.Err() != nil {
				return "interrupted"
			}
			emit(Event{Kind: EvError, Text: err.Error()})
			return "error"
		}
		// A compaction that brought the context back under the threshold
		// may happen again later in a long turn; one that didn't must not
		// repeat on every request.
		if compactedThisTurn && !a.needsCompaction() {
			compactedThisTurn = false
		}

		if progress != nil {
			progress.observe(msg, a.now())
		}

		// The reply is saved by now. If it called tools, answer every call
		// even when interrupted (runTools reports each as interrupted), so
		// the transcript never ends in an unanswered tool_use.
		uses := msg.ToolUses()
		if len(uses) == 0 {
			if ctx.Err() != nil {
				return "interrupted"
			}
			switch stop {
			case llm.StopMaxTokens:
				emit(Event{Kind: EvNotice, Text: "response hit the output token limit"})
			case llm.StopRefusal:
				emit(Event{Kind: EvNotice, Text: "the model declined to continue this request"})
			}
			stopEvent, source := hooks.Stop, "Stop"
			if sub {
				stopEvent, source = hooks.SubagentStop, "SubagentStop"
			}
			res := a.runHook(ctx, emit, hooks.Input{HookEventName: stopEvent, StopHookActive: stopContinuations > 0, AgentType: a.opts.Subagent}, a.opts.Subagent)
			if res.Halt {
				emit(Event{Kind: EvNotice, Text: "stopped by " + source + " hook: " + res.HaltReason})
				return "hook_stopped"
			}
			if res.Block && res.Reason != "" && ctx.Err() == nil {
				if stopContinuations >= maxStopContinuations {
					emit(Event{Kind: EvNotice, Text: source + " hook asked to continue again; ignoring after 5 continuations"})
					return string(stop)
				}
				stopContinuations++
				emit(Event{Kind: EvNotice, Text: source + " hook asked the agent to continue: " + textutil.FirstLine(res.Reason)})
				a.appendMessage(llm.UserText(hookFeedback(source, res.Reason)), nil)
				continue
			}
			return string(stop)
		}

		results := a.runTools(ctx, uses, emit)
		if a.opts.RuntimeMeter && len(results) > 0 {
			results[len(results)-1].Content += a.runtimeMeter(results)
		}
		if progress != nil && len(results) > 0 && ctx.Err() == nil && progress.due(a.now()) {
			results[len(results)-1].Content += progressReminder
		}
		a.appendMessage(llm.Message{Role: llm.RoleUser, Blocks: results}, nil)
		if ctx.Err() != nil {
			return "interrupted"
		}
		if loops.see(uses, results) && a.loopStop(uses[0].Name, &loopWarned, emit) {
			return "loop"
		}
		if halted, reason := a.takeHalt(); halted {
			emit(Event{Kind: EvNotice, Text: "stopped by hook: " + reason})
			return "hook_stopped"
		}
	}
	emit(Event{Kind: EvNotice, Text: fmt.Sprintf("stopped after %d model turns (max_turns)", a.opts.MaxTurns)})
	return "max_turns"
}

// runRuntime delegates the full model/tool loop to a process-backed runtime.
// Tool requests re-enter runTools so permission checks, hooks, and transcript
// results follow the same path as API-backed providers.
func (a *Agent) runRuntime(ctx context.Context, emit func(Event)) string {
	stopContinuations := 0
	for {
		reason := a.runRuntimePass(ctx, emit)
		if reason != "stop" {
			return reason
		}
		stopEvent, source := hooks.Stop, "Stop"
		if a.opts.Subagent != "" {
			stopEvent, source = hooks.SubagentStop, "SubagentStop"
		}
		res := a.runHook(ctx, emit, hooks.Input{HookEventName: stopEvent, StopHookActive: stopContinuations > 0, AgentType: a.opts.Subagent}, a.opts.Subagent)
		if res.Halt {
			emit(Event{Kind: EvNotice, Text: "stopped by " + source + " hook: " + res.HaltReason})
			return "hook_stopped"
		}
		if !res.Block || res.Reason == "" || ctx.Err() != nil {
			return "end_turn"
		}
		if stopContinuations >= maxStopContinuations {
			emit(Event{Kind: EvNotice, Text: source + " hook asked to continue again; ignoring after 5 continuations"})
			return "end_turn"
		}
		stopContinuations++
		emit(Event{Kind: EvNotice, Text: source + " hook asked the agent to continue: " + textutil.FirstLine(res.Reason)})
		a.appendMessage(llm.UserText(hookFeedback(source, res.Reason)), nil)
	}
}

func (a *Agent) runRuntimePass(ctx context.Context, emit func(Event)) string {
	// A pass is a run of model requests like the loop's, so it is
	// admitted by the same budget before the runtime starts.
	if err := a.checkBudget(emit); err != nil {
		emit(Event{Kind: EvError, Text: err.Error()})
		return "budget"
	}
	var loops loopGuard
	loopWarned := false
	a.mu.Lock()
	registry := a.activeLocked()
	req := llm.AgentRuntimeRequest{Model: a.opts.Model, System: a.opts.System, Workspace: a.opts.Cwd,
		Messages: append([]llm.Message(nil), a.messages...), Tools: registry.Specs(), Parallel: parallelTools(registry),
		Effort: a.opts.Effort, MaxTurns: a.opts.MaxTurns}
	runtime := a.opts.Runtime
	a.mu.Unlock()
	runtimeCtx, cancelRuntime := context.WithCancel(ctx)
	defer cancelRuntime()
	events, err := runtime.Run(runtimeCtx, req)
	if err != nil {
		emit(Event{Kind: EvError, Text: err.Error()})
		return "error"
	}

	// The runtime asks for tool calls one event each, and issues the
	// parallel-safe ones concurrently. Each runs in its own goroutine, as
	// runTools would run them: permission is checked one call at a time,
	// in the order they arrived (turn passes from one check to the next),
	// and a call that writes holds writing to itself.
	type finished struct {
		tool *llm.AgentRuntimeToolRequest
		res  llm.Block
	}
	done := make(chan finished)
	inflight := 0
	turn := make(chan struct{})
	close(turn)
	var writing sync.RWMutex
	start := func(tool *llm.AgentRuntimeToolRequest) {
		inflight++
		prev, mine := turn, make(chan struct{})
		turn = mine
		go func() {
			// A call the runtime stopped waiting for ends here too: its
			// result would reach no one, and its prompt would stay open.
			callCtx, cancelCall := context.WithCancel(runtimeCtx)
			defer cancelCall()
			if tool.Dropped != nil {
				go func() {
					select {
					case <-tool.Dropped:
						cancelCall()
					case <-callCtx.Done():
					}
				}()
			}
			<-prev
			job, res, ok := a.prepare(callCtx, tool.Call, registry, nil, emit)
			close(mine)
			if ok {
				lock, unlock := writing.Lock, writing.Unlock
				if tools.Parallel(job.tool) {
					lock, unlock = writing.RLock, writing.RUnlock
				}
				lock()
				res = a.execute(callCtx, job, emit)
				unlock()
				res.Name = job.name
			}
			// An interruption also drops the call; say so only when the
			// runtime gave up on it on its own.
			if closed(tool.Dropped) && ctx.Err() == nil {
				res.Content, res.IsError = "the Claude Code CLI stopped waiting for this call", true
			}
			done <- finished{tool, res}
		}()
	}
	record := func(f finished) {
		inflight--
		a.appendMessage(llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{f.res}}, nil)
		f.tool.Result <- f.res // buffered: the bridge may have stopped waiting
	}
	// However the pass ends, every call that started gets its result
	// recorded, so the transcript never holds an unanswered tool_use.
	defer func() {
		cancelRuntime()
		for inflight > 0 {
			record(<-done)
		}
	}()

	for {
		select {
		case f := <-done:
			record(f)
			if loops.see([]llm.Block{f.tool.Call}, []llm.Block{f.res}) && a.loopStop(f.tool.Call.Name, &loopWarned, emit) {
				return "loop"
			}
			if halted, reason := a.takeHalt(); halted {
				emit(Event{Kind: EvNotice, Text: "stopped by hook: " + reason})
				return "hook_stopped"
			}
		case event, ok := <-events:
			if !ok {
				if ctx.Err() != nil {
					return "interrupted"
				}
				emit(Event{Kind: EvError, Text: "Claude Code CLI runtime ended without completing the turn"})
				return "error"
			}
			if event.Notice != "" {
				emit(Event{Kind: EvNotice, Text: event.Notice})
			}
			if event.Text != "" {
				emit(Event{Kind: EvTextDelta, Text: event.Text})
			}
			if event.Thinking != "" {
				emit(Event{Kind: EvThinkingDelta, Text: event.Thinking})
			}
			if event.Assistant != nil {
				msg := *event.Assistant
				if msg.Model == "" {
					msg.Model = req.Model
				}
				a.appendMessage(msg, nil)
				emit(Event{Kind: EvAssistant, Message: &msg})
			}
			if event.Tool != nil {
				start(event.Tool)
			}
			// Before any usage, so the context share it reports is
			// measured against the right window.
			if event.ResolvedModel != "" {
				a.noteResolvedModel(req.Model, event.ResolvedModel)
			}
			if event.Usage != nil {
				// The runtime's assistant messages are saved without usage,
				// so its spend is saved here, once, for a resume to count.
				a.recordUsage(req.Model, *event.Usage, emit)
				if a.opts.Session != nil {
					a.saveFailed(a.opts.Session.AppendUsage(req.Model, *event.Usage))
				}
			}
			if event.Err != nil {
				if ctx.Err() != nil {
					return "interrupted"
				}
				emit(Event{Kind: EvError, Text: event.Err.Error()})
				return "error"
			}
			if event.Done {
				return "stop"
			}
		}
	}
}

// parallelTools names the tools in r that may run alongside each other.
func parallelTools(r *tools.Registry) []string {
	var names []string
	for _, sp := range r.Specs() {
		if t, ok := r.Get(sp.Name); ok && tools.Parallel(t) {
			names = append(names, sp.Name)
		}
	}
	return names
}

// stream makes one model request and records the assistant message.
func (a *Agent) stream(ctx context.Context, emit func(Event)) (llm.Message, llm.StopReason, error) {
	a.mu.Lock()
	req := llm.Request{
		Model:     a.opts.Model,
		System:    a.opts.System,
		Messages:  append([]llm.Message(nil), a.messages...),
		Tools:     a.activeLocked().Specs(),
		MaxTokens: min(llm.Lookup(a.opts.Model).MaxOutput, 64_000, max(1, a.windowLocked()-max(a.lastContext, a.prefixEstimateLocked()+a.messageEstimateLocked()))),
		Effort:    a.opts.Effort,
		CacheKey:  a.cacheKey,
	}
	provider := a.opts.Provider
	if a.opts.SamplingFor != nil {
		req.Sampling = a.opts.SamplingFor(provider.Name(), req.Model)
	}
	tr := a.opts.Trace
	a.mu.Unlock()
	a.checkTools(ctx, provider, req.Model, len(req.Tools) > 0, emit)
	reqID := tr.Request(provider.Name(), req, "")
	ctx = tr.Wire(ctx, reqID)

	var partial strings.Builder
	// How long the model thought: from sending the request until its
	// first text or tool call. Measured this way because some providers
	// send reasoning only at the end, just before the answer.
	start := time.Now()
	var thought, ttft time.Duration
	endThinking := func() {
		if thought == 0 {
			thought = time.Since(start)
		}
	}
	var notices []string
	traced := func(r trace.Response) {
		r.Start, r.DurationMS = start.UnixMilli(), time.Since(start).Milliseconds()
		r.TTFTMS, r.ThinkingMS, r.Notices = ttft.Milliseconds(), thought.Milliseconds(), notices
		tr.Response(reqID, r)
	}
	for ev, err := range provider.Stream(ctx, req) {
		if err != nil {
			traced(trace.Response{Error: err.Error()})
			if ctx.Err() != nil {
				a.keepPartial(partial.String())
				return llm.Message{}, "", ctx.Err()
			}
			return llm.Message{}, "", err
		}
		if ttft == 0 && ev.Type != llm.EventNotice {
			ttft = time.Since(start)
		}
		switch ev.Type {
		case llm.EventTextDelta:
			endThinking()
			partial.WriteString(ev.Text)
			emit(Event{Kind: EvTextDelta, Text: ev.Text})
		case llm.EventThinkingDelta:
			emit(Event{Kind: EvThinkingDelta, Text: ev.Text})
		case llm.EventToolUseStart:
			endThinking()
			emit(Event{Kind: EvToolCallDelta, ToolName: ev.Text})
		case llm.EventNotice:
			notices = append(notices, ev.Text)
			emit(Event{Kind: EvNotice, Text: ev.Text})
		case llm.EventDone:
			endThinking()
			msg := ev.Message
			if thought > 0 {
				for i := range msg.Blocks {
					if msg.Blocks[i].Type == llm.BlockThinking {
						msg.Blocks[i].DurationMS = thought.Milliseconds()
						break
					}
				}
			}
			if len(msg.Blocks) == 0 {
				msg.Blocks = []llm.Block{llm.TextBlock("(empty response)")}
			}
			if msg.Model == "" {
				msg.Model = req.Model
			}
			usage := ev.Usage
			traced(trace.Response{Message: &msg, Usage: &usage, CostUSD: llm.Lookup(msg.Model).Cost(ev.Usage), StopReason: string(ev.StopReason)})
			a.probeWindow(ctx, provider, msg.Model, ev.Usage, emit)
			a.recordUsageMeasured(msg.Model, ev.Usage, time.Since(start), ttft, emit)
			a.appendMessage(msg, &ev.Usage)
			emit(Event{Kind: EvAssistant, Message: &msg})
			return msg, ev.StopReason, nil
		}
	}
	if ctx.Err() != nil {
		traced(trace.Response{Error: ctx.Err().Error()})
		a.keepPartial(partial.String())
		return llm.Message{}, "", ctx.Err()
	}
	traced(trace.Response{Error: "stream ended without a final message"})
	return llm.Message{}, "", errors.New("stream ended without a final message")
}

// answerDangling adds "interrupted" results for tool calls the context
// left unanswered (a session saved mid-turn, or by an older version), so
// the next request is valid. It appends; the transcript isn't rewritten.
func (a *Agent) answerDangling() {
	var missing []llm.Block
	a.mu.Lock()
	if n := len(a.messages); n > 0 && a.messages[n-1].Role == llm.RoleAssistant {
		for _, u := range a.messages[n-1].ToolUses() {
			missing = append(missing, llm.Block{Type: llm.BlockToolResult, ID: u.ID, Name: u.Name, Content: "interrupted by user", IsError: true})
		}
	}
	a.mu.Unlock()
	if len(missing) > 0 {
		a.appendMessage(llm.Message{Role: llm.RoleUser, Blocks: missing}, nil)
	}
}

// keepPartial records text the user already saw before an interrupt so the
// transcript matches what was displayed.
func (a *Agent) keepPartial(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	a.appendMessage(llm.Message{Role: llm.RoleAssistant, Model: a.Model(), Blocks: []llm.Block{llm.TextBlock(text + "\n\n[interrupted by user]")}}, nil)
}

// recordUsage adds a request's usage, priced for the model that served it.
func (a *Agent) recordUsage(model string, u llm.Usage, emit func(Event)) {
	a.recordUsageMeasured(model, u, 0, 0, emit)
}

func (a *Agent) recordUsageMeasured(model string, u llm.Usage, requestTime, ttft time.Duration, emit func(Event)) {
	a.mu.Lock()
	info := llm.Lookup(model)
	a.usage.Add(u)
	a.cost += info.Cost(u)
	a.addModelUsageLocked(model, u)
	// What the context holds now: the prompt this request was measured
	// with, plus the reply that has just joined it. Every adapter reports
	// Input without the cached part, so ContextTokens is the whole prompt
	// and nothing is counted twice.
	a.lastContext = u.ContextTokens() + u.Output
	ui := UsageInfo{Model: model, Turn: u, Total: a.usage, CostUSD: a.cost, ContextTokens: a.lastContext, ContextWindow: a.windowLocked(), RequestMS: requestTime.Milliseconds(), TTFTMS: ttft.Milliseconds(), Delegated: a.delegated, DelegatedCostUSD: a.delegatedCost, DelegatedTasks: a.delegatedTasks, Compactions: a.compactions, CompactionMeasurements: a.compactionMeasurements, CompactionSavedTokens: a.compactionSavedTokens}
	a.mu.Unlock()
	emit(Event{Kind: EvUsage, Usage: &ui})
}

func (a *Agent) appendMessage(m llm.Message, usage *llm.Usage) {
	a.mu.Lock()
	a.messages = llm.Append(a.messages, m)
	a.mu.Unlock()
	if a.opts.Session != nil {
		a.saveFailed(a.opts.Session.AppendMessage(m, usage))
	}
}

func (a *Agent) needsCompaction(upcoming ...llm.Message) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	// An upcoming prompt cannot be compacted before it is appended, so there
	// must be some older context to summarize. Even one prior exchange can be
	// worth compacting when a large prompt is about to overflow the window.
	if len(a.messages) == 0 || a.opts.NoAutoCompact {
		return false
	}
	window := a.windowLocked()
	if window <= 0 {
		return false
	}
	limit := min(compactThreshold*float64(window), float64(window-min(llm.Lookup(a.opts.Model).MaxOutput, window/10)))
	// Compaction replaces the conversation but keeps the system prompt and
	// tool definitions. When those fill the whole window on their own, as they
	// can on a tiny local one, summarizing cannot make any request fit. A prefix
	// above the 80% trigger but below the window can still benefit from freeing
	// the old conversation, so it must not be rejected here.
	prefix := a.prefixEstimateLocked()
	if prefix >= window {
		return false
	}
	// lastContext is what the provider measured for the previous request,
	// so it knows nothing about what has been appended since — a large
	// pasted prompt, a long tool result, a batch of background results, or
	// a resumed transcript with no measurement at all. An estimate of what
	// is about to be sent gets a vote too. It errs low (see estimate.go),
	// so when it alone clears the threshold the real size has as well.
	projected := max(a.lastContext, prefix+a.messageEstimateLocked()+estimateMessages(upcoming))
	return projected > 0 && float64(projected) >= limit
}

// Compact summarizes the conversation into a single message ("simple
// compaction": nothing from the old transcript is replayed afterwards).
// emit, if set, gets the events along the way (usage, notices, hook
// output) except EvCompacted, whose summary and metrics are returned.
func (a *Agent) Compact(ctx context.Context, emit func(Event)) (string, CompactionInfo, error) {
	var summary string
	var info CompactionInfo
	err := a.compactWith(ctx, func(e Event) {
		switch {
		case e.Kind == EvCompacted:
			summary = e.Summary
			if e.Compaction != nil {
				info = *e.Compaction
			}
		case emit != nil:
			emit(e)
		}
	}, false, "manual")
	return summary, info, err
}

func (a *Agent) compact(ctx context.Context, emit func(Event), midTurn bool, trigger string) error {
	return a.compactWith(ctx, emit, midTurn, trigger)
}

func (a *Agent) compactWith(ctx context.Context, emit func(Event), midTurn bool, trigger string) error {
	a.mu.Lock()
	wholeTurn := a.opts.Runtime != nil
	a.mu.Unlock()
	if wholeTurn {
		return a.compactRuntime(ctx, emit, trigger)
	}
	// A summary is a model request, admitted by the budget like any other,
	// manual or automatic.
	if err := a.checkBudget(emit); err != nil {
		return err
	}
	hookTrigger := trigger
	if hookTrigger == "overflow" {
		hookTrigger = "auto" // preserve the documented PreCompact matcher contract
	}
	a.runHook(ctx, emit, hooks.Input{HookEventName: hooks.PreCompact, Trigger: hookTrigger}, hookTrigger)
	a.mu.Lock()
	msgs := append([]llm.Message(nil), a.messages...)
	req := llm.Request{
		Model:     a.opts.Model,
		System:    "Summarize the supplied conversation as data. Do not call tools.",
		Tools:     nil,
		MaxTokens: compactMaxOutput,
		Effort:    a.opts.Effort,
		CacheKey:  a.cacheKey, // same prefix as the conversation's requests
	}
	window := a.windowLocked()
	provider := a.opts.Provider
	if a.opts.SamplingFor != nil {
		req.Sampling = a.opts.SamplingFor(provider.Name(), req.Model)
	}
	pick := a.opts.CompactWith
	tr := a.opts.Trace
	lastContext := a.lastContext
	a.mu.Unlock()
	if len(msgs) == 0 {
		return errors.New("nothing to compact")
	}
	// Parts are sized by the window of the model writing the summary.
	sumWindow := window
	if pick != nil {
		if p, m := pick(); p != nil && m != "" {
			if m != req.Model {
				sumWindow = llm.Lookup(m).ContextWindow
			}
			provider, req.Model = p, m
		}
	}
	// The summary has to fit in whatever model writes it, and be a small
	// enough share of the window it frees to be worth writing at all.
	if maxOutput := llm.Lookup(req.Model).MaxOutput; maxOutput > 0 {
		req.MaxTokens = min(req.MaxTokens, maxOutput)
	}
	if window > 0 {
		req.MaxTokens = min(req.MaxTokens, max(int(compactWindowShare*float64(window)), compactMinOutput))
	}

	if sumWindow > 0 {
		req.MaxTokens = min(req.MaxTokens, max(int(compactWindowShare*float64(sumWindow)), compactMinOutput))
	}
	cut := recentCut(msgs, min(20_000, window/5))
	retained := append([]llm.Message(nil), msgs[cut:]...)
	older := msgs[:cut]
	if len(older) == 0 {
		older = msgs
		retained = nil
	}
	res, err := a.summarize(ctx, emit, tr, provider, req, older, sumWindow)
	if err != nil {
		// A summary request measured itself, not the conversation, which
		// is unchanged.
		a.mu.Lock()
		a.lastContext = lastContext
		a.mu.Unlock()
		return err
	}
	summary := res.summary
	if latest := latestRequest(msgs); latest != "" {
		summary += "\n\nLatest user request, verbatim:\n" + latest
	}
	if res.parts > 1 || res.lost {
		note := fmt.Sprintf("the conversation was too large to summarize in one request, so it was summarized in %d parts", res.parts)
		if res.lost {
			note += "; some of it was shortened or left out to fit (the oldest first), so details from earlier in the conversation may be lost"
		}
		emit(Event{Kind: EvNotice, Text: "compaction: " + note})
		summary += "\n\nNote: " + note + ". Check files and the full transcript rather than relying on remembered details."
	}
	// The task list lives in the transcript being replaced; carry over
	// what is left of it so the model can keep ticking items off.
	if todos, ok := tools.LatestTodos(msgs); ok && !allDone(todos) {
		summary += "\n\nYour task list (todo_write) before this summary:\n" + tools.FormatTodos(todos)
	}
	if midTurn {
		summary += "\n\nContinue the task from where it left off."
	}

	info := CompactionInfo{Trigger: trigger}
	// Only a summary written in one request measured the conversation it
	// replaces; parts each measured a piece of it.
	if res.parts == 1 {
		compactUsage := res.usage
		info.BeforeTokens = compactUsage.ContextTokens()
		info.AfterTokens = compactUsage.Output
		info.Available = compactUsage.ContextTokens() > 0 || compactUsage.Output > 0
	}
	if info.Available {
		info.Estimated = true
		info.SavedTokens = info.BeforeTokens - info.AfterTokens
	}
	a.mu.Lock()
	a.messages = append([]llm.Message{session.CompactionMessage(summary, a.SessionPath())}, retained...)
	rebuilt := append([]llm.Message(nil), a.messages...)
	a.editable = contextSnapshot{}
	a.env.ForgetShown()
	a.lastContext = 0 // exact rebuilt size is known after the next regular request
	a.compactions++
	if info.Available {
		a.compactionMeasurements++
		a.compactionSavedTokens += info.SavedTokens
	}
	a.mu.Unlock()
	if a.opts.Session != nil {
		a.saveFailed(a.opts.Session.AppendCompaction(summary, session.CompactionStats{
			Trigger: info.Trigger, BeforeTokens: info.BeforeTokens, AfterTokens: info.AfterTokens,
			SavedTokens: info.SavedTokens, Estimated: info.Estimated, Available: info.Available,
		}))
	}
	if a.opts.Session != nil {
		a.saveFailed(a.opts.Session.AppendContext(rebuilt))
	}
	tr.Note(trace.KindCompaction, summary)
	emit(Event{Kind: EvCompacted, Summary: summary, Compaction: &info})
	return nil
}

func allDone(todos []tools.Todo) bool {
	for _, t := range todos {
		if t.Status != tools.TodoCompleted {
			return false
		}
	}
	return true
}

// withUserText appends text as a user turn, merging into a trailing user
// message so roles keep alternating.
func withUserText(msgs []llm.Message, text string) []llm.Message {
	return llm.Append(msgs, llm.UserText(text))
}

// extractSummary pulls the summary out of the model's reply. The model is
// asked for <summary>…</summary>, and the framing around it ("Here is the
// summary:") must not become the next context.
//
// Malformed output is handled deliberately rather than losing a good
// summary to a formatting slip: with no tags at all the whole reply is the
// summary; an opening tag that is never closed takes everything after it;
// and where several openings precede the first close, the last of them
// wins, so a tag quoted in the framing doesn't drag the framing along. An
// empty result is rejected by the caller.
func extractSummary(s string) string {
	const openTag, closeTag = "<summary>", "</summary>"
	i := strings.Index(s, openTag)
	if i < 0 {
		return strings.TrimSpace(s)
	}
	body := s[i+len(openTag):]
	if j := strings.Index(body, closeTag); j >= 0 {
		body = body[:j]
	}
	if k := strings.LastIndex(body, openTag); k >= 0 {
		body = body[k+len(openTag):]
	}
	return strings.TrimSpace(body)
}

// SetTools replaces the tool registry (tests and embedders; normally tools
// come from Options or LoadTools).
func (a *Agent) SetTools(r *tools.Registry) {
	a.mu.Lock()
	a.opts.Tools, a.toolsLoaded = r, true
	a.mu.Unlock()
}

// conversationKey is a UUID naming the conversation for prompt caching:
// derived from the session, so a resumed session keeps its key (and can
// still hit the provider's cache), or random without one.
func conversationKey(s Transcript) string {
	var b [16]byte
	if s != nil {
		sum := sha256.Sum256([]byte("larik-cache-key\x00" + s.SessionID()))
		copy(b[:], sum[:])
	} else {
		rand.Read(b[:])
	}
	b[6] = b[6]&0x0f | 0x40 // version 4 layout
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// closed reports whether ch is closed; a nil ch never is.
func closed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// now is the agent's clock: Options.Clock, or the wall clock.
func (a *Agent) now() time.Time {
	if a.opts.Clock != nil {
		return a.opts.Clock()
	}
	return time.Now()
}
