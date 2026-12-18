package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/catwalk/v3/pkg/catwalk"

	"larik-rook/internal/agent"
	"larik-rook/internal/catalog"
	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
	"larik-rook/internal/setup"
)

// slow answers after a delay or when released, so tests can act while a turn is running.
type slow struct{ release chan struct{} }

func (s *slow) Send(ctx context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
	onText("hello ")
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &provider.Response{Reply: "done"}, nil
}
func (s *slow) Text(provider.Item) (string, string) { return "", "" }
func (s *slow) Shape(provider.Item) provider.Shape  { return provider.Shape{Kind: provider.KindOther} }
func (s *slow) User(t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"t": t})
	return b
}
func (s *slow) ToolResult(id, t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"id": id, "t": t})
	return b
}

func newTestModel(t *testing.T) (*model, chan tea.Msg, *slow) {
	t.Helper()
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pr := &slow{release: make(chan struct{})}
	cfg := config.Default()
	cfg.Workdir = t.TempDir()
	a := agent.New(cfg, pr, s, "p")
	m := newModel(context.Background(), Options{Agent: a, Title: "t/m", APIType: "responses"})
	ch := make(chan tea.Msg, 64)
	m.send = func(msg tea.Msg) { ch <- msg }
	m.hook()
	return m, ch, pr
}

func typeEnter(m *model, text string) tea.Cmd {
	m.in.SetValue(text)
	_, c := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return c
}

func waitFor[T any](t *testing.T, ch chan tea.Msg) T {
	t.Helper()
	for {
		select {
		case msg := <-ch:
			if v, ok := msg.(T); ok {
				return v
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out")
		}
	}
}

func TestSubmitStreamsAndFinishes(t *testing.T) {
	m, ch, pr := newTestModel(t)
	typeEnter(m, "hi")
	if !m.running {
		t.Fatal("should be running")
	}
	m.Update(waitFor[deltaMsg](t, ch))
	if !strings.Contains(m.View().Content, "hello") || !strings.Contains(m.View().Content, "ctrl+c to interrupt") {
		t.Fatal(m.View().Content)
	}
	close(pr.release)
	m.Update(waitFor[doneMsg](t, ch))
	if m.running || m.stream.Len() != 0 {
		t.Fatal("turn should be finished and flushed")
	}
}

func TestTypingWhileRunningIsDeliveredNotLost(t *testing.T) {
	m, ch, pr := newTestModel(t)
	typeEnter(m, "first")
	typeEnter(m, "also this")
	if m.in.Value() != "" {
		t.Fatal("input should be cleared")
	}
	close(pr.release) // the first call ends with a reply; the queued message must trigger another call
	m.Update(waitFor[doneMsg](t, ch))
	var seen []string
	for _, it := range m.ag.Sess.Items {
		seen = append(seen, string(it))
	}
	if all := strings.Join(seen, "\n"); !strings.Contains(all, "also this") {
		t.Fatalf("queued message was never delivered: %s", all)
	}
}

func TestCtrlCInterrupts(t *testing.T) {
	m, ch, _ := newTestModel(t)
	typeEnter(m, "hi")
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	d := waitFor[doneMsg](t, ch)
	if d.err == nil || !strings.Contains(d.err.Error(), "canceled") {
		t.Fatalf("%v", d.err)
	}
	m.Update(d)
	if m.running {
		t.Fatal("still running")
	}
}

func TestModelSwitchRefusesOtherAPIType(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.opt.Build = func(string) (*setup.Result, error) {
		return &setup.Result{Target: catalog.Target{APIType: catwalk.TypeMessages}}, nil
	}
	_, cmd := m.command("/model anthropic/x")
	if cmd == nil {
		t.Fatal("expected a printed error")
	}
	if m.opt.Title != "t/m" {
		t.Fatal("title must not change")
	}
}

func TestMeterShowsContext(t *testing.T) {
	m, _, _ := newTestModel(t)
	w := 1000
	m.ag.Cfg.ContextWindow = &w
	m.meta.LastContext = 500
	if got := m.meter(); !strings.Contains(got, "500/1k") || !strings.Contains(got, "t/m") {
		t.Fatal(got)
	}
}
