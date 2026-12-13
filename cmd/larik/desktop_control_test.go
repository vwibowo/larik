package main

import (
	"strings"
	"testing"
)

func TestDesktopControlRejectsUnknownPaneKindBeforeConnecting(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	err := runDesktopControl([]string{"pane", "open", "missing"})
	if err == nil || !strings.Contains(err.Error(), "unknown pane kind") {
		t.Fatalf("unexpected result: %v", err)
	}
}

func TestDesktopControlPaneIDCannotBeOverriddenByFlag(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	err := runDesktopControl([]string{"pane", "7", "read", "--pane", "8"})
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -pane") {
		t.Fatalf("pane ID override was accepted: %v", err)
	}
}
