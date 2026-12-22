package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openai/openai-go/v4/option"
	"larik-rook/internal/provider"
	"larik-rook/internal/telemetry"
)

func TestSSEHeartbeatBytesPreventFalseIdleTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		for i := 0; i < 14; i++ {
			fmt.Fprint(w, ": heartbeat\n\n")
			f.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
		fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}]}}\n\n")
		f.Flush()
	}))
	defer server.Close()
	p := provider.NewResponses(server.URL, "test", "test", option.WithUnsafeAllowHTTP())
	a, _ := newAgent(t, p)
	a.Cfg.StreamIdleTimeoutS = 1
	a.Cfg.RequestTimeoutS = 4
	a.Cfg.DebugTimings = true
	var report telemetry.Report
	a.Ev.Timing = func(r telemetry.Report) { report = r }
	reply, e := a.Submit(context.Background(), "task")
	if e != nil || reply != "ok" {
		t.Fatalf("reply %q err %v timings=%+v", reply, e, report)
	}
	var firstByte, firstEvent float64
	for _, ev := range report.Events {
		if ev.Phase == "first_byte" {
			firstByte = ev.DurationMS
		}
		if ev.Phase == "first_event" {
			firstEvent = ev.DurationMS
		}
	}
	if firstEvent < 1000 || firstEvent <= firstByte {
		t.Fatalf("event timing confused heartbeats with model events: byte %.1f event %.1f", firstByte, firstEvent)
	}
}
