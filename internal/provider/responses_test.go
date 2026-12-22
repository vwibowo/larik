package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openai/openai-go/v4/option"
)

const completed = `{"type":"response.completed","sequence_number":3,"response":{"id":"r","status":"completed",` +
	`"output":[{"type":"function_call","call_id":"c1","name":"bash","arguments":"{\"command\":\"ls\"}"},` +
	`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],` +
	`"usage":{"input_tokens":120,"output_tokens":7,"input_tokens_details":{"cached_tokens":100}}}}`

func TestResponsesSend(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<16)
		n, _ := r.Body.Read(b)
		gotBody = string(b[:n])
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\"," +
			"\"delta\":\"o\",\"sequence_number\":1}\n\nevent: response.completed\ndata: " + completed + "\n\n"))
	}))
	defer srv.Close()
	p := NewResponses(srv.URL, "k", "m", option.WithUnsafeAllowHTTP())
	var streamed string
	resp, err := p.Send(context.Background(), Request{Instructions: "i", Items: []Item{p.User("hi")}, SessionID: "s"},
		func(s string) { streamed += s })
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Calls) != 1 || resp.Calls[0].Name != "bash" || resp.Reply != "ok" || streamed != "o" ||
		resp.Usage.Input != 120 || resp.Usage.Cached != 100 || len(resp.Items) != 2 {
		t.Fatalf("%+v streamed=%q", resp, streamed)
	}
	if !strings.Contains(gotBody, `"prompt_cache_key":"s"`) || !strings.Contains(gotBody, `"input_text"`) {
		t.Fatal(gotBody)
	}
}

func TestResponsesHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":{"message":"bad"}}`))
	}))
	defer srv.Close()
	p := NewResponses(srv.URL, "k", "m", option.WithUnsafeAllowHTTP())
	_, err := p.Send(context.Background(), Request{}, nil)
	pe, ok := err.(*Error)
	if !ok || pe.Status != 400 || !strings.Contains(pe.Body, "bad") {
		t.Fatalf("%T %v", err, err)
	}
}

func TestResponsesRefreshesOn401(t *testing.T) {
	var auths []string
	var session string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		session = r.Header.Get("session_id")
		if len(auths) == 1 {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"message":"expired"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: " + completed + "\n\n"))
	}))
	defer srv.Close()
	p := NewResponses(srv.URL, "static", "m", option.WithUnsafeAllowHTTP())
	p.Plan = true
	mx := 5
	p.MaxOutputTokens = &mx
	p.Token = func(_ context.Context, force bool) (string, error) {
		if force {
			return "fresh", nil
		}
		return "old", nil
	}
	if _, err := p.Send(context.Background(), Request{SessionID: "sid"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(auths) != 2 || auths[0] != "Bearer old" || auths[1] != "Bearer fresh" || session != "sid" {
		t.Fatalf("%v %q", auths, session)
	}
	if b, _ := p.body(Request{}); strings.Contains(string(b), "max_output_tokens") {
		t.Fatal("plan route must not send max_output_tokens")
	}
}

func TestTextReplaysOnlyConversation(t *testing.T) {
	r := NewResponses("http://x", "k", "m")
	cases := []struct {
		item       string
		role, text string
	}{
		{string(r.User("hello")), "user", "hello"},
		{string(r.User("[harness] turn 1 | context 5")), "", ""},
		{`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}`, "assistant", "hi"},
		{`{"type":"function_call","call_id":"c","name":"bash","arguments":"{}"}`, "", ""},
		{`{"type":"reasoning","encrypted_content":"x"}`, "", ""},
	}
	for _, c := range cases {
		if role, text := r.Text(Item(c.item)); role != c.role || text != c.text {
			t.Fatalf("%s -> %q %q", c.item, role, text)
		}
	}
}
