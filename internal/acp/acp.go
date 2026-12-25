// Package acp is a small Agent Client Protocol client: JSON-RPC 2.0 over the stdio of an agent process such as
// `agy acp`. The agent runs its own loop and tools; this side starts it, sends prompts, streams what it says and
// answers its permission requests.
package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Protocol is the ACP version spoken.
const Protocol = 1

// RPCError is an error answer from the agent.
type RPCError struct {
	Code    int
	Message string
}

func (e *RPCError) Error() string { return e.Message }

// ErrClosed means the agent process ended.
var ErrClosed = errors.New("the agent process ended")

// Update is one session/update notification, flattened to the fields this client uses.
type Update struct {
	Kind string // sessionUpdate: agent_message_chunk, tool_call, tool_call_update, usage_update, session_info_update, ...
	Text string // agent_message_chunk, agent_thought_chunk: the text
	// tool_call and tool_call_update
	ToolCallID string
	Name       string
	Title      string
	ToolKind   string // execute, edit, read, ...
	Status     string // pending, in_progress, completed, failed
	RawInput   json.RawMessage
	// usage_update
	Used, Size int
}

// Permission is a request to run a tool, to be answered allow or deny.
type Permission struct {
	SessionID string
	Title     string // the command or action, as the agent describes it
	ToolKind  string
	Options   []PermissionOption
}

// PermissionOption is one answer the agent offers.
type PermissionOption struct{ ID, Name, Kind string }

// Usage is the token accounting of one prompt. InputTokens does not include CachedRead.
type Usage struct {
	InputTokens, OutputTokens, CachedReadTokens, CachedWriteTokens, ThoughtTokens, TotalTokens int
}

// PromptResult is how a prompt ended.
type PromptResult struct {
	StopReason string // end_turn, cancelled, max_tokens, refusal, ...
	Usage      Usage
}

// Model is a model the agent offers.
type Model struct{ ID, Name string }

// Session is what session/new and session/resume return.
type Session struct {
	ID      string
	Models  []Model
	Current string // the current model id
}

// Block is one piece of a prompt.
type Block map[string]any

// Text is a text block.
func Text(s string) Block { return Block{"type": "text", "text": s} }

// Image is an image block (data is base64).
func Image(mime, b64 string) Block { return Block{"type": "image", "mimeType": mime, "data": b64} }

// Info is what initialize returned.
type Info struct {
	Name, Version string
	Images        bool
	AuthMethods   []string
}

// Client talks to one agent process.
type Client struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	wmu    sync.Mutex
	mu     sync.Mutex
	n      int
	wait   map[int]chan reply
	done   chan struct{}
	stderr bytes.Buffer
	reaped sync.Once

	// OnUpdate receives session updates in order, from the reading goroutine: it must not block.
	OnUpdate func(sessionID string, u Update)
	// Ask answers permission requests; nil denies. It may block, and it is called on its own goroutine.
	Ask func(ctx context.Context, p Permission) bool
}

type reply struct {
	result json.RawMessage
	err    error
}

// Start launches the agent process in dir and returns a client for it. Call Initialize next. base is the
// environment it starts with (nil: this process's own); env is added to it.
func Start(command string, args []string, dir string, base []string, env map[string]string) (*Client, error) {
	c := &Client{wait: map[int]chan reply{}, done: make(chan struct{})}
	cmd := exec.Command(command, args...)
	cmd.Dir = dir
	cmd.Env = baseEnv(base)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = &tail{c: c}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start %q: %w", command, err)
	}
	c.cmd, c.in = cmd, in
	go c.read(out)
	return c, nil
}

// baseEnv is a copy of base, or this process's environment when base is nil.
func baseEnv(base []string) []string {
	if base == nil {
		return os.Environ()
	}
	return append([]string(nil), base...)
}

type tail struct{ c *Client }

func (t *tail) Write(p []byte) (int, error) {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	if t.c.stderr.Len() < 8192 {
		t.c.stderr.Write(p)
	}
	return len(p), nil
}

// Said is what the agent printed on stderr (the start of it), for error messages.
func (c *Client) Said() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := strings.TrimSpace(c.stderr.String())
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

