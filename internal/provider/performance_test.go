package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompletionsManySmallDeltasPreserveCallsAndText(t *testing.T) {
	want := strings.Repeat("hello 世界 ", 1500)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, rune := range want {
			data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": string(rune)}}}})
			fmt.Fprintf(w, "data: %s\n\n", data)
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"b\",\"function\":{\"name\":\"ba\",\"arguments\":\"{\\\"command\\\":\"}},{\"index\":0,\"id\":\"a\",\"function\":{\"name\":\"bash\",\"arguments\":\"{}\"}}]}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"function\":{\"name\":\"sh\",\"arguments\":\"\\\"true\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	p := NewCompletions(server.URL, "", "test")
	var shown strings.Builder
	r, e := p.Send(context.Background(), Request{Items: []Item{p.User("task")}}, func(s string) { shown.WriteString(s) })
	if e != nil {
		t.Fatal(e)
	}
	if shown.String() != want || r.Reply != want || len(r.Calls) != 2 || r.Calls[0].ID != "a" || r.Calls[1].Name != "bash" || r.Calls[1].Arguments != `{"command":"true"}` {
		t.Fatal("stream builders changed text or call ordering")
	}
}
