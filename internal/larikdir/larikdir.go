// Package larikdir names Larik's per-user folders, shared by the agent and
// Larik Desktop.
package larikdir

import (
	"os"
	"path/filepath"
)

// Config is $XDG_CONFIG_HOME/larik, or ~/.config/larik.
func Config() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "larik")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "larik")
}

// Data is $XDG_DATA_HOME/larik, or ~/.local/share/larik.
func Data() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "larik")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "larik")
}
