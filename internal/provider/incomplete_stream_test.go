package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompletionsRejectsCleanEOFWithoutFinishReason(t *testing.T) {
	for _, withText := range []bool{false, true} {
		t.Run(fmt.Sprintf("text=%t", withText), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if withText {
					fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
				} else {
					fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call\",\"function\":{\"name\":\"bash\",\"arguments\":\"{\"}}]}}]}\n\n")
				}
			}))
			defer server.Close()
			p := NewCompletions(server.URL, "", "fixture")
			var text strings.Builder
			resp, e := p.Send(context.Background(), Request{}, func(s string) { text.WriteString(s) })
			if e == nil || resp != nil || !strings.Contains(e.Error(), "stream ended") {
				t.Fatalf("accepted premature EOF: %+v %v", resp, e)
			}
			if withText && text.String() != "partial" {
				t.Fatal("partial visible text was lost")
			}
		})
	}
}
func TestAnthropicRejectsCleanEOFWithoutStopReason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n")
	}))
	defer server.Close()
	p := NewAnthropic(server.URL, "synthetic-fixture-key", "fixture")
	var text strings.Builder
	resp, e := p.Send(context.Background(), Request{}, func(s string) { text.WriteString(s) })
	if e == nil || resp != nil || !strings.Contains(e.Error(), "stream ended") {
		t.Fatalf("accepted premature EOF: %+v %v", resp, e)
	}
	if text.String() != "partial" {
		t.Fatal("partial visible text was lost")
	}
}
