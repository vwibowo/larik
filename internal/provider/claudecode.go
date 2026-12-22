package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"larik-rook/internal/claudecli"
)

// ClaudeCode is a provider that hands each turn to the Claude Code CLI, which runs its own loop and tools. One
// `claude -p` process, speaking stream-json, serves the whole larik-rook session; a later run resumes the same
// Claude Code conversation by its session id.
type ClaudeCode struct {
	Command string   // default "claude"
	Args    []string // extra arguments for claude
	Env     map[string]string
	environ []string // the environment claude starts with; nil inherits the person's own (see SetEnviron)
	Dir     string   // working folder
	Model   string   // alias or id for --model; "" keeps Claude Code's own choice
	// Permission decides requests: "ask" (the Observer's Ask; deny without one), "allow", "deny", or "rook": behave
	// like larik-rook's own shell. Without Sandbox that approves every request; with it, Claude Code runs Bash in its
	// own sandbox and accepts edits in the project without asking, and only what falls outside comes to Ask.
	Permission string
	// Sandbox: larik-rook's own sandbox is on (sandbox.mode "project"); the "rook" policy then keeps Claude Code's
	// tools to the project instead of approving everything.
	Sandbox bool
	// SandboxSettings is the --settings JSON for Claude Code's own sandbox under the "rook" policy, made from
	// larik-rook's sandbox (see SetSandboxSettings); "" uses rookSettings, Claude Code's defaults.
	SandboxSettings string

	mu       sync.Mutex // serializes Send and guards the process state below
	client   *claudecli.Client
	dir      string // the larik session's folder, where claude_session.json lives
	sid      string // Claude Code's session id
	fresh    bool   // its conversation was just created: it has not seen this session's earlier messages
	resuming bool   // the process was started with --resume
	turns    int    // turns this process has completed
	lastCost float64
	costLost bool // a process was killed before reporting a turn's cost; the next response says so

	current atomic.Value // string: the model in use, as Claude Code reports it; read by the status display
	window  atomic.Int64
	denied  atomic.Int32

	hmu sync.Mutex // guards the observer, which the permission goroutines read
	obs Observer
}

func (p *ClaudeCode) observer() Observer { p.hmu.Lock(); defer p.hmu.Unlock(); return p.obs }

// Delegating marks the provider as running its own tools.
func (p *ClaudeCode) Delegating() bool { return true }

// SetEnviron sets the environment claude starts with (nil: inherit); it applies when the process starts.
func (p *ClaudeCode) SetEnviron(env []string) { p.mu.Lock(); p.environ = env; p.mu.Unlock() }

// SetSandboxSettings sets the --settings JSON for Claude Code's own sandbox; it applies when the process starts.
func (p *ClaudeCode) SetSandboxSettings(s string) { p.mu.Lock(); p.SandboxSettings = s; p.mu.Unlock() }

// SetObserver sets what the person sees and decides.
func (p *ClaudeCode) SetObserver(o Observer) { p.hmu.Lock(); p.obs = o; p.hmu.Unlock() }

// BindSession points the provider at a larik session. Another session is another Claude Code conversation, so the
// process is ended and the next turn starts one for it.
func (p *ClaudeCode) BindSession(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dir != dir {
		p.stop()
		p.dir = dir
	}
}

// ContextWindow is the model's context size once Claude Code has said (0 before).
func (p *ClaudeCode) ContextWindow() int { return int(p.window.Load()) }

// ReportsCallContext: Usage.Context is the last top-level call's prompt size.
func (p *ClaudeCode) ReportsCallContext() bool { return true }

// ReportedModel is the model Claude Code says it is using ("" before it has said); safe from any goroutine.
func (p *ClaudeCode) ReportedModel() string { s, _ := p.current.Load().(string); return s }

func (p *ClaudeCode) setCurrent(model string) {
	if model != "" {
		p.current.Store(model)
	}
}

// Close ends the process.
func (p *ClaudeCode) Close() { p.mu.Lock(); defer p.mu.Unlock(); p.stop() }

func (p *ClaudeCode) stop() {
	if p.client != nil {
		p.client.Close()
	}
	p.client, p.sid, p.lastCost = nil, "", 0
}

// User makes a user message.
func (p *ClaudeCode) User(text string) Item { return delUser(text) }

// UserImages makes a user message with pictures.
func (p *ClaudeCode) UserImages(text string, imgs []Image) Item { return delUserImages(text, imgs) }

