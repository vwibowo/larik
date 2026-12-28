package tui

import (
	"strings"
	"testing"
)

func TestTraceCommand(t *testing.T) {
	m, _, _ := newTestModel(t)
	last := func() string { return m.blocks[len(m.blocks)-1].text }
	m.command("/trace")
	if !strings.Contains(last(), "larik trace") {
		t.Fatalf("without an inspector: %q", last())
	}
	opened := ""
	m.opt.OpenTrace = func(dir string) (string, error) { opened = dir; return "http://127.0.0.1:1/?token=x", nil }
	m.command("/trace")
	if opened != m.ag.Sess.Dir || !strings.Contains(last(), "http://127.0.0.1:1/") || !strings.Contains(last(), "not being traced") {
		t.Fatalf("open: %q %q", opened, last())
	}
	for _, c := range []struct{ arg, level string }{{"meta", "meta"}, {"on", "full"}, {"full", "full"}, {"off", "off"}} {
		m.command("/trace " + c.arg)
		if got := m.ag.TraceLevel(); got != c.level {
			t.Fatalf("/trace %s: level %s", c.arg, got)
		}
	}
	m.command("/trace loud")
	if m.blocks[len(m.blocks)-1].k != kError || m.ag.TraceLevel() != "off" {
		t.Fatal("a bad level was accepted")
	}
	m.command("/help")
	if !strings.Contains(last(), "/trace") {
		t.Fatal("/trace missing from help")
	}
}
