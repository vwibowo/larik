package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"larik/internal/acp"
)

// ACP is a provider that hands each turn to an Agent Client Protocol agent (`agy acp`). The agent runs its own
// loop and tools; Send returns its final reply and no tool calls, so the harness loop ends the turn after one call.
//
// Transcript items are {"role":"user"|"assistant","text":...,"images":[...]}: the agent keeps its own history, this
// copy is for showing, resuming and undoing.
type ACP struct {
	Command string
	Args    []string
	Env     map[string]string
	environ []string // the environment the agent starts with; nil inherits the person's own (see SetEnviron)
	Dir     string   // working folder the agent works in
	Model   string   // model id to select; "" keeps the agent's own choice
	// Permission decides requests: "ask" (the Observer's Ask; deny without one), "allow" or "deny".
	Permission string

	mu      sync.Mutex // serializes Send and guards the session state below
	client  *acp.Client
	info    *acp.Info
	sid     string
	models  []acp.Model
	current string
	dir     string // the larik session's folder, where acp_session.json lives
	fresh   bool   // the agent's conversation was just created: it has not seen this session's earlier messages

	window atomic.Int64 // the agent's context size, from its usage updates
	denied atomic.Int32 // permission requests refused during the current turn

	hmu    sync.Mutex // guards what the client's goroutines read: the observer and the reply being streamed
	obs    Observer
	cur    strings.Builder
	stream func(string)
}

func (p *ACP) observer() Observer { p.hmu.Lock(); defer p.hmu.Unlock(); return p.obs }

// Delegating marks the provider as running its own tools.
func (p *ACP) Delegating() bool { return true }

// SetEnviron sets the environment the agent process starts with (nil: inherit); it applies when the process starts.
func (p *ACP) SetEnviron(env []string) { p.mu.Lock(); p.environ = env; p.mu.Unlock() }

// SetObserver sets what the person sees and decides.
func (p *ACP) SetObserver(o Observer) { p.hmu.Lock(); p.obs = o; p.hmu.Unlock() }

// BindSession points the provider at a larik session; the agent conversation is looked up from its folder.
func (p *ACP) BindSession(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dir != dir {
		p.dir, p.sid = dir, ""
		p.window.Store(0)
	}
}

// ContextWindow is the agent's context size once it has said (0 before).
func (p *ACP) ContextWindow() int { return int(p.window.Load()) }

