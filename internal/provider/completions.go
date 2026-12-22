package provider

import (
	"context"
	"encoding/json"
	"errors"
	"larik-rook/internal/telemetry"
	"sort"
	"strings"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

// Completions speaks the OpenAI Chat Completions API (OpenRouter, Groq, local gateways, ...). Transcript items
// are chat messages in native JSON; the system prompt is added at send time and is not stored.
type Completions struct {
	Client          openai.Client
	Model           string
	ReasoningEffort string
	MaxOutputTokens *int
	Extra           map[string]any
	Token           func(ctx context.Context, force bool) (string, error)
}

// NewCompletions builds a provider for baseURL with a static key.
func NewCompletions(baseURL, key, model string, opts ...option.RequestOption) *Completions {
	all := append([]option.RequestOption{option.WithBaseURL(baseURL), option.WithAPIKey(key),
		option.WithMaxRetries(0), option.WithMiddleware(observeHTTP)}, opts...)
	return &Completions{Client: openai.NewClient(all...), Model: model}
}

func (p *Completions) User(text string) Item {
	b, _ := json.Marshal(map[string]any{"role": "user", "content": text})
	return b
}

func (p *Completions) UserImages(text string, imgs []Image) Item {
	c := []map[string]any{{"type": "text", "text": text}}
	for _, im := range imgs {
		c = append(c, map[string]any{"type": "image_url", "image_url": map[string]string{"url": dataURL(im)}})
	}
	b, _ := json.Marshal(map[string]any{"role": "user", "content": c})
	return b
}

func (p *Completions) ToolResult(callID, text string) Item {
	b, _ := json.Marshal(map[string]any{"role": "tool", "tool_call_id": callID, "content": text})
	return b
}

func (p *Completions) body(req Request) ([]byte, error) {
	msgs := []Item{}
	if req.Instructions != "" {
		sys, _ := json.Marshal(map[string]any{"role": "system", "content": req.Instructions})
		msgs = append(msgs, sys)
	}
	msgs = append(msgs, req.Items...)
	tools := make([]map[string]any, 0, len(req.Tools))
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.Parameters}})
	}
	body := map[string]any{"model": p.Model, "messages": msgs, "tools": tools, "stream": true,
		"stream_options": map[string]any{"include_usage": true}}
	if p.ReasoningEffort != "" {
		body["reasoning_effort"] = p.ReasoningEffort
	}
	if p.MaxOutputTokens != nil {
		body["max_completion_tokens"] = *p.MaxOutputTokens
	}
	for k, v := range p.Extra {
		body[k] = v
	}
	return json.Marshal(body)
}

// Send streams one completion and assembles the assistant message from the deltas.
func (p *Completions) Send(ctx context.Context, req Request, onText func(string)) (*Response, error) {
	prepareDone := telemetry.Start(ctx, "request_prepare")
	b, err := p.body(req)
	prepareDone(err)
	if err != nil {
		return nil, err
	}
	opts := []option.RequestOption{option.WithRequestBody("application/json", b)}
	if p.Token != nil {
		authDone := telemetry.Start(ctx, "auth")
		tok, err := p.Token(ctx, false)
		authDone(err)
		if err != nil {
			return nil, err
		}
		opts = append(opts, option.WithAPIKey(tok))
	}
	stream := p.Client.Chat.Completions.NewStreaming(ctx, openai.ChatCompletionNewParams{}, opts...)
	defer stream.Close()
	var text, refusal strings.Builder
	var finish string
	type callBuilder struct {
		id         string
		name, args strings.Builder
	}
	calls := map[int]*callBuilder{}
	var usage Usage
	for stream.Next() {
		EventActivity(ctx)
		var ch struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Refusal   string `json:"refusal"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name, Arguments string
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				Prompt     int `json:"prompt_tokens"`
				Completion int `json:"completion_tokens"`
				Details    struct {
					Cached int `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(stream.Current().RawJSON()), &ch) != nil {
			continue
		}
		if ch.Usage != nil {
			usage = Usage{Input: ch.Usage.Prompt, Cached: ch.Usage.Details.Cached, Output: ch.Usage.Completion}
		}
		for _, c := range ch.Choices {
			text.WriteString(c.Delta.Content)
			refusal.WriteString(c.Delta.Refusal)
			if c.Delta.Content != "" && onText != nil {
				onText(c.Delta.Content)
			}
			if c.FinishReason != "" {
				finish = c.FinishReason
			}
			for _, tc := range c.Delta.ToolCalls {
				cl := calls[tc.Index]
				if cl == nil {
					cl = &callBuilder{}
					calls[tc.Index] = cl
				}
				if tc.ID != "" {
					cl.id = tc.ID
				}
				cl.name.WriteString(tc.Function.Name)
				cl.args.WriteString(tc.Function.Arguments)
			}
		}
	}
	if err := stream.Err(); err != nil {
		var ae *openai.Error
		if errors.As(err, &ae) {
			return nil, &Error{Status: ae.StatusCode, Body: ae.RawJSON(), RetryAfter: retryAfter(ae.Response)}
		}
		return nil, err
	}
	if finish == "" {
		return nil, errors.New("the stream ended without a finish reason")
	}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	msg := map[string]any{"role": "assistant"}
	if text.Len() > 0 {
		msg["content"] = text.String()
	}
	out := &Response{Reply: text.String(), Usage: usage, Incomplete: finish == "length", Refusal: refusal.String()}
	var tcs []map[string]any
	for _, i := range idx {
		builder := calls[i]
		c := Call{ID: builder.id, Name: builder.name.String(), Arguments: builder.args.String()}
		if strings.TrimSpace(c.Arguments) == "" {
			c.Arguments = "{}"
		}
		out.Calls = append(out.Calls, c)
		tcs = append(tcs, map[string]any{"id": c.ID, "type": "function",
			"function": map[string]any{"name": c.Name, "arguments": c.Arguments}})
	}
	if tcs != nil {
		msg["tool_calls"] = tcs
	}
	if text.Len() == 0 && tcs == nil { // some APIs reject an assistant message with neither
		msg["content"] = ""
	}
	raw, _ := json.Marshal(msg)
	out.Items = []Item{raw}
	return out, nil
}

func (p *Completions) Text(it Item) (string, string) {
	var m struct {
		Role    string
		Content any
	}
	if json.Unmarshal(it, &m) != nil || (m.Role != "user" && m.Role != "assistant") {
		return "", ""
	}
	text, _ := m.Content.(string)
	if parts, ok := m.Content.([]any); ok { // a message with images: its text parts
		for _, x := range parts {
			if pm, ok := x.(map[string]any); ok && pm["type"] == "text" {
				t, _ := pm["text"].(string)
				text += t
			}
		}
	}
	if text == "" || harnessLine(text) {
		return "", ""
	}
	return m.Role, text
}

func (p *Completions) Shape(it Item) Shape {
	var m struct {
		Role       string
		ToolCallID string `json:"tool_call_id"`
		ToolCalls  []struct{ ID string }
	}
	_ = json.Unmarshal(it, &m)
	switch m.Role {
	case "user":
		return Shape{Kind: KindUser}
	case "tool":
		return Shape{Kind: KindResult, Results: []string{m.ToolCallID}}
	case "assistant":
		sh := Shape{Kind: KindAssistant}
		for _, c := range m.ToolCalls {
			sh.Calls = append(sh.Calls, c.ID)
		}
		return sh
	}
	return Shape{Kind: KindOther}
}
