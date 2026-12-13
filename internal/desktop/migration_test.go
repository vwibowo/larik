package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	database "larik/internal/desktop/plugins/database/data"
)

func TestClassicDatabaseMigration(t *testing.T) {
	dir := t.TempDir()
	oldPath, newPath, marker := filepath.Join(dir, "old.json"), filepath.Join(dir, "new.json"), filepath.Join(dir, "done")
	legacy := map[string]any{"database_connections": map[string]database.ConnectionConfig{
		"old":  {Driver: "postgres", Host: "localhost", Port: 5432, Database: "db", User: "user", HasPassword: true},
		"same": {Driver: "sqlite", Path: filepath.Join(dir, "classic.db")},
	}}
	old, _ := json.Marshal(legacy)
	if err := os.WriteFile(oldPath, old, 0o600); err != nil {
		t.Fatal(err)
	}
	newer, _ := json.Marshal(map[string]database.ConnectionConfig{"same": {Driver: "sqlite", Path: filepath.Join(dir, "new.db")}})
	if err := os.WriteFile(newPath, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrateClassicDatabase(newPath, oldPath, marker); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(newPath)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]database.ConnectionConfig
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["same"].Path != filepath.Join(dir, "new.db") || !got["old"].HasPassword {
		t.Fatalf("connections: %+v", got)
	}
	if info, err := os.Stat(newPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	if err := migrateClassicDatabase(newPath, oldPath, marker); err != nil {
		t.Fatal(err)
	}
	data2, _ := os.ReadFile(newPath)
	if string(data2) != string(data) {
		t.Fatal("second import changed connections")
	}
}

func TestClassicDatabaseMigrationInvalidSource(t *testing.T) {
	dir := t.TempDir()
	oldPath, newPath, marker := filepath.Join(dir, "old.json"), filepath.Join(dir, "new.json"), filepath.Join(dir, "done")
	if err := os.WriteFile(oldPath, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte(`{"existing":{"driver":"sqlite","path":"/tmp/existing.db"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(newPath)
	if err := migrateClassicDatabase(newPath, oldPath, marker); err == nil || !strings.Contains(err.Error(), "classic") {
		t.Fatalf("error: %v", err)
	}
	after, _ := os.ReadFile(newPath)
	if string(after) != string(before) {
		t.Fatal("current connections changed on failure")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("marker after failed import: %v", err)
	}
	if err := os.WriteFile(oldPath, []byte(`{"database_connections":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrateClassicDatabase(newPath, oldPath, marker); err != nil {
		t.Fatal(err)
	}
}

type migrationSecrets map[string][]byte

func (s migrationSecrets) Set(k string, v []byte) error { s[k] = v; return nil }
func (s migrationSecrets) Get(k string) ([]byte, error) { return s[k], nil }
func (s migrationSecrets) Delete(k string) error        { delete(s, k); return nil }

func TestImportedConnectionReusesCredential(t *testing.T) {
	dir := t.TempDir()
	oldPath, newPath, marker := filepath.Join(dir, "old.json"), filepath.Join(dir, "new.json"), filepath.Join(dir, "done")
	source := []byte(`{"database_connections":{"remote":{"driver":"postgres","host":"localhost","port":5432,"database":"db","user":"reader","has_password":true}}}`)
	if err := os.WriteFile(oldPath, source, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := migrateClassicDatabase(newPath, oldPath, marker); err != nil {
		t.Fatal(err)
	}
	secrets := migrationSecrets{databaseSecretKey("remote"): []byte("saved-secret")}
	store := loadDatabaseStore(newPath, secrets)
	if store.err != nil {
		t.Fatal(store.err)
	}
	profile, ok := store.get("remote")
	if !ok || profile.Password != "saved-secret" {
		t.Fatalf("credential not reused: %+v", profile)
	}
}