type wire struct {
	ID     *json.RawMessage `json:"id,omitempty"`
	Method string           `json:"method,omitempty"`
	Params json.RawMessage  `json:"params,omitempty"`
	Result json.RawMessage  `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *Client) read(out io.Reader) {
	defer func() {
		c.reaped.Do(func() { _ = c.cmd.Wait() }) // joins the stderr copy, so Said() is complete when the end is reported
		close(c.done)
		c.mu.Lock()
		for id, ch := range c.wait {
			ch <- reply{err: ErrClosed}
			delete(c.wait, id)
		}
		c.mu.Unlock()
	}()
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m wire
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue // a log line on stdout
		}
		switch {
		case m.Method != "" && m.ID != nil:
			go c.serve(m)
		case m.Method != "":
			if m.Method == "session/update" && c.OnUpdate != nil {
				sid, u := decodeUpdate(m.Params)
				c.OnUpdate(sid, u)
			}
		case m.ID != nil:
			var id int
			if json.Unmarshal(*m.ID, &id) != nil {
				continue
			}
			c.mu.Lock()
			ch := c.wait[id]
			delete(c.wait, id)
			c.mu.Unlock()
			if ch == nil {
				continue
			}
			if m.Error != nil {
				ch <- reply{err: &RPCError{m.Error.Code, m.Error.Message}}
			} else {
				ch <- reply{result: m.Result}
			}
		}
	}
	if err := sc.Err(); err != nil {
		c.mu.Lock()
		if c.stderr.Len() == 0 {
			fmt.Fprintf(&c.stderr, "stdout scan error: %v", err)
		}
		c.mu.Unlock()
	}
}

func decodeUpdate(params json.RawMessage) (string, Update) {
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind       string          `json:"sessionUpdate"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"toolCallId"`
			Name       string          `json:"name"`
			Title      string          `json:"title"`
			ToolKind   string          `json:"kind"`
			Status     string          `json:"status"`
			RawInput   json.RawMessage `json:"rawInput"`
			Used       int             `json:"used"`
			Size       int             `json:"size"`
		} `json:"update"`
	}
	_ = json.Unmarshal(params, &p)
	u := p.Update
	out := Update{Kind: u.Kind, ToolCallID: u.ToolCallID, Name: u.Name, Title: u.Title, ToolKind: u.ToolKind,
		Status: u.Status, RawInput: u.RawInput, Used: u.Used, Size: u.Size}
	var content struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(u.Content, &content) == nil && content.Type == "text" {
		out.Text = content.Text
	}
	return p.SessionID, out
}

// serve answers a request the agent made of this client.
func (c *Client) serve(m wire) {
	answer := func(result any, rpcErr *RPCError) {
		o := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		if rpcErr != nil {
			o["error"] = map[string]any{"code": rpcErr.Code, "message": rpcErr.Message}
		} else {
			o["result"] = result
		}
		_ = c.write(o)
	}
	if m.Method != "session/request_permission" {
		answer(nil, &RPCError{-32601, "not supported by this client"})
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			Title string `json:"title"`
			Kind  string `json:"kind"`
		} `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(m.Params, &p)
	req := Permission{SessionID: p.SessionID, Title: p.ToolCall.Title, ToolKind: p.ToolCall.Kind}
	for _, o := range p.Options {
		req.Options = append(req.Options, PermissionOption{o.ID, o.Name, o.Kind})
	}
	allow := false
	if c.Ask != nil {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-c.done:
				cancel()
			case <-ctx.Done():
			}
		}()
		allow = c.Ask(ctx, req)
		cancel()
	}
	want := "reject_once"
	if allow {
		want = "allow_once"
	}
	for _, o := range req.Options {
		if o.Kind == want {
			answer(map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": o.ID}}, nil)
			return
		}
	}
	answer(map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil)
}

func (c *Client) write(o any) error {
	b, _ := json.Marshal(o)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.in.Write(append(b, '\n'))
	return err
}

// Call sends a request and waits for its answer.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	ch := make(chan reply, 1)
	c.mu.Lock()
	c.n++
	id := c.n
	c.wait[id] = ch
	c.mu.Unlock()
	werr := make(chan error, 1)
	go func() { // a write to an agent that stopped reading must not hold the call past its context
		werr <- c.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	}()
	for {
		select {
		case err := <-werr:
			if err != nil {
				c.forget(id)
				return nil, c.closed(err)
			}
			werr = nil
		case r := <-ch:
			if r.err == ErrClosed {
				return nil, c.closed(nil)
			}
			return r.result, r.err
		case <-ctx.Done():
			c.forget(id)
			return nil, ctx.Err()
		}
	}
}

