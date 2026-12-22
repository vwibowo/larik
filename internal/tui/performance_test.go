package tui

import (
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"context"
	"fmt"
	"larik-rook/internal/agent"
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
