// Package integration installs Larik Desktop skills and status hooks into
// coding agents' personal configuration, leaving project files alone.
package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const managedPlugin = "// Managed by Larik Desktop."

// Agents returns the classic hook adapters that cleanup recognizes.
func Agents() []string { return []string{"claude", "codex", "opencode", "gemini"} }

func HookPath(home, agent string) string {
	switch agent {
	case "claude":
		return filepath.Join(home, ".claude", "settings.json")
	case "codex":
		if dir := os.Getenv("CODEX_HOME"); dir != "" {
			return filepath.Join(dir, "hooks.json")
		}
		return filepath.Join(home, ".codex", "hooks.json")
	case "gemini":
		return filepath.Join(home, ".gemini", "settings.json")
	case "opencode":
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(home, ".config")
		}
		return filepath.Join(base, "opencode", "plugins", "larik-desktop.js")
	}
	return ""
}

func HookInstalled(home, agent string) (bool, error) {
	path := HookPath(home, agent)
	if path == "" {
		return false, fmt.Errorf("unknown agent %q", agent)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if agent == "opencode" {
		return strings.HasPrefix(string(data), managedPlugin), nil
	}
	_, hooks, err := parseConfig(data)
	if err != nil {
		return false, err
	}
	for _, groups := range hooks {
		for _, group := range groups {
			if hasManagedCommand(group, agent) {
				return true, nil
			}
		}
	}
	return false, nil
}

func RemoveHook(home, agent string) error {
	path := HookPath(home, agent)
	if path == "" {
		return fmt.Errorf("unknown agent %q", agent)
	}
	if err := regularOrAbsent(path); err != nil {
		return err
	}
	if agent == "opencode" {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(data), managedPlugin) {
			return fmt.Errorf("%s is not Larik's plugin", path)
		}
		return os.Remove(path)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	root, hooks, err := parseConfig(data)
	if err != nil {
		return err
	}
	if !removeManaged(hooks, agent) {
		return nil
	}
	return saveConfig(path, data, root, hooks)
}

func parseConfig(data []byte) (map[string]json.RawMessage, map[string][]json.RawMessage, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil || root == nil {
		return nil, nil, errors.New("settings must be a JSON object")
	}
	hooks := map[string][]json.RawMessage{}
	if raw := root["hooks"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &hooks); err != nil || hooks == nil {
			return nil, nil, errors.New("hooks must be an object of event arrays")
		}
	}
	return root, hooks, nil
}

func hasManagedCommand(group json.RawMessage, agent string) bool {
	var g struct {
		Hooks []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(group, &g) != nil {
		return false
	}
	for _, hook := range g.Hooks {
		if managedCommand(hook.Command, agent) {
			return true
		}
	}
	return false
}

// managedCommand recognizes the exact command shape written by the classic
// installer: a quoted absolute Larik executable followed by desktop hook.
func managedCommand(command, agent string) bool {
	marker := " desktop hook " + agent + " "
	at := strings.Index(command, marker)
	if at < 0 {
		return false
	}
	executable := command[:at]
	event := command[at+len(marker):]
	return strings.HasPrefix(executable, "'/") && strings.HasSuffix(executable, "'") && event != "" && !strings.ContainsAny(event, " \t\r\n")
}

// removeManaged removes only Larik's handlers, retaining unrelated handlers
// even if they share a matcher group.
func removeManaged(hooks map[string][]json.RawMessage, agent string) bool {
	changed := false
	for event, groups := range hooks {
		var kept []json.RawMessage
		for _, raw := range groups {
			if !hasManagedCommand(raw, agent) {
				kept = append(kept, raw)
				continue
			}
			var group map[string]json.RawMessage
			if json.Unmarshal(raw, &group) != nil {
				kept = append(kept, raw)
				continue
			}
			var commands []json.RawMessage
			if json.Unmarshal(group["hooks"], &commands) != nil {
				kept = append(kept, raw)
				continue
			}
			var remaining []json.RawMessage
			for _, command := range commands {
				var item struct {
					Command string `json:"command"`
				}
				_ = json.Unmarshal(command, &item)
				if managedCommand(item.Command, agent) {
					changed = true
				} else {
					remaining = append(remaining, command)
				}
			}
			if len(remaining) > 0 {
				group["hooks"], _ = json.Marshal(remaining)
				updated, _ := json.Marshal(group)
				kept = append(kept, updated)
			}
		}
		if len(kept) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = kept
		}
	}
	return changed
}

func saveConfig(path string, old []byte, root map[string]json.RawMessage, hooks map[string][]json.RawMessage) error {
	if len(hooks) == 0 {
		delete(root, "hooks")
	} else {
		root["hooks"], _ = json.Marshal(hooks)
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if string(data) == string(old) {
		return nil
	}
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		backup := fmt.Sprintf("%s.bak.%d", path, time.Now().UnixNano())
		if err := os.WriteFile(backup, old, 0o600); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeAtomic(path, data, 0o600)
}

func writeAtomic(path string, data []byte, mode fs.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".larik-integration-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func regularOrAbsent(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s already exists and is not a regular file", path)
	}
	return nil
}