func (c *Client) forget(id int) {
	c.mu.Lock()
	delete(c.wait, id)
	c.mu.Unlock()
}

func (c *Client) closed(err error) error {
	if s := c.Said(); s != "" {
		return fmt.Errorf("%w: %s", ErrClosed, s)
	}
	if err != nil {
		return fmt.Errorf("%w (%v)", ErrClosed, err)
	}
	return ErrClosed
}

// Notify sends a notification.
func (c *Client) Notify(method string, params any) error {
	return c.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// Initialize negotiates the protocol. This client offers no file or terminal methods: agents that have their own
// tools (agy) use those.
func (c *Client) Initialize(ctx context.Context) (*Info, error) {
	raw, err := c.Call(ctx, "initialize", map[string]any{"protocolVersion": Protocol,
		"clientCapabilities": map[string]any{}, "clientInfo": map[string]any{"name": "larik", "version": "0"}})
	if err != nil {
		return nil, err
	}
	var r struct {
		AgentInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"agentInfo"`
		AgentCapabilities struct {
			PromptCapabilities struct {
				Image bool `json:"image"`
			} `json:"promptCapabilities"`
		} `json:"agentCapabilities"`
		AuthMethods []struct {
			ID string `json:"id"`
		} `json:"authMethods"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	info := &Info{Name: r.AgentInfo.Name, Version: r.AgentInfo.Version, Images: r.AgentCapabilities.PromptCapabilities.Image}
	for _, a := range r.AuthMethods {
		info.AuthMethods = append(info.AuthMethods, a.ID)
	}
	return info, nil
}

func decodeSession(raw json.RawMessage, fallbackID string) (*Session, error) {
	var r struct {
		SessionID string `json:"sessionId"`
		Models    struct {
			Available []struct {
				ID   string `json:"modelId"`
				Name string `json:"name"`
			} `json:"availableModels"`
			Current string `json:"currentModelId"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	s := &Session{ID: r.SessionID, Current: r.Models.Current}
	if s.ID == "" {
		s.ID = fallbackID
	}
	for _, m := range r.Models.Available {
		s.Models = append(s.Models, Model{m.ID, m.Name})
	}
	return s, nil
}

// NewSession starts a conversation in cwd.
func (c *Client) NewSession(ctx context.Context, cwd string) (*Session, error) {
	raw, err := c.Call(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	if err != nil {
		return nil, err
	}
	return decodeSession(raw, "")
}

// ResumeSession reopens a conversation without replaying it. Any error means the agent no longer has it.
func (c *Client) ResumeSession(ctx context.Context, id, cwd string) (*Session, error) {
	raw, err := c.Call(ctx, "session/resume", map[string]any{"sessionId": id, "cwd": cwd, "mcpServers": []any{}})
	if err != nil {
		return nil, err
	}
	return decodeSession(raw, id)
}

// SetModel selects a model of the session.
func (c *Client) SetModel(ctx context.Context, sid, model string) error {
	_, err := c.Call(ctx, "session/set_model", map[string]any{"sessionId": sid, "modelId": model})
	return err
}

// Prompt sends a user message and waits until the agent's turn ends. When ctx ends first, the agent is asked to
// cancel and given a moment to say so; the error is then ctx's.
func (c *Client) Prompt(ctx context.Context, sid string, blocks []Block) (*PromptResult, error) {
	pctx, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	cancelled := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			// Closed before the agent hears of it: its reply, ending the
			// call, must find the prompt cancelled.
			close(cancelled)
			_ = c.Notify("session/cancel", map[string]any{"sessionId": sid})
			select { // the agent ends the turn with stopReason cancelled; do not wait forever for it
			case <-time.After(5 * time.Second):
				stop()
			case <-pctx.Done():
			}
		case <-pctx.Done():
		}
	}()
	raw, err := c.Call(pctx, "session/prompt", map[string]any{"sessionId": sid, "prompt": blocks})
	select {
	case <-cancelled:
		if err == nil || errors.Is(err, context.Canceled) {
			return nil, ctx.Err()
		}
	default:
	}
	if err != nil {
		return nil, err
	}
	var r struct {
		StopReason string `json:"stopReason"`
		Usage      Usage  `json:"usage"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &PromptResult{StopReason: r.StopReason, Usage: r.Usage}, nil
}

// Close ends the agent process.
func (c *Client) Close() {
	_ = c.in.Close()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
	}
	c.reaped.Do(func() { _ = c.cmd.Wait() })
}
