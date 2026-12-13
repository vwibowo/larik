package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"larik/internal/desktop/rex"
)

// transitionLegacyDesktop starts the new layout format once. The version in
// the server-owned layout is the completion marker, written only after the
// old server and its sessions have stopped.
func transitionLegacyDesktop(client *rex.Client, hello rex.Hello) (*rex.Client, rex.Hello, error) {
	return transitionWithRestart(client, hello, (*rex.Client).Restart)
}

func transitionWithRestart(client *rex.Client, hello rex.Hello, restart func(*rex.Client, int) (*rex.Client, error)) (*rex.Client, rex.Hello, error) {
	if hello.Version != rex.ProtocolVersion {
		return nil, hello, fmt.Errorf("Desktop session server protocol %d is incompatible with %d", hello.Version, rex.ProtocolVersion)
	}
	raw, err := client.Layout()
	if err != nil {
		return nil, hello, err
	}
	var current struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &current) == nil && current.SchemaVersion == 2 {
		return client, hello, nil
	}
	if len(raw) > 0 {
		backup := filepath.Join(rex.Dir(), "layout.pre-plugins.json")
		file, err := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			_, err = file.Write(raw)
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				_ = os.Remove(backup)
			}
		}
		if errors.Is(err, os.ErrExist) {
			info, statErr := os.Stat(backup)
			if statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				return nil, hello, fmt.Errorf("existing Desktop layout backup is unusable: %s", backup)
			}
		} else if err != nil {
			return nil, hello, fmt.Errorf("back up old Desktop layout: %w", err)
		}
	}
	// Restart ends every old terminal program. Failure leaves the legacy
	// layout in place so the transition can be retried.
	client, err = restart(client, hello.PID)
	if err != nil {
		return nil, hello, fmt.Errorf("stop old Desktop sessions: %w", err)
	}
	hello, err = client.Hello()
	if err != nil {
		client.Close()
		return nil, hello, err
	}
	if hello.Version != rex.ProtocolVersion {
		client.Close()
		return nil, hello, fmt.Errorf("new Desktop session server protocol %d is incompatible", hello.Version)
	}
	fresh, err := json.Marshal(savedLayout{SchemaVersion: 2, Tabs: []savedTab{}})
	if err == nil {
		err = client.SetLayout(fresh)
	}
	if err != nil {
		client.Close()
		return nil, hello, fmt.Errorf("save fresh Desktop layout: %w", err)
	}
	return client, hello, nil
}