// Close ends the agent process.
func (p *ACP) Close() {
	p.mu.Lock()
	c := p.client
	p.client, p.sid = nil, ""
	p.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

// User makes a user message.
func (p *ACP) User(text string) Item { return delUser(text) }

// UserImages makes a user message with pictures.
func (p *ACP) UserImages(text string, imgs []Image) Item { return delUserImages(text, imgs) }

// ToolResult is unused: the agent keeps its tool results to itself.
func (p *ACP) ToolResult(callID, text string) Item { return delUser(text) }

// Text is the visible text of an item.
func (p *ACP) Text(item Item) (string, string) { return delText(item) }

// Shape classifies an item.
func (p *ACP) Shape(item Item) Shape { return delShape(item) }

type acpSessionFile struct {
	SessionID string `json:"session_id"`
}

const acpSessionName = "acp_session.json"

// ensure starts the agent and opens or resumes its conversation for the bound session.
func (p *ACP) ensure(ctx context.Context) error {
	if p.sid != "" {
		return nil
	}
	if p.client == nil {
		c, err := acp.Start(p.Command, p.Args, p.Dir, p.environ, p.Env)
		if err != nil {
			return err
		}
		c.OnUpdate, c.Ask = p.onUpdate, p.ask
		info, err := c.Initialize(ctx)
		if err != nil {
			c.Close()
			return err
		}
		p.client, p.info = c, info
	}
	var s *acp.Session
	var saved acpSessionFile
	if p.dir != "" {
		if b, err := os.ReadFile(filepath.Join(p.dir, acpSessionName)); err == nil {
			_ = json.Unmarshal(b, &saved)
		}
	}
	if saved.SessionID != "" {
		var err error
		if s, err = p.client.ResumeSession(ctx, saved.SessionID, p.Dir); err != nil {
			if errors.Is(err, acp.ErrClosed) {
				p.client.Close()
				p.client, p.sid = nil, ""
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if n := p.observer().Notice; n != nil {
				n("the agent no longer has this conversation (" + err.Error() + "); it starts a new one without the earlier history")
			}
			s = nil
		}
	}
	created := false
	if s == nil {
		created = true
		var err error
		if s, err = p.client.NewSession(ctx, p.Dir); err != nil {
			if errors.Is(err, acp.ErrClosed) {
				p.client.Close()
				p.client, p.sid = nil, ""
				return err
			}
			var re *acp.RPCError
			if errors.As(err, &re) && re.Code == -32000 {
				return fmt.Errorf("the agent is not signed in (%s); run it once yourself to sign in", re.Message)
			}
			return err
		}
	}
	current := s.Current
	if p.Model != "" && p.Model != current {
		if err := p.client.SetModel(ctx, s.ID, p.Model); err != nil {
			if errors.Is(err, acp.ErrClosed) {
				p.client.Close()
				p.client, p.sid = nil, ""
				return err
			}
			return fmt.Errorf("could not select model %s: %w", p.Model, err)
		}
		current = p.Model
	}
	p.sid, p.models, p.current = s.ID, s.Models, current
	p.fresh = created
	if p.dir != "" {
		b, _ := json.Marshal(acpSessionFile{SessionID: s.ID})
		if err := os.WriteFile(filepath.Join(p.dir, acpSessionName), b, 0o600); err != nil {
			p.sid = ""
			return err
		}
	}
	return nil
}

// ModelList lists what the agent offers and the one in use.
func (p *ACP) ModelList(ctx context.Context) ([]ModelChoice, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensure(ctx); err != nil {
		return nil, "", err
	}
	var out []ModelChoice
	for _, m := range p.models {
		out = append(out, ModelChoice{m.ID, m.Name})
	}
	return out, p.current, nil
}

// UseModel selects a model for this and later turns.
func (p *ACP) UseModel(ctx context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Model = id
	if p.sid == "" {
		return nil // applied when the conversation opens
	}
	if err := p.client.SetModel(ctx, p.sid, id); err != nil {
		return err
	}
	p.current = id
	return nil
}

// onUpdate runs on the client's reading goroutine; it must not block, and it must not take p.mu (Send holds it).
func (p *ACP) onUpdate(sid string, u acp.Update) {
	switch u.Kind {
	case "agent_message_chunk":
		p.hmu.Lock()
		p.cur.WriteString(u.Text)
		f := p.stream
		p.hmu.Unlock()
		if f != nil {
			f(u.Text)
		}
	case "usage_update":
		if u.Size > 0 {
			p.window.Store(int64(u.Size))
		}
	case "tool_call":
		if f := p.observer().ToolEvent; f != nil {
			f(ToolEvent{ID: u.ToolCallID, Name: u.ToolKind, Command: u.Title, Description: u.Name, State: "running"})
		}
		if f := p.observer().ToolStart; f != nil {
			f(u.Title, u.Name)
		}
	case "tool_call_update":
		if f := p.observer().ToolEvent; f != nil && (u.Status == "completed" || u.Status == "failed") {
			f(ToolEvent{ID: u.ToolCallID, State: u.Status, Result: u.Title})
		}
		if f := p.observer().ToolEnd; f != nil && (u.Status == "completed" || u.Status == "failed") {
			f(u.Status + ": " + u.Title)
		}
	}
}

func (p *ACP) ask(ctx context.Context, perm acp.Permission) bool {
	allow := false
	switch p.Permission {
	case "allow":
		allow = true
	case "ask":
		if f := p.observer().Ask; f != nil {
			allow = f(ctx, perm.Title)
		}
	}
	if !allow {
		p.denied.Add(1)
	}
	return allow
}

// Send gives the agent the user messages since its last reply and returns what it answered.
func (p *ACP) Send(ctx context.Context, req Request, onText func(string)) (*Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensure(ctx); err != nil {
		return nil, err
	}
	start := delStart(req.Items)
	texts, imgs := delPrompt(req.Items[start:])
	var blocks []acp.Block
	if len(imgs) > 0 {
		if p.info != nil && p.info.Images {
			for _, im := range imgs {
				blocks = append(blocks, acp.Image(im.MIME, base64.StdEncoding.EncodeToString(im.Data)))
			}
		} else if n := p.observer().Notice; n != nil {
			n("the agent does not accept images; image attachments were omitted")
		}
	}
	if len(texts) == 0 && len(blocks) == 0 {
		return nil, errors.New("nothing to send to the agent")
	}
	if p.fresh {
		p.fresh = false
		if recap := delRecap(req.Items[:start]); recap != "" {
			texts = append([]string{recap}, texts...)
			if n := p.observer().Notice; n != nil {
				n("the agent starts a new conversation here; it is given a recap of the earlier messages, not its own memory of them")
			}
		}
	}
	blocks = append([]acp.Block{acp.Text(strings.Join(texts, "\n\n"))}, blocks...)
	p.denied.Store(0)
	p.hmu.Lock()
	p.cur.Reset()
	p.stream = onText
	p.hmu.Unlock()
	res, err := p.client.Prompt(ctx, p.sid, blocks)
	p.hmu.Lock()
	reply := p.cur.String()
	p.stream = nil
	p.hmu.Unlock()
	if err != nil {
		if errors.Is(err, acp.ErrClosed) { // the agent died: the next turn starts it again and resumes the conversation
			p.client.Close()
			p.client, p.sid = nil, ""
		}
		return nil, err
	}
	if res.StopReason == "refusal" {
		return &Response{Refusal: strings.TrimSpace(reply + " (the agent refused)")}, nil
	}
	if res.StopReason != "end_turn" && res.StopReason != "cancelled" {
		reply += "\n[the agent stopped: " + res.StopReason + "]"
	}
	if strings.TrimSpace(reply) == "" {
		reply = "(the agent made no text reply; see its tool activity above)"
		if n := p.denied.Load(); n > 0 {
			reply = fmt.Sprintf("(the agent made no text reply; %d of its requests were denied)", n)
		}
	}
	u := res.Usage
	return &Response{
		Items: []Item{delAssistant(reply)},
		Reply: reply,
		// The agent's input count leaves out what it read from its cache; the harness counts it in.
		Usage: Usage{Input: u.InputTokens + u.CachedReadTokens, Cached: u.CachedReadTokens, CacheWrite: u.CachedWriteTokens, Output: u.OutputTokens},
	}, nil
}
