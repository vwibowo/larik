package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// ClassicSuffix is what a config.json written by the earlier Larik agent is renamed with.
const ClassicSuffix = ".old-larik"

// classicKeys are top-level keys only the earlier Larik agent's config.json has.
var classicKeys = []string{"providers", "roles", "role_options", "fallbacks", "keybindings", "shell_approval",
	"token_saver", "models", "notifications", "verbose", "theme"}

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
		return "", err
	}
	return dest, nil
}
