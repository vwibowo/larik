package agent

import (
	"context"
	"testing"

	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

type displayFake struct {
	fake
	beforeReturn func()
}

func (f *displayFake) Send(_ context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
	onText("one")
	onText(" two")
	if f.beforeReturn != nil {
		f.beforeReturn()
	}
	return &provider.Response{Reply: "one two"}, nil
}
func TestProgressiveDisplayToggle(t *testing.T) {
	for _, stream := range []bool{true, false} {
		f := &displayFake{}
		a, _ := newAgent(t, f)
		a.Cfg.Stream = stream
		var text []string
		a.Ev.Text = func(s string) { text = append(text, s) }
		f.beforeReturn = func() {
			if stream && len(text) != 2 {
				t.Fatal("streamed text missing")
			}
			if !stream && len(text) != 0 {
				t.Fatal("buffered response emitted before completion")
			}
		}
		if _, e := a.Submit(context.Background(), "hello"); e != nil {
			t.Fatal(e)
		}
		if stream && len(text) != 2 {
			t.Fatal(text)
		}
		if !stream && (len(text) != 1 || text[0] != "one two") {
			t.Fatal("buffered final response missing")
		}
	}
}
func TestMeterIndependentOfStatusLine(t *testing.T) {
	f := &fake{script: []*provider.Response{{Reply: "ok"}}}
	a, _ := newAgent(t, f)
	a.Cfg.StatusLine = false
	meters := 0
	a.Ev.Meter = func(m session.Meta) {
		meters++
		if m.Turn != 1 {
			t.Fatal("wrong meter turn")
		}
	}
	a.Ev.Status = func(string) { t.Fatal("status_line Off still produced a status line") }
	if _, e := a.Submit(context.Background(), "hello"); e != nil {
		t.Fatal(e)
	}
	if meters != 1 {
		t.Fatal("TUI meter stopped when status output was disabled")
	}
}