// ToolResult is unused: Claude Code keeps its tool results to itself.
func (p *ClaudeCode) ToolResult(callID, text string) Item { return delUser(text) }

// Text is the visible text of an item.
func (p *ClaudeCode) Text(item Item) (string, string) { return delText(item) }

// Shape classifies an item.
func (p *ClaudeCode) Shape(item Item) Shape { return delShape(item) }

const claudeSessionName = "claude_session.json"

// interruptGrace is how long an interrupted turn may take to end before the process is killed; tests shorten it.
var interruptGrace = 5 * time.Second

type claudeSessionFile struct {
	SessionID string `json:"session_id"`
}

// ensure starts the process for the bound session: a new Claude Code conversation, or the saved one resumed.
func (p *ClaudeCode) ensure(forceNew bool) error {
	if p.client != nil {
		return nil
	}
	var saved claudeSessionFile
	if p.dir != "" && !forceNew {
		if b, err := os.ReadFile(filepath.Join(p.dir, claudeSessionName)); err == nil {
			_ = json.Unmarshal(b, &saved)
		}
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--include-partial-messages", "--permission-prompt-tool", "stdio"}
	p.resuming = saved.SessionID != ""
	if p.resuming {
		args = append(args, "--resume", saved.SessionID)
		p.sid = saved.SessionID
	} else {
		p.sid = uuid.NewString()
		args = append(args, "--session-id", p.sid)
	}
	p.fresh = !p.resuming
	if p.Model != "" {
		args = append(args, "--model", p.Model)
	}
	args = append(args, p.rookArgs()...)
	args = append(args, p.Args...)
	command := p.Command
	if command == "" {
		command = "claude"
	}
	c, err := claudecli.Start(command, args, p.Dir, p.environ, p.Env)
	if err != nil {
		return err
	}
	p.client, p.lastCost, p.turns = c, 0, 0
	if p.dir != "" {
		b, _ := json.Marshal(claudeSessionFile{SessionID: p.sid})
		if err := os.WriteFile(filepath.Join(p.dir, claudeSessionName), b, 0o600); err != nil {
			p.stop()
			return err
		}
	}
	return nil
}

// rookSettings turns on Claude Code's own Bash sandbox and lets sandboxed commands run without a request, as
// larik-rook's project sandbox lets the model's commands run.
const rookSettings = `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true}}`

// rookArgs are the arguments the "rook" policy adds when larik-rook's sandbox is on. A permission mode the person put
// in Args is left alone: theirs is the more specific choice.
func (p *ClaudeCode) rookArgs() []string {
	if p.Permission != "rook" || !p.Sandbox {
		return nil
	}
	settings := p.SandboxSettings
	if settings == "" {
		settings = rookSettings
	}
	args := []string{"--settings", settings}
	if claudePermissionMode(p.Args) == "" {
		args = append(args, "--permission-mode", "acceptEdits")
	}
	return args
}

// ModelList lists the aliases Claude Code accepts and the model in use.
func (p *ClaudeCode) ModelList(ctx context.Context) ([]ModelChoice, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cur := p.ReportedModel()
	if cur == "" {
		cur = p.Model
	}
	return []ModelChoice{{"opus", "Claude Opus (latest)"}, {"sonnet", "Claude Sonnet (latest)"},
		{"haiku", "Claude Haiku (latest)"}}, cur, nil
}

// UseModel selects a model for this and later turns.
func (p *ClaudeCode) UseModel(ctx context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Model = id
	// The old model's window no longer applies; the next result reports the new one.
	p.window.Store(0)
	if p.client == nil {
		p.current.Store("")
		return nil // applied when the process starts
	}
	if err := p.client.Write(map[string]any{"type": "control_request", "request_id": "model-" + uuid.NewString(),
		"request": map[string]any{"subtype": "set_model", "model": id}}); err != nil {
		return err
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-p.client.Events:
			if !ok {
				return errors.New("claude ended while switching models")
			}
			if ev.Type == "control_response" {
				var r struct {
					Response struct {
						Subtype, Error string
						Response       struct{ Model string }
					}
				}
				_ = json.Unmarshal(ev.Raw, &r)
				if r.Response.Subtype != "success" {
					return fmt.Errorf("claude refused the model %q: %s", id, r.Response.Error)
				}
				p.current.Store(r.Response.Response.Model) // "" until the next turn says, rather than the old model
				return nil
			}
		case <-deadline:
			return errors.New("claude did not answer the model switch")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type ccBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type ccResult struct {
	Subtype    string  `json:"subtype"`
	IsError    bool    `json:"is_error"`
	Result     string  `json:"result"`
	StopReason string  `json:"stop_reason"`
	NumTurns   int     `json:"num_turns"`
	TotalCost  float64 `json:"total_cost_usd"`
	RawUsage   struct {
		Input      int `json:"input_tokens"`
		CacheRead  int `json:"cache_read_input_tokens"`
		CacheWrite int `json:"cache_creation_input_tokens"`
		Output     int `json:"output_tokens"`
	} `json:"usage"`
	ModelUsage map[string]struct {
		ContextWindow int `json:"contextWindow"`
	} `json:"modelUsage"`
}

// Send gives Claude Code the messages since its last reply and returns what it answered.
func (p *ClaudeCode) Send(ctx context.Context, req Request, onText func(string)) (*Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.send(ctx, req, onText, false)
}

func (p *ClaudeCode) send(ctx context.Context, req Request, onText func(string), retried bool) (*Response, error) {
	if err := p.ensure(retried); err != nil {
		return nil, err
	}
	start := delStart(req.Items)
	texts, imgs := delPrompt(req.Items[start:])
	if len(texts) == 0 && len(imgs) == 0 {
		return nil, errors.New("nothing to send to claude")
	}
	if p.fresh {
		p.fresh = false
		if recap := delRecap(req.Items[:start]); recap != "" {
			texts = append([]string{recap}, texts...)
			if n := p.observer().Notice; n != nil {
				n("claude starts a new conversation here; it is given a recap of the earlier messages, not its own memory of them")
			}
		}
	}
	content := []map[string]any{{"type": "text", "text": strings.Join(texts, "\n\n")}}
	for _, im := range imgs {
		content = append(content, map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": im.MIME, "data": base64.StdEncoding.EncodeToString(im.Data)}})
	}
	c := p.client
	// Anything left from before (a status line, a rate-limit note) is not part of this turn.
drain:
	for {
		select {
		case _, ok := <-c.Events:
			if !ok {
				break drain
			}
		default:
			break drain
		}
	}
	if err := c.Write(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}); err != nil {
		p.stop()
		return nil, fmt.Errorf("claude is not running: %w", err)
	}
	p.denied.Store(0)

	var reply strings.Builder
	var needSep, started bool
	tools := map[string]string{} // tool_use id -> name, for the end line
	interrupted := false
	lastContext, lastModel := 0, "" // the last top-level model call's prompt size and model
	var killAt <-chan time.Time
	ctxDone := ctx.Done()
	for {
		select {
		case <-ctxDone:
			// Ask Claude Code to stop; it ends the turn with an error result. Do not wait for it forever.
			interrupted, ctxDone = true, nil
			_ = c.Write(map[string]any{"type": "control_request", "request_id": "int-" + uuid.NewString(),
				"request": map[string]any{"subtype": "interrupt"}})
			killAt = time.After(interruptGrace)
			continue
		case <-killAt:
			// The killed process never reports this turn's cost, and the next one counts from zero.
			p.stop()
			p.costLost = true
			return nil, ctx.Err()
		case ev, ok := <-c.Events:
			if !ok { // the process ended
				said := c.Said()
				p.stop()
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if p.resuming && p.turns == 0 && !retried && strings.Contains(said, "No conversation found") {
					return p.fallback(ctx, req, onText)
				}
				if said != "" {
					return nil, fmt.Errorf("claude ended: %s", said)
				}
				return nil, errors.New("claude ended without answering")
			}
			switch ev.Type {
			case "system":
				if ev.Subtype == "init" {
					var in struct{ Model string }
					_ = json.Unmarshal(ev.Raw, &in)
					p.setCurrent(in.Model)
				}
			case "stream_event":
				var se struct {
					Parent *string `json:"parent_tool_use_id"`
					Event  struct {
						Type         string                `json:"type"`
						ContentBlock struct{ Type string } `json:"content_block"`
						Delta        struct{ Type, Text string }
						Message      struct {
							Model string
							Usage struct {
								Input      int `json:"input_tokens"`
								CacheRead  int `json:"cache_read_input_tokens"`
								CacheWrite int `json:"cache_creation_input_tokens"`
							}
						}
					} `json:"event"`
				}
				if json.Unmarshal(ev.Raw, &se) != nil || se.Parent != nil {
					continue // a sub-agent's text is not the answer, nor its calls this conversation's context
				}
				switch {
				case se.Event.Type == "message_start":
					// Each top-level model call starts with its prompt size; the last one is the context now. The
					// result's usage is summed over every call of the turn, so it overstates the context.
					u := se.Event.Message.Usage
					if n := u.Input + u.CacheRead + u.CacheWrite; n > 0 {
						lastContext = n
					}
					if se.Event.Message.Model != "" {
						lastModel = se.Event.Message.Model
					}
				case se.Event.Type == "content_block_start" && se.Event.ContentBlock.Type == "text":
					needSep = started
				case se.Event.Type == "content_block_delta" && se.Event.Delta.Type == "text_delta" && se.Event.Delta.Text != "":
					t := se.Event.Delta.Text
					if needSep {
						t, needSep = "\n\n"+t, false
					}
					started = true
					reply.WriteString(t)
					if onText != nil {
						onText(t)
					}
				}
			case "assistant":
				for _, b := range ccBlocks(ev.Raw) {
					if b.Type == "tool_use" {
						tools[b.ID] = b.Name
						cmd, desc := describeTool(b.Name, b.Input)
						if f := p.observer().ToolEvent; f != nil {
							f(ToolEvent{ID: b.ID, Name: b.Name, Command: cmd, Description: desc, State: "running"})
						}
						if f := p.observer().ToolStart; f != nil {
							f(cmd, desc)
						}
					}
				}
			case "user":
				for _, b := range ccBlocks(ev.Raw) {
					if b.Type == "tool_result" {
						out := toolResultText(b.Content)
						if b.IsError {
							out = "error: " + out
						}
						if f := p.observer().ToolEvent; f != nil {
							state := "completed"
							if b.IsError {
								state = "failed"
							}
							f(ToolEvent{ID: b.ToolUseID, State: state, Result: clipRunes(out, 4000)})
						}
						if f := p.observer().ToolEnd; f != nil {
							f(clipRunes(out, 4000))
						}
					}
				}
			case "control_request":
				p.answer(ctx, c, ev.Raw)
			case "result":
				return p.finish(ctx, ev.Raw, reply.String(), turnInfo{interrupted, lastContext, lastModel}, retried, req, onText)
			}
		}
	}
}

// answer replies to a permission request from Claude Code, on its own goroutine: the person may take a while.
func (p *ClaudeCode) answer(ctx context.Context, c *claudecli.Client, raw json.RawMessage) {
	var cr struct {
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype  string          `json:"subtype"`
			ToolName string          `json:"tool_name"`
			Input    json.RawMessage `json:"input"`
		} `json:"request"`
	}
	if json.Unmarshal(raw, &cr) != nil || cr.RequestID == "" {
		return
	}
	reply := func(resp map[string]any) {
		_ = c.Write(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "success", "request_id": cr.RequestID, "response": resp}})
	}
	if cr.Request.Subtype != "can_use_tool" {
		_ = c.Write(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": cr.RequestID, "error": "not supported by this client"}})
		return
	}
	go func() {
		cmd, _ := describeTool(cr.Request.ToolName, cr.Request.Input)
		allow := false
		switch {
		case p.Permission == "allow", p.Permission == "rook" && !p.Sandbox: // larik-rook's shell asks nothing either
			allow = true
		case p.Permission == "ask", p.Permission == "rook": // with the sandbox on, only what it does not cover
			if f := p.observer().Ask; f != nil {
				allow = f(ctx, cmd)
			}
		}
		if allow {
			reply(map[string]any{"behavior": "allow", "updatedInput": json.RawMessage(orEmptyObject(cr.Request.Input))})
			return
		}
		p.denied.Add(1)
		reply(map[string]any{"behavior": "deny", "message": "The person did not allow this request."})
	}()
}

func orEmptyObject(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("{}")
	}
	return b
}

