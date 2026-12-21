package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"
)

func TestAnthropicAssemblesBlocks(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<16)
		n, _ := r.Body.Read(b)
		body = string(b[:n])
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range [][2]string{
			{"message_start", `{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":90,"cache_creation_input_tokens":5}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`},
			{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"ok"}}`},
			{"content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu1","name":"bash","input":{}}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"command\":"}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"ls\"}"}}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}`},
			{"message_stop", `{"type":"message_stop"}`},
		} {
			_, _ = w.Write([]byte("event: " + e[0] + "\ndata: " + e[1] + "\n\n"))
		}
	}))
	defer srv.Close()
	p := NewAnthropic(srv.URL, "k", "m", option.WithMaxRetries(0))
	var streamed string
	resp, err := p.Send(context.Background(), Request{Instructions: "sys", Items: []Item{p.User("hi")}},
		func(s string) { streamed += s })
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Calls) != 1 || resp.Calls[0].Arguments != `{"command":"ls"}` || resp.Reply != "ok" || streamed != "ok" {
		t.Fatalf("%+v", resp)
	}
	if resp.Usage.Input != 105 || resp.Usage.Cached != 90 || resp.Usage.Output != 20 {
		t.Fatalf("%+v", resp.Usage)
	}
	it := string(resp.Items[0])
	if !strings.Contains(it, `"signature":"sig"`) || !strings.Contains(it, `"input":{"command":"ls"}`) {
		t.Fatal(it)
	}
	if !strings.Contains(body, `"cache_control"`) {
		t.Fatal(body)
	}
}

func TestAnthropicIgnoresInputDeltaOutsideToolUse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range [][2]string{
			{"message_start", `{"type":"message_start","message":{"usage":{"input_tokens":1,"output_tokens":1}}}`},
			{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"x\":"}}`},
			{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`},
			{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`},
			{"message_stop", `{"type":"message_stop"}`},
		} {
			_, _ = w.Write([]byte("event: " + e[0] + "\ndata: " + e[1] + "\n\n"))
		}
	}))
	defer srv.Close()
	p := NewAnthropic(srv.URL, "k", "m", option.WithMaxRetries(0))
	resp, err := p.Send(context.Background(), Request{Items: []Item{p.User("hi")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Reply != "ok" || len(resp.Calls) != 0 {
		t.Fatalf("%+v", resp)
	}
}
