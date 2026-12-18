package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	m.ta.SetValue(text)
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
	if m.ta.Value() != "" {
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
	m.command("/model anthropic/x")
	if last := m.blocks[len(m.blocks)-1]; last.k != kError || !strings.Contains(last.text, "cannot be carried over") {
		t.Fatalf("expected an error block, got %+v", last)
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

func TestLayoutFillsTheScreenExactly(t *testing.T) {
	m, _, _ := newTestModel(t)
	for _, size := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View()
		if got := strings.Count(v.Content, "\n") + 1; got != size[1] {
			t.Fatalf("%v: view is %d lines tall", size, got)
		}
		if !v.AltScreen {
			t.Fatal("the full-screen layout needs the alternate screen")
		}
	}
}

func TestInputBoxGrowsAndMessagesShrink(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	one := m.vp.Height()
	m.ta.SetValue("a\nb\nc")
	m.Update(nil)
	if m.vp.Height() >= one {
		t.Fatalf("message view should shrink when the input grows: %d -> %d", one, m.vp.Height())
	}
	if strings.Count(m.View().Content, "\n")+1 != 24 {
		t.Fatal("still must fill the screen")
	}
}

func TestViewFollowsOutputUnlessScrolledUp(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for i := 0; i < 80; i++ {
		m.add(kInfo, fmt.Sprintf("line %d", i))
	}
	m.Update(nil)
	if !m.vp.AtBottom() || !strings.Contains(m.View().Content, "line 79") {
		t.Fatal("new output should be followed")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if m.vp.AtBottom() || !strings.Contains(m.View().Content, "scrolled up") {
		t.Fatal("pgup should scroll back and say so")
	}
	at := m.vp.YOffset()
	m.add(kInfo, "newer")
	m.Update(nil)
	if m.vp.YOffset() != at {
		t.Fatal("reading older output must not be pulled to the bottom by new output")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if !m.vp.AtBottom() {
		t.Fatal("paging down should reach the end again")
	}
}

func TestHistoryBrowsingKeepsTheDraft(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.hist, m.hi = []string{"first", "second"}, 2
	m.ta.SetValue("draft")
	up, down := tea.KeyPressMsg{Code: tea.KeyUp}, tea.KeyPressMsg{Code: tea.KeyDown}
	steps := []struct {
		key  tea.KeyPressMsg
		want string
	}{{up, "second"}, {up, "first"}, {up, "first"}, {down, "second"}, {down, "draft"}}
	for i, s := range steps {
		m.Update(s.key)
		if got := m.ta.Value(); got != s.want {
			t.Fatalf("step %d: got %q want %q", i, got, s.want)
		}
	}
}

func TestEnterSendsAndShiftEnterAddsALine(t *testing.T) {
	m, ch, pr := newTestModel(t)
	defer func() { close(pr.release); waitFor[doneMsg](t, ch) }() // let the turn finish before the temp dir goes
	m.ta.SetValue("one")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	if m.ta.LineCount() != 2 || m.running {
		t.Fatalf("shift+enter should insert a newline: lines=%d running=%v", m.ta.LineCount(), m.running)
	}
	m.ta.InsertString("two")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.running || m.ta.Value() != "" {
		t.Fatal("enter should send the whole multi-line message")
	}
	if last := m.blocks[len(m.blocks)-1]; last.k != kUser || last.text != "one\ntwo" {
		t.Fatalf("%+v", last)
	}
}

func TestSentInputIsSavedToHistory(t *testing.T) {
	m, ch, pr := newTestModel(t)
	defer func() { close(pr.release); waitFor[doneMsg](t, ch) }()
	var saved []string
	m.opt.SaveHistory = func(s string) { saved = append(saved, s) }
	typeEnter(m, "remember me")
	if len(saved) != 1 || saved[0] != "remember me" || m.hist[len(m.hist)-1] != "remember me" {
		t.Fatalf("%v %v", saved, m.hist)
	}
}

func TestStartupHintAndTrustCommand(t *testing.T) {
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Workdir = t.TempDir()
	a := agent.New(cfg, &slow{release: make(chan struct{})}, s, "p")
	calls := 0
	m := newModel(context.Background(), Options{Agent: a, Title: "t/m", Startup: "/x/AGENTS.md was found but is not loaded",
		Trust: func() (string, error) {
			if calls++; calls == 2 {
				return "", errors.New("no AGENTS.md found")
			}
			return "trusted /x", nil
		}})
	if !strings.Contains(m.blocks[len(m.blocks)-1].text, "not loaded") {
		t.Fatal("the hint about an untrusted AGENTS.md should be on screen")
	}
	m.command("/trust")
	if last := m.blocks[len(m.blocks)-1]; last.k != kInfo || last.text != "trusted /x" {
		t.Fatalf("%+v", last)
	}
	m.command("/trust")
	if last := m.blocks[len(m.blocks)-1]; last.k != kError {
		t.Fatalf("%+v", last)
	}
}