// turnInfo is what a turn's stream said before its result.
type turnInfo struct {
	interrupted bool
	context     int    // the last top-level call's prompt size (0: not seen)
	model       string // the last top-level call's model ("" : not seen)
}

// pickWindow chooses the context window of the model in use. modelUsage lists every model the process has used
// (sub-agents on a smaller model, the model before a switch), so neither map order nor the first entry will do.
func pickWindow(usage map[string]int, preferred ...string) int {
	for _, want := range preferred {
		if want == "" {
			continue
		}
		if w := usage[want]; w > 0 {
			return w
		}
		// "claude-opus-x[1m]" and "claude-opus-x" name the same model; keys and reports may differ by the suffix.
		base := strings.TrimSuffix(want, "[1m]")
		for k, w := range usage {
			if w > 0 && strings.TrimSuffix(k, "[1m]") == base {
				return w
			}
		}
	}
	if len(usage) == 1 {
		for _, w := range usage {
			return w
		}
	}
	return 0 // ambiguous: keep what was known rather than guess
}

// finish turns the result event into a response.
func (p *ClaudeCode) finish(ctx context.Context, raw json.RawMessage, streamed string, t turnInfo, retried bool,
	req Request, onText func(string)) (*Response, error) {
	var r ccResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	if t.interrupted && ctx.Err() != nil {
		// lastCost is left as it was, so the next turn's share of the running total includes this one's.
		return nil, ctx.Err()
	}
	if r.IsError {
		if p.resuming && p.turns == 0 && !retried && r.NumTurns == 0 && p.client != nil {
			// Claude Code may not have the saved conversation any more; its stderr says so once it has exited.
			select {
			case <-p.client.Done():
			case <-time.After(3 * time.Second):
			}
			said := p.client.Said()
			p.stop()
			if strings.Contains(said, "No conversation found") {
				return p.fallback(ctx, req, onText)
			}
			if said != "" {
				return nil, fmt.Errorf("claude: %s", said)
			}
		}
		msg := strings.TrimSpace(r.Result)
		if msg == "" {
			msg = r.Subtype
		}
		return nil, fmt.Errorf("claude: %s", msg)
	}
	windows := make(map[string]int, len(r.ModelUsage))
	for name, mu := range r.ModelUsage {
		windows[name] = mu.ContextWindow
	}
	p.setCurrent(t.model)
	if w := pickWindow(windows, t.model, p.ReportedModel(), p.Model); w > 0 {
		p.window.Store(int64(w))
	}
	reply := strings.TrimSpace(r.Result)
	if reply == "" {
		reply = strings.TrimSpace(streamed)
	}
	if r.StopReason == "refusal" {
		return &Response{Refusal: strings.TrimSpace(reply + " (claude refused)")}, nil
	}
	if r.StopReason == "max_tokens" {
		reply += "\n[claude stopped: max_tokens]"
	}
	if strings.TrimSpace(reply) == "" {
		reply = "(claude made no text reply; see its tool activity above)"
		if n := p.denied.Load(); n > 0 {
			reply = fmt.Sprintf("(claude made no text reply; %d of its requests were denied)", n)
		}
	}
	p.turns++
	delta := r.TotalCost - p.lastCost
	if delta < 0 { // a restarted process counts from zero
		delta = r.TotalCost
	}
	p.lastCost = r.TotalCost
	u := r.RawUsage
	lost := p.costLost
	p.costLost = false
	return &Response{
		Items: []Item{delAssistant(reply)},
		Reply: reply,
		Usage: Usage{Input: u.Input + u.CacheRead + u.CacheWrite, Cached: u.CacheRead, CacheWrite: u.CacheWrite,
			Output: u.Output, CostUSD: delta, Context: t.context, CostIncomplete: lost},
	}, nil
}

