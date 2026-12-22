package tui

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const textBatchBytes = 64 << 10
const textBatchInterval = 40 * time.Millisecond

// textDelivery coalesces token-sized callbacks into frames. At most one batch
// is in flight and one is pending (128 KiB total). A slow UI applies bounded
// backpressure; it never creates a goroutine per token or drops text/control events.
type textDelivery struct {
	mu               sync.Mutex
	ctx              context.Context
	send             func(tea.Msg)
	pending          strings.Builder
	timer            *time.Timer
	generation       uint64
	inflight, closed bool
	changed          chan struct{}
}

func newTextDelivery(ctx context.Context, send func(tea.Msg)) *textDelivery {
	return &textDelivery{ctx: ctx, send: send, changed: make(chan struct{})}
}
func (p *textDelivery) notify() { close(p.changed); p.changed = make(chan struct{}) }
func (p *textDelivery) schedule() {
	if p.timer == nil && !p.inflight && p.pending.Len() > 0 && !p.closed {
		p.generation++
		g := p.generation
		p.timer = time.AfterFunc(textBatchInterval, func() { p.tick(g) })
	}
}
func (p *textDelivery) take() string {
	s := p.pending.String()
	p.pending.Reset()
	p.notify()
	return s
}
func (p *textDelivery) tick(g uint64) {
	p.mu.Lock()
	if p.closed || g != p.generation {
		p.mu.Unlock()
		return
	}
	p.timer = nil
	if p.inflight || p.pending.Len() == 0 {
		p.mu.Unlock()
		return
	}
	s := p.take()
	p.inflight = true
	p.mu.Unlock()
	p.send(deltaMsg(s))
	p.mu.Lock()
	p.inflight = false
	p.notify()
	p.schedule()
	p.mu.Unlock()
}
func (p *textDelivery) Write(s string) {
	for len(s) > 0 {
		p.mu.Lock()
		if p.closed || p.ctx.Err() != nil {
			p.mu.Unlock()
			return
		}
		room := textBatchBytes - p.pending.Len()
		if room == 0 {
			wait := p.changed
			p.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-p.ctx.Done():
				return
			}
		}
		n := min(room, len(s))
		if n < len(s) {
			for n > 0 && !utf8.RuneStart(s[n]) {
				n--
			}
		}
		if n == 0 {
			wait := p.changed
			p.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-p.ctx.Done():
				return
			}
		}
		p.pending.WriteString(s[:n])
		s = s[n:]
		p.schedule()
		p.mu.Unlock()
	}
}

// Flush is called by the producer before tool/control/completion events. It
// waits for earlier batches before delivering a boundary; never call on the UI loop.
func (p *textDelivery) Flush() {
	for {
		p.mu.Lock()
		if p.closed || p.ctx.Err() != nil {
			p.mu.Unlock()
			return
		}
		if p.inflight {
			wait := p.changed
			p.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-p.ctx.Done():
				return
			}
		}
		if p.timer != nil {
			p.timer.Stop()
			p.timer = nil
			p.generation++
		}
		if p.pending.Len() == 0 {
			p.mu.Unlock()
			return
		}
		s := p.take()
		p.inflight = true
		p.mu.Unlock()
		p.send(deltaMsg(s))
		p.mu.Lock()
		p.inflight = false
		p.notify()
		p.schedule()
		p.mu.Unlock()
	}
}
func (p *textDelivery) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.timer != nil {
		p.timer.Stop()
	}
	p.pending.Reset()
	p.notify()
}
