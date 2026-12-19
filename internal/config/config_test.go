package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnknownKeyIsAnError(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"sandbx":{"mode":"project"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(home); err == nil || !strings.Contains(err.Error(), "sandbx") {
		t.Fatalf("a mistyped key must be reported, got %v", err)
	}
}

func TestKnownKeysKeepDefaults(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"sandbox":{"mode":"project"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil || cfg.Sandbox.Mode != "project" || cfg.BashTimeoutS != 120 {
		t.Fatalf("%+v %v", cfg, err)
	}
}