// fallback starts a new Claude Code conversation when the saved one is gone, and sends the turn there.
func (p *ClaudeCode) fallback(ctx context.Context, req Request, onText func(string)) (*Response, error) {
	if n := p.observer().Notice; n != nil {
		n("claude no longer has this conversation; it starts a new one")
	}
	return p.send(ctx, req, onText, true)
}

func ccBlocks(raw json.RawMessage) []ccBlock {
	var m struct {
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	var bs []ccBlock
	if json.Unmarshal(m.Message.Content, &bs) != nil {
		return nil
	}
	return bs
}

// toolResultText is the text of a tool_result's content (a string, or a list of text blocks).
func toolResultText(c json.RawMessage) string {
	var s string
	if json.Unmarshal(c, &s) == nil {
		return s
	}
	var bs []ccBlock
	if json.Unmarshal(c, &bs) == nil {
		var parts []string
		for _, b := range bs {
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// describeTool says what a tool call does, for the activity line and the permission question: the command and a
// short description.
func describeTool(name string, input json.RawMessage) (cmd, desc string) {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	str := func(k string) string { s, _ := in[k].(string); return s }
	if name == "Bash" {
		return str("command"), firstNonEmpty(str("description"), "Bash")
	}
	for _, k := range []string{"file_path", "path", "notebook_path", "pattern", "url", "query", "command", "description"} {
		if v := str(k); v != "" {
			return name + " " + v, name
		}
	}
	if len(in) == 0 {
		return name, name
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b, _ := json.Marshal(in)
	return name + " " + clipRunes(string(b), 120), name
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
