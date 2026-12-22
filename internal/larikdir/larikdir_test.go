package larikdir

import (
	"path/filepath"
	"testing"
)

func TestXDGOverrides(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x/config")
	t.Setenv("XDG_DATA_HOME", "/x/data")
	if got := Config(); got != filepath.Join("/x/config", "larik") {
		t.Errorf("Config() = %q", got)
	}
	if got := Data(); got != filepath.Join("/x/data", "larik") {
		t.Errorf("Data() = %q", got)
	}
}

func TestHomeDefaults(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("HOME", "/h")
	if got := Config(); got != filepath.Join("/h", ".config", "larik") {
		t.Errorf("Config() = %q", got)
	}
	if got := Data(); got != filepath.Join("/h", ".local", "share", "larik") {
		t.Errorf("Data() = %q", got)
	}
}

func TestDesktopFollowsLarikDesktopDir(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", "/x/desktop")
	if got := Desktop(); got != "/x/desktop" {
		t.Errorf("Desktop() = %q with LARIK_DESKTOP_DIR", got)
	}
	t.Setenv("LARIK_DESKTOP_DIR", "")
	if got := Desktop(); filepath.Base(got) != "Larik Desktop" {
		t.Errorf("Desktop() = %q by default", got)
	}
}
