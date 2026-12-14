package tui

import (
	"strings"
	"testing"
)

func TestTrustCommand(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	if out := plain(printed(m.command("/trust"))); !strings.Contains(out, "not trusted") {
		t.Fatalf("/trust = %q", out)
	}
	if out := plain(printed(m.command("/trust on"))); !strings.Contains(out, "folder trusted") || !m.opts.Config.InstructionsTrusted() {
		t.Fatalf("/trust on = %q", out)
	}
	if out := plain(printed(m.command("/trust off"))); !strings.Contains(out, "not trusted") || m.opts.Config.InstructionsTrusted() || !m.opts.Config.InstructionTrustDecided() {
		t.Fatalf("/trust off = %q", out)
	}
	if out := plain(printed(m.command("/trust maybe"))); !strings.Contains(out, "usage") {
		t.Fatalf("/trust maybe = %q", out)
	}
}
