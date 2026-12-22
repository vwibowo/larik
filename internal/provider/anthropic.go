package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"larik-rook/internal/telemetry"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// Anthropic speaks the Messages API. Items are messages in native JSON; consecutive user items (a tool result
// followed by the meter line) are merged by the API, so the transcript can stay a flat list.
type Anthropic struct {
	Client    anthropic.Client
	Model     string
	MaxTokens int
	Extra     map[string]any // e.g. {"thinking": {...}}
}

// NewAnthropic builds a provider for baseURL (default api.anthropic.com).
func NewAnthropic(baseURL, key, model string, opts ...option.RequestOption) *Anthropic {
	all := []option.RequestOption{option.WithAPIKey(key), option.WithMaxRetries(0), option.WithMiddleware(observeHTTP)} // the agent owns retries
	if baseURL != "" {
		all = append(all, option.WithBaseURL(baseURL))
	}
	return &Anthropic{Client: anthropic.NewClient(append(all, opts...)...), Model: model, MaxTokens: 32000}
}

func (p *Anthropic) User(text string) Item {
	b, _ := json.Marshal(map[string]any{"role": "user", "content": []map[string]any{{"type": "text", "text": text}}})
	return b
}

func (p *Anthropic) UserImages(text string, imgs []Image) Item {
	c := []map[string]any{}
	for _, im := range imgs { // images before the text, as Anthropic recommends
		c = append(c, map[string]any{"type": "image", "source": map[string]string{
			"type": "base64", "media_type": im.MIME, "data": base64.StdEncoding.EncodeToString(im.Data)}})
	}
	c = append(c, map[string]any{"type": "text", "text": text})
	b, _ := json.Marshal(map[string]any{"role": "user", "content": c})
	return b
}

func (p *Anthropic) ToolResult(callID, text string) Item {
	b, _ := json.Marshal(map[string]any{"role": "user", "content": []map[string]any{
		{"type": "tool_result", "tool_use_id": callID, "content": text}}})
	return b
}

// withCache marks the last content block of the last message as a cache breakpoint, on a copy.
func withCache(items []Item) []Item {
	out := append([]Item(nil), items...)
	if len(out) == 0 {
		return out
	}
	var m struct {
		Role    string           `json:"role"`
		Content []map[string]any `json:"content"`
	}
	if json.Unmarshal(out[len(out)-1], &m) != nil || len(m.Content) == 0 {
		return out
	}
	m.Content[len(m.Content)-1]["cache_control"] = map[string]any{"type": "ephemeral"}
	if b, err := json.Marshal(m); err == nil {
		out[len(out)-1] = b
	}
	return out
}

func (p *Anthropic) body(req Request) ([]byte, error) {
	tools := make([]map[string]any, 0, len(req.Tools))
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": t.Parameters})
	}
	body := map[string]any{"model": p.Model, "max_tokens": p.MaxTokens, "stream": true, "tools": tools,
		"system":   []map[string]any{{"type": "text", "text": req.Instructions, "cache_control": map[string]any{"type": "ephemeral"}}},
		"messages": withCache(req.Items)}
	for k, v := range p.Extra {
		body[k] = v
	}
	return json.Marshal(body)
}

type anthUsage struct {
	Input, Output, CacheRead, CacheWrite int
}

