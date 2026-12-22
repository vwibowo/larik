package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// ClassicSuffix is what a config.json written by the earlier Larik agent is renamed with.
const ClassicSuffix = ".old-larik"

// classicKeys are top-level keys only the earlier Larik agent's config.json has: every key of its Config (at tag
// pre-rook-merge) except the ones this config shares (max_turns, mcp_servers, mode, model, status_line), plus
// role_options and verbose, which older releases wrote.
var classicKeys = []string{"animations", "approved_mcp_servers", "approved_project_hooks", "audio", "auto_compact",
	"budget", "checkpoint_retention_days", "concurrent", "debug", "debug_retention_days", "default_tools",
	"editor_mode", "effort", "execution", "fallbacks", "hooks", "inline_images", "keybindings", "language", "lsp",
	"memory", "model_execution", "model_sampling", "models", "mouse", "notifications", "permissions",
	"program_status", "progress_updates", "prompt_suggestions", "providers", "role_options", "roles", "sampling",
	"shell_approval", "shell_env_passthrough", "sidebar", "skills", "spinner_tips", "stall_timeout", "tasks",
	"telemetry", "theme", "token_saver", "trace", "trust_instructions", "verbose", "web"}

// SetAsideClassic renames home's config.json to config.json.old-larik when it is the earlier Larik agent's,
// which this one cannot read, so that larik starts on its defaults. It reports the new path when it moved the
// file. A file this config reads, or one that is not JSON, is left alone for Load to accept or report.
func SetAsideClassic(home string) (string, error) {
	path := filepath.Join(home, "config.json")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if _, err := decode(b); err == nil {
		return "", nil
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil {
		return "", nil
	}
	classic := false
	for _, k := range classicKeys {
		if _, ok := top[k]; ok {
			classic = true
			break
		}
	}
	if !classic {
		return "", nil
	}
	dest := path + ClassicSuffix
	if _, err := os.Stat(dest); err == nil {
		return "", errors.New(path + " is the earlier Larik agent's and " + dest + " already exists; move one of them")
	}
	if err := os.Rename(path, dest); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Another larik starting at the same time (Desktop resuming several panes) moved it first.
			return "", nil
		}
		return "", err
	}
	return dest, nil
}
