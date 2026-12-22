package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openai/openai-go/v4/option"
)

func TestCompletionsAssemblesToolCalls(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<16)
		n, _ := r.Body.Read(b)
		body = string(b[:n])
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []string{
			`{"choices":[{"delta":{"content":"he"}}]}`,
			`{"choices":[{"delta":{"content":"llo","tool_calls":[{"index":0,"id":"c1","function":{"name":"bash","arguments":"{\"comm"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"and\":\"ls\"}"}}]},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":50,"completion_tokens":4,"prompt_tokens_details":{"cached_tokens":40}}}`,
		} {
			_, _ = w.Write([]byte("data: " + c + "\n\n"))
		}
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer srv.Close()
	p := NewCompletions(srv.URL, "k", "m", option.WithUnsafeAllowHTTP())
	var streamed string
	resp, err := p.Send(context.Background(), Request{Instructions: "sys", Items: []Item{p.User("hi")},
		Tools: []Tool{{Name: "bash", Parameters: map[string]any{"type": "object"}}}}, func(s string) { streamed += s })
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Calls) != 1 || resp.Calls[0].Arguments != `{"command":"ls"}` || resp.Reply != "hello" ||
		streamed != "hello" || resp.Usage.Input != 50 || resp.Usage.Cached != 40 {
		t.Fatalf("%+v", resp)
	}
	if !strings.Contains(string(resp.Items[0]), `"tool_calls"`) || !strings.Contains(body, `"role":"system"`) {
		t.Fatal(string(resp.Items[0]), body)
	}
}
