package desktop

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type waitingDatabaseSecrets struct {
	started chan struct{}
	release chan struct{}
}

func (s waitingDatabaseSecrets) Set(string, []byte) error { return nil }
func (s waitingDatabaseSecrets) Get(string) ([]byte, error) {
	close(s.started)
	<-s.release
	return []byte("secret"), nil
}
func (s waitingDatabaseSecrets) Delete(string) error { return nil }

func TestDatabaseMetadataDoesNotWaitForCredential(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "connections.json")
	data := []byte(`{"remote":{"driver":"postgres","host":"localhost","port":5432,"database":"db","user":"reader","has_password":true}}`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	secrets := waitingDatabaseSecrets{started: make(chan struct{}), release: make(chan struct{})}
	store := loadDatabaseStoreMetadata(path, secrets)
	if store.Err() != nil || len(store.Names()) != 1 {
		t.Fatalf("metadata unavailable: %v", store.Err())
	}
	done := make(chan struct{})
	go func() { store.hydrateSecrets(); close(done) }()
	select {
	case <-secrets.started:
	case <-time.After(time.Second):
		t.Fatal("credential loading never started")
	}
	if profile, ok := store.Get("remote"); !ok || profile.Password != "" {
		t.Fatalf("credential loaded before release: %+v", profile)
	}
	close(secrets.release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("credential loading did not finish")
	}
	if profile, _ := store.Get("remote"); profile.Password != "secret" {
		t.Fatal("credential was not hydrated")
	}
}