func (p *Anthropic) Send(ctx context.Context, req Request, onText func(string)) (*Response, error) {
	prepareDone := telemetry.Start(ctx, "request_prepare")
	b, err := p.body(req)
	prepareDone(err)
	if err != nil {
		return nil, err
	}
	stream := p.Client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{},
		option.WithRequestBody("application/json", b))
	defer stream.Close()
	var blocks []map[string]any
	partial := map[int]*strings.Builder{}
	textParts, thinkingParts := map[int]*strings.Builder{}, map[int]*strings.Builder{} // tool_use input JSON arrives in pieces
	var u anthUsage
	stop := ""
	for stream.Next() {
		EventActivity(ctx)
		var ev struct {
			Type       string `json:"type"`
			Index      int    `json:"index"`
			RawMessage struct {
				Usage struct {
					Input  int `json:"input_tokens"`
					Output int `json:"output_tokens"`
					Read   int `json:"cache_read_input_tokens"`
					Write  int `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Block map[string]any `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				PartialJSON string `json:"partial_json"`
				Thinking    string `json:"thinking"`
				Signature   string `json:"signature"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage struct {
				Output int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(stream.Current().RawJSON()), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "message_start":
			mu := ev.RawMessage.Usage
			u = anthUsage{Input: mu.Input, Output: mu.Output, CacheRead: mu.Read, CacheWrite: mu.Write}
		case "content_block_start":
			for len(blocks) <= ev.Index {
				blocks = append(blocks, nil)
			}
			blocks[ev.Index] = ev.Block
			if ev.Block["type"] == "tool_use" {
				partial[ev.Index] = &strings.Builder{}
			}
		case "content_block_delta":
			if ev.Index >= len(blocks) || blocks[ev.Index] == nil {
				continue
			}
			bl := blocks[ev.Index]
			switch ev.Delta.Type {
			case "text_delta":
				builder := textParts[ev.Index]
				if builder == nil {
					builder = &strings.Builder{}
					initial, _ := bl["text"].(string)
					builder.WriteString(initial)
					textParts[ev.Index] = builder
				}
				builder.WriteString(ev.Delta.Text)
				if onText != nil {
					onText(ev.Delta.Text)
				}
			case "input_json_delta":
				if builder, ok := partial[ev.Index]; ok { // only a tool_use block takes input
					builder.WriteString(ev.Delta.PartialJSON)
				}
			case "thinking_delta":
				builder := thinkingParts[ev.Index]
				if builder == nil {
					builder = &strings.Builder{}
					initial, _ := bl["thinking"].(string)
					builder.WriteString(initial)
					thinkingParts[ev.Index] = builder
				}
				builder.WriteString(ev.Delta.Thinking)
			case "signature_delta":
				bl["signature"] = ev.Delta.Signature
			}
		case "message_delta":
			stop = ev.Delta.StopReason
			u.Output = ev.Usage.Output
		}
	}
	if err := stream.Err(); err != nil {
		var ae *anthropic.Error
		if errors.As(err, &ae) {
			return nil, &Error{Status: ae.StatusCode, Body: ae.RawJSON(), RetryAfter: retryAfter(ae.Response)}
		}
		return nil, err
	}
	if stop == "" {
		return nil, errors.New("the stream ended without a stop reason")
	}
	out := &Response{Incomplete: stop == "max_tokens", Refusal: map[bool]string{true: "refusal"}[stop == "refusal"]}
	var reply strings.Builder
	for i, bl := range blocks {
		if bl == nil {
			continue
		}
		if b := textParts[i]; b != nil {
			bl["text"] = b.String()
		}
		if b := thinkingParts[i]; b != nil {
			bl["thinking"] = b.String()
		}
		switch bl["type"] {
		case "tool_use":
			args := strings.TrimSpace(partial[i].String())
			if args == "" {
				args = "{}"
			}
			var in any
			if json.Unmarshal([]byte(args), &in) != nil {
				in = map[string]any{}
			}
			bl["input"] = in
			id, _ := bl["id"].(string)
			name, _ := bl["name"].(string)
			out.Calls = append(out.Calls, Call{ID: id, Name: name, Arguments: args})
		case "text":
			s, _ := bl["text"].(string)
			reply.WriteString(s)
		}
	}
	out.Reply = reply.String()
	kept := blocks[:0]
	for _, bl := range blocks {
		if bl != nil {
			kept = append(kept, bl)
		}
	}
	raw, _ := json.Marshal(map[string]any{"role": "assistant", "content": kept})
	out.Items = []Item{raw}
	// Anthropic reports the uncached remainder as input_tokens: the context is the sum of all three.
	out.Usage = Usage{Input: u.Input + u.CacheRead + u.CacheWrite, Cached: u.CacheRead, CacheWrite: u.CacheWrite, Output: u.Output}
	return out, nil
}

func (p *Anthropic) Text(it Item) (string, string) {
	var m struct {
		Role    string
		Content []struct{ Type, Text string }
	}
	if json.Unmarshal(it, &m) != nil || (m.Role != "user" && m.Role != "assistant") {
		return "", ""
	}
	var b strings.Builder
	for _, c := range m.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	if b.Len() == 0 || harnessLine(b.String()) {
		return "", ""
	}
	return m.Role, b.String()
}

func (p *Anthropic) Shape(it Item) Shape {
	var m struct {
		Role    string
		Content []struct {
			Type      string
			ID        string `json:"id"`
			ToolUseID string `json:"tool_use_id"`
		}
	}
	_ = json.Unmarshal(it, &m)
	sh := Shape{}
	for _, c := range m.Content {
		switch c.Type {
		case "tool_use":
			sh.Calls = append(sh.Calls, c.ID)
		case "tool_result":
			sh.Results = append(sh.Results, c.ToolUseID)
		}
	}
	switch {
	case m.Role == "assistant":
		sh.Kind = KindAssistant
	case len(sh.Results) > 0:
		sh.Kind = KindResult
	case m.Role == "user":
		sh.Kind = KindUser
	default:
		sh.Kind = KindOther
	}
	return sh
}
