package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	database "larik/internal/desktop/plugins/database/data"
	"larik/internal/desktop/rex"
	"larik/internal/larikdir"
)

func classicDatabasePath() string {
	return filepath.Join(larikdir.Config(), "desktop-databases.json")
}
func classicMigrationMarker() string {
	return filepath.Join(rex.Dir(), "classic-database-import-v1")
}

// migrateClassicDatabase imports connection definitions only. Both Desktop
// implementations use the same credential service and connection:NAME keys.
func migrateClassicDatabase(newPath, oldPath, marker string) error {
	if _, err := os.Stat(marker); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	legacy := map[string]database.ConnectionConfig{}
	old, err := os.ReadFile(oldPath)
	if err == nil {
		if len(old) > 1<<20 {
			return errors.New("classic connection file is too large")
		}
		var saved struct {
			Connections map[string]database.ConnectionConfig `json:"database_connections"`
		}
		if err := json.Unmarshal(old, &saved); err != nil {
			return fmt.Errorf("read classic connections: %w", err)
		}
		if saved.Connections == nil {
			return errors.New("classic connections file lacks database_connections; fix or move it, then restart Larik Desktop")
		}
		legacy = saved.Connections
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read classic connections: %w", err)
	}
	current := map[string]database.ConnectionConfig{}
	data, err := os.ReadFile(newPath)
	if err == nil {
		if len(data) > 1<<20 {
			return errors.New("current connection file is too large")
		}
		if err := json.Unmarshal(data, &current); err != nil {
			return fmt.Errorf("read current connections: %w", err)
		}
		if current == nil {
			current = map[string]database.ConnectionConfig{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read current connections: %w", err)
	}
	added := 0
	for name, connection := range legacy {
		if _, exists := current[name]; !exists {
			current[name] = connection
			added++
		}
	}
	if _, err := database.New(current, "/"); err != nil {
		return fmt.Errorf("validate imported connections: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o700); err != nil {
		return err
	}
	if added > 0 {
		encoded, err := json.MarshalIndent(current, "", "  ")
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(newPath), ".connections-import-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		if err := tmp.Chmod(0o600); err != nil {
			tmp.Close()
			return err
		}
		if _, err := tmp.Write(encoded); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := os.Rename(tmp.Name(), newPath); err != nil {
			return err
		}
	}
	return os.WriteFile(marker, []byte("imported\n"), 0o600)
}
