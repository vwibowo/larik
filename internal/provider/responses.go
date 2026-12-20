package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"larik-rook/internal/telemetry"
	"strings"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/responses"
)

// Responses speaks the OpenAI Responses API through openai-go. The request body is built as raw JSON so
// transcript items go out exactly as stored, which is what lets the model edit transcript.json.
type Responses struct {
	Client          openai.Client
	Model           string
	ReasoningEffort string
	MaxOutputTokens *int
	Extra           map[string]any
	// Token supplies the bearer per call (nil: the client's static key). force asks for a refresh after a 401.
	Token func(ctx context.Context, force bool) (string, error)
	// Plan marks the ChatGPT sign-in route: it rejects max_output_tokens.
	Plan bool
}

// NewResponses builds a provider for baseURL; token is a bearer token (API key or ChatGPT access token).
func NewResponses(baseURL, token, model string, extra ...option.RequestOption) *Responses {
	opts := append([]option.RequestOption{option.WithBaseURL(baseURL), option.WithAPIKey(token),
		option.WithMaxRetries(0), option.WithMiddleware(observeHTTP)}, extra...)
	return &Responses{Client: openai.NewClient(opts...), Model: model}
}

func (p *Responses) User(text string) Item {
	b, _ := json.Marshal(map[string]any{"type": "message", "role": "user",
		"content": []map[string]string{{"type": "input_text", "text": text}}})
	return b
}

func (p *Responses) UserImages(text string, imgs []Image) Item {
	c := []map[string]string{{"type": "input_text", "text": text}}
	for _, im := range imgs {
		c = append(c, map[string]string{"type": "input_image", "image_url": dataURL(im)})
	}
	b, _ := json.Marshal(map[string]any{"type": "message", "role": "user", "content": c})
	return b
}

func dataURL(im Image) string {
	return "data:" + im.MIME + ";base64," + base64.StdEncoding.EncodeToString(im.Data)
}

func (p *Responses) ToolResult(callID, text string) Item {
	b, _ := json.Marshal(map[string]any{"type": "function_call_output", "call_id": callID, "output": text})
	return b
}

func (p *Responses) body(req Request) ([]byte, error) {
	tools := make([]map[string]any, 0, len(req.Tools))
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{"type": "function", "name": t.Name, "description": t.Description,
			"parameters": t.Parameters})
	}
	body := map[string]any{"model": p.Model, "instructions": req.Instructions, "input": req.Items, "tools": tools,
		"stream": true, "store": false, "parallel_tool_calls": true,
		// Encrypted reasoning carries the model's chain of thought across stateless turns.
		"include": []string{"reasoning.encrypted_content"}}
	if req.SessionID != "" {
		body["prompt_cache_key"] = req.SessionID
	}
	if p.ReasoningEffort != "" {
		body["reasoning"] = map[string]any{"effort": p.ReasoningEffort}
	}
	if p.MaxOutputTokens != nil && !p.Plan {
		body["max_output_tokens"] = *p.MaxOutputTokens
	}
	for k, v := range p.Extra {
		body[k] = v
	}
	return json.Marshal(body)
}

// Send calls the API; with a Token source, a 401 refreshes the credential once and retries.
func (p *Responses) Send(ctx context.Context, req Request, onText func(string)) (*Response, error) {
	resp, err := p.send(ctx, req, onText, false)
	var pe *Error
	if errors.As(err, &pe) && pe.Status == 401 && p.Token != nil {
		return p.send(ctx, req, onText, true)
	}
	return resp, err
}

func (p *Responses) send(ctx context.Context, req Request, onText func(string), force bool) (*Response, error) {
	prepareDone := telemetry.Start(ctx, "request_prepare")
	b, err := p.body(req)
	prepareDone(err)
	if err != nil {
		return nil, err
	}
	opts := []option.RequestOption{option.WithRequestBody("application/json", b)}
	if p.Token != nil {
		authDone := telemetry.Start(ctx, "auth")
		tok, err := p.Token(ctx, force)
		authDone(err)
		if err != nil {
			return nil, err
		}
		opts = append(opts, option.WithAPIKey(tok))
	}
	if req.SessionID != "" {
		// Without this header the plan route sent each call to a different prompt cache.
		opts = append(opts, option.WithHeader("session_id", req.SessionID))
	}
	stream := p.Client.Responses.NewStreaming(ctx, responses.ResponseNewParams{}, opts...)
	defer stream.Close()
	var final string
	for stream.Next() {
		EventActivity(ctx)
		ev := stream.Current()
		switch ev.Type {
		case "response.output_text.delta":
			if onText != nil {
				onText(ev.Delta)
			}
		case "response.completed", "response.incomplete":
			final = ev.Response.RawJSON()
		case "response.failed", "error":
			return nil, &Error{Status: 200, Body: ev.RawJSON()}
		}
	}
	if err := stream.Err(); err != nil {
		var ae *openai.Error
		if errors.As(err, &ae) {
			return nil, &Error{Status: ae.StatusCode, Body: ae.RawJSON(), RetryAfter: retryAfter(ae.Response)}
		}
		return nil, err
	}
	if final == "" {
		return nil, errors.New("the stream ended without a completed response")
	}
	return digestResponses(final)
}

// digestResponses turns a completed response into transcript items, calls and the reply text.
func digestResponses(raw string) (*Response, error) {
	var r struct {
		Status string            `json:"status"`
		Output []json.RawMessage `json:"output"`
		Usage  struct {
			Input   int `json:"input_tokens"`
			Output  int `json:"output_tokens"`
			Details struct {
				Cached int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	out := &Response{Items: r.Output, Incomplete: r.Status == "incomplete",
		Usage: Usage{Input: r.Usage.Input, Cached: r.Usage.Details.Cached, Output: r.Usage.Output}}
	var reply strings.Builder
	for _, it := range r.Output {
		var h struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Type, Text, Refusal string
			} `json:"content"`
		}
		if json.Unmarshal(it, &h) != nil {
			continue
		}
		switch h.Type {
		case "function_call":
			out.Calls = append(out.Calls, Call{ID: h.CallID, Name: h.Name, Arguments: h.Arguments})
		case "message":
			for _, c := range h.Content {
				if c.Type == "refusal" {
					out.Refusal = c.Refusal
				}
				reply.WriteString(c.Text)
			}
		}
	}
	out.Reply = reply.String()
	return out, nil
}

func (p *Responses) Text(it Item) (string, string) {
	var m struct {
		Type, Role string
		Content    []struct{ Type, Text string }
	}
	if json.Unmarshal(it, &m) != nil || m.Type != "message" || (m.Role != "user" && m.Role != "assistant") {
		return "", ""
	}
	var b strings.Builder
	for _, c := range m.Content {
		b.WriteString(c.Text)
	}
	if harnessLine(b.String()) {
		return "", ""
	}
	return m.Role, b.String()
}

func (p *Responses) Shape(it Item) Shape {
	var m struct{ Type, Role, CallID string }
	_ = json.Unmarshal(it, &m)
	switch {
	case m.Type == "function_call":
		return Shape{Kind: KindAssistant, Calls: []string{m.CallID}}
	case m.Type == "function_call_output":
		return Shape{Kind: KindResult, Results: []string{m.CallID}}
	case m.Type == "reasoning":
		return Shape{Kind: KindAssistant, Opaque: true}
	case m.Type == "message" && m.Role == "assistant":
		return Shape{Kind: KindAssistant}
	case m.Type == "message" && m.Role == "user":
		return Shape{Kind: KindUser}
	}
	return Shape{Kind: KindOther}
}
