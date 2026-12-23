package tui

import (
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"context"
	"fmt"
	"larik/internal/agent"
	"larik/internal/config"
	"larik/internal/session"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCoalescedTextIsExactAndOrderedBeforeControls(t *testing.T) {
	var mu sync.Mutex
	var events []tea.Msg
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := newTextDelivery(ctx, func(msg tea.Msg) { mu.Lock(); events = append(events, msg); mu.Unlock() })
	defer p.Close()
	want := strings.Repeat("hello 世界 😀\n", 10000)
	p.Write(want)
	p.Flush()
	mu.Lock()
	events = append(events, toolEndMsg("boundary"))
	var text strings.Builder
	chunks := 0
	for _, msg := range events {
		if s, ok := msg.(deltaMsg); ok {
			if !utf8.ValidString(string(s)) {
				t.Fatal("batch split a UTF-8 rune")
			}
			text.WriteString(string(s))
			chunks++
		}
	}
	mu.Unlock()
	if text.String() != want || chunks >= 100 {
		t.Fatalf("corrupt or uncoalesced text, batches=%d", chunks)
	}
}
func TestTextBufferIsBoundedAndCancellationUnblocksWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{}, 1)
	p := newTextDelivery(ctx, func(tea.Msg) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
	})
	defer p.Close()
	done := make(chan struct{})
	go func() { p.Write(strings.Repeat("x", 10*textBatchBytes)); close(done) }()
	<-entered
	p.mu.Lock()
	n := p.pending.Len()
	p.mu.Unlock()
	if n > textBatchBytes {
		t.Fatal("unbounded pending text")
	}
	cancel()
	p.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("writer leaked after cancellation")
	}
}
func TestStageTimerDoesNotUseSessionAge(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.meta.T0 = time.Now().Add(-3 * time.Hour)
	m.running = true
	m.taskStarted = time.Now().Add(-2 * time.Second)
	m.Update(stageMsg(agent.Stage{Name: "saving", Started: time.Now(), TaskStarted: m.taskStarted}))
	view := m.View().Content
	if !strings.Contains(view, "saving transcript") || !strings.Contains(m.meter(), "task 2.") {
		t.Fatal("stage/task timer is missing")
	}
	m.Update(stageMsg(agent.Stage{Name: "waiting_provider", TaskStarted: m.taskStarted.Add(-time.Hour), Started: time.Now()}))
	if m.act != "saving transcript" {
		t.Fatal("late previous-task event replaced current stage")
	}
}
func BenchmarkStreamRefresh(b *testing.B) {
	for _, kb := range []int{4, 64, 256} {
		for _, changed := range []bool{false, true} {
			b.Run(fmt.Sprintf("%dKiB/changed=%t", kb, changed), func(b *testing.B) {
				m := &model{ta: textarea.New(), vp: viewport.New(), width: 100, height: 30}
				m.vp.SetWidth(100)
				m.vp.SetHeight(24)
				m.fixed = strings.Repeat("prior history line\n", 2000)
				m.stream.WriteString(strings.Repeat("active output text ", kb*1024/19))
				m.refresh()
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if changed {
						m.rendered = false
					}
					m.refresh()
				}
			})
		}
	}
}

// BenchmarkComposerTyping includes the real Update + View path, not just the
// textarea widget: typing must remain responsive after a long conversation.
func BenchmarkComposerTyping(b *testing.B) {
	for _, lines := range []int{0, 2000} {
		for _, chars := range []int{80, 4096} {
			b.Run(fmt.Sprintf("history=%d/draft=%d", lines, chars), func(b *testing.B) {
				s, err := session.Open(b.TempDir())
				if err != nil {
					b.Fatal(err)
				}
				cfg := config.Default()
				cfg.Workdir = b.TempDir()
				a := agent.New(cfg, &slow{release: make(chan struct{})}, s, "fixture")
				m := newModel(context.Background(), Options{Agent: a, Title: "fixture/model", APIType: "responses"})
				m.resize(100, 30)
				if lines > 0 {
					m.add(kInfo, strings.Repeat("Prior synthetic history line.\n", lines))
				}
				m.ta.SetValue(strings.Repeat("x", chars))
				m.layout()
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					key := tea.KeyPressMsg{Code: tea.KeyBackspace}
					if i%2 != 0 {
						key = tea.KeyPressMsg{Code: 'x', Text: "x"}
					}
					m.Update(key)
					_ = m.View()
				}
			})
		}
	}
}

func TestComposerLayoutMatchesRepeatedWidthCalculation(t *testing.T) {
	cached, _, _ := newTestModel(t)
	repeated, _, _ := newTestModel(t)
	msgs := []tea.Msg{
		tea.PasteMsg{Content: strings.Repeat("wide 世界 and emoji 😀 ", 12)},
		tea.KeyPressMsg{Code: tea.KeyLeft},
		tea.KeyPressMsg{Code: tea.KeyBackspace},
		tea.PasteMsg{Content: "\nsecond line\nthird line"},
		tea.BlurMsg{}, tea.FocusMsg{},
		tea.KeyPressMsg{Code: 'x', Text: "x"},
	}
	for _, width := range []int{100, 40, 18, 80} {
		cached.resize(width, 24)
		repeated.resize(width, 24)
		for _, msg := range msgs {
			// The reference retains the old behavior: SetWidth after every
			// message, even when neither the terminal nor composer resized.
			repeated.composerWidth = 0
			cached.Update(msg)
			repeated.Update(msg)
			if cached.ta.Value() != repeated.ta.Value() || cached.ta.Height() != repeated.ta.Height() || cached.ta.View() != repeated.ta.View() || cached.vp.Height() != repeated.vp.Height() {
				t.Fatalf("width %d, %T: cached layout differs from repeated sizing", width, msg)
			}
		}
		// Programmatic draft changes (history, slash commands and reset)
		// also recalculate their own dynamic height without a width change.
		for _, value := range []string{"draft", "", strings.Repeat("line\n", 12)} {
			cached.ta.SetValue(value)
			repeated.ta.SetValue(value)
			repeated.composerWidth = 0
			cached.layout()
			repeated.layout()
			if cached.ta.Height() != repeated.ta.Height() || cached.ta.View() != repeated.ta.View() || cached.vp.Height() != repeated.vp.Height() {
				t.Fatalf("width %d, draft reset: cached layout differs", width)
			}
		}
	}
}
