package desktop

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"larik/internal/desktop/integration"
	"larik/internal/larikdir"
)

// CleanupClassic removes only classic integrations carrying Larik ownership markers.
func CleanupClassic(out io.Writer, apply, forceHost bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	tabs, exists, hostErr := classicHost("list")
	if hostErr != nil && apply {
		return fmt.Errorf("inspect classic host before cleanup: %w", hostErr)
	}
	active := false
	for _, tab := range tabs {
		if !tab.Exited {
			active = true
			break
		}
	}
	if apply && exists && active && !forceHost {
		return errors.New("classic host has active tabs; use --apply --force-host to stop them")
	}
	var problems []error
	action := "found"
	if apply {
		action = "removed"
	}
	for _, agent := range integration.Agents() {
		installed, err := integration.HookInstalled(home, agent)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s hook: %w", agent, err))
			continue
		}
		if installed {
			if apply {
				if err := integration.RemoveHook(home, agent); err != nil {
					problems = append(problems, err)
					continue
				}
			}
			fmt.Fprintf(out, "%s classic %s hook\n", action, agent)
		}
	}
	// Skills earlier versions wrote; their commands and binary are gone.
	for _, name := range []string{"larik-desktop", "larik-desktop-browser", "larik-native-browser", "larik-workspace", "larik-database"} {
		dir := filepath.Join(home, ".agents", "skills", name)
		path := filepath.Join(dir, "SKILL.md")
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !strings.Contains(string(data), "<!-- Managed by Larik Desktop.") {
			fmt.Fprintf(out, "skipped unverified skill %s\n", path)
			continue
		}
		link := filepath.Join(home, ".claude", "skills", name)
		if apply {
			if target, err := os.Readlink(link); err == nil && target == dir {
				if err := os.Remove(link); err != nil {
					problems = append(problems, err)
				}
			}
			if err := os.Remove(path); err != nil {
				problems = append(problems, err)
				continue
			}
			_ = os.Remove(dir)
		}
		fmt.Fprintf(out, "%s classic skill %s\n", action, name)
	}
	// Launchers earlier versions installed, known by their bundle IDs.
	for _, old := range []struct{ name, bundle string }{
		{"Larik.app", "dev.larik.desktop"},
		{"larik-desktop.app", "dev.larik.terminal"},
	} {
		app := filepath.Join(home, "Applications", old.name)
		data, err := os.ReadFile(filepath.Join(app, "Contents", "Info.plist"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		info, infoErr := os.Lstat(app)
		launcher, launcherErr := os.ReadFile(filepath.Join(app, "Contents", "MacOS", "larik-desktop"))
		if infoErr != nil || !info.IsDir() || launcherErr != nil || !strings.Contains(string(launcher), "desktop") || !strings.Contains(string(data), "<string>"+old.bundle+"</string>") {
			fmt.Fprintf(out, "skipped unverified launcher %s\n", app)
			continue
		}
		if !apply {
			fmt.Fprintf(out, "found classic launcher %s\n", app)
			continue
		}
		if err := os.RemoveAll(app); err != nil {
			problems = append(problems, err)
			continue
		}
		fmt.Fprintf(out, "removed classic launcher %s\n", app)
	}
	if hostErr != nil {
		problems = append(problems, fmt.Errorf("classic host: %w", hostErr))
	}
	if exists && hostErr == nil {
		if !apply {
			if active {
				fmt.Fprintln(out, "found active classic host (requires --apply --force-host)")
			} else {
				fmt.Fprintln(out, "found idle classic host")
			}
		}
		if apply {
			if _, _, err := classicHost("stop"); err != nil {
				problems = append(problems, err)
			} else {
				fmt.Fprintln(out, "stopped classic host")
			}
		}
	}
	if !apply {
		fmt.Fprintln(out, "Run larik desktop cleanup-classic --apply to remove verified items.")
	}
	return errors.Join(problems...)
}

type classicHostTab struct {
	Exited bool `json:"exited"`
}

func classicHost(op string) ([]classicHostTab, bool, error) {
	sum := sha256.Sum256([]byte(larikdir.Data()))
	name := "larik-desktop-host-" + hex.EncodeToString(sum[:6]) + ".sock"
	dir := os.TempDir()
	if len(filepath.Join(dir, name)) > 100 && runtime.GOOS != "windows" {
		dir = "/tmp"
	}
	conn, err := net.DialTimeout("unix", filepath.Join(dir, name), time.Second)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "connection refused") {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(map[string]string{"op": op}); err != nil {
		return nil, true, err
	}
	var reply struct {
		Error string           `json:"error"`
		Tabs  []classicHostTab `json:"tabs"`
	}
	if err := json.NewDecoder(bufio.NewReader(conn)).Decode(&reply); err != nil {
		return nil, true, err
	}
	if reply.Error != "" {
		return nil, true, errors.New(reply.Error)
	}
	return reply.Tabs, true, nil
}
