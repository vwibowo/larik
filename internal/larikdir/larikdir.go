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

// Desktop is Larik Desktop's server directory (socket, log, state, agent grants): $LARIK_DESKTOP_DIR, else
// "Larik Desktop" in the user config dir (~/Library/Application Support on macOS, ~/.config on Linux).
func Desktop() string {
	if d := os.Getenv("LARIK_DESKTOP_DIR"); d != "" {
		return d
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "Larik Desktop")
}

// Data is $XDG_DATA_HOME/larik, or ~/.local/share/larik.
func Data() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "larik")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "larik")
}
