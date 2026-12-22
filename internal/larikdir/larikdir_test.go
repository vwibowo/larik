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
