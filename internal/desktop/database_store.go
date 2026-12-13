package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/egoist/mygo"

	database "larik/internal/desktop/plugins/database/data"
	"larik/internal/desktop/rex"
)

const databaseSecretService = "Larik Desktop Database"

type databaseSecrets interface {
	Set(string, []byte) error
	Get(string) ([]byte, error)
	Delete(string) error
}

type systemDatabaseSecrets struct{}

func (systemDatabaseSecrets) Set(k string, v []byte) error {
	return mygo.Secrets.Service(databaseSecretService).Set(k, v)
}
func (systemDatabaseSecrets) Get(k string) ([]byte, error) {
	return mygo.Secrets.Service(databaseSecretService).Get(k)
}
func (systemDatabaseSecrets) Delete(k string) error {
	return mygo.Secrets.Service(databaseSecretService).Delete(k)
}

type databaseStore struct {
	mu       sync.RWMutex
	path     string
	secrets  databaseSecrets
	profiles map[string]database.ConnectionConfig
	manager  *database.Manager
	err      error
}

func databaseStorePath() string            { return filepath.Join(rex.Dir(), "database-connections-v2.json") }
func databaseSecretKey(name string) string { return "connection:" + name }

func loadDatabaseStore(path string, secrets databaseSecrets) *databaseStore {
	s := loadDatabaseStoreMetadata(path, secrets)
	s.hydrateSecrets()
	return s
}

// loadDatabaseStoreMetadata keeps Keychain access off the UI thread. Connection
// names and nonsecret fields are ready while saved passwords are fetched.
func loadDatabaseStoreMetadata(path string, secrets databaseSecrets) *databaseStore {
	s := &databaseStore{path: path, secrets: secrets, profiles: map[string]database.ConnectionConfig{}}
	b, err := os.ReadFile(path)
	if err == nil {
		s.err = json.Unmarshal(b, &s.profiles)
	} else if !errors.Is(err, os.ErrNotExist) {
		s.err = err
	}
	if s.err != nil {
		return s
	}
	s.manager, s.err = database.New(s.profiles, "/")
	return s
}

func (s *databaseStore) hydrateSecrets() {
	s.mu.RLock()
	profiles := maps.Clone(s.profiles)
	s.mu.RUnlock()
	for name, profile := range profiles {
		if !profile.HasPassword {
			continue
		}
		secret, err := s.secrets.Get(databaseSecretKey(name))
		s.mu.Lock()
		current, exists := s.profiles[name]
		if exists && current == profile && current.HasPassword && current.Password == "" {
			if err != nil {
				current.PasswordError = "Saved password is unavailable in the system credential store."
			} else {
				current.Password = string(secret)
				current.PasswordError = ""
			}
			s.profiles[name] = current
			if s.manager != nil {
				if replaceErr := s.manager.Replace(s.profiles); replaceErr != nil {
					s.err = replaceErr
				}
			}
		}
		s.mu.Unlock()
	}
}

func (s *databaseStore) names() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.profiles))
	for name := range s.profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (s *databaseStore) get(name string) (database.ConnectionConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.profiles[name]
	return p, ok
}

func (s *databaseStore) save(next map[string]database.ConnectionConfig) error {
	for _, p := range next {
		if p.Driver == "sqlite" && !filepath.IsAbs(p.Path) {
			return errors.New("SQLite connection needs an absolute file path")
		}
	}
	if _, err := database.New(next, "/"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := maps.Clone(s.profiles)
	next = maps.Clone(next)
	for name, p := range next {
		if p.Password != "" {
			if err := s.secrets.Set(databaseSecretKey(name), []byte(p.Password)); err != nil {
				return errors.New("Could not save password in the system credential store")
			}
			p.HasPassword, p.PasswordError = true, ""
			next[name] = p
		}
	}
	persisted := maps.Clone(next)
	for name, p := range persisted {
		p.Password, p.PasswordError = "", ""
		persisted[name] = p
	}
	b, err := json.MarshalIndent(persisted, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".databaseState()-connections-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	if s.manager == nil {
		s.manager, err = database.New(next, "/")
	} else {
		err = s.manager.Replace(next)
	}
	if err != nil {
		return err
	}
	s.profiles, s.err = next, nil
	for name, previous := range old {
		current, exists := next[name]
		if previous.HasPassword && (!exists || !current.HasPassword) {
			if err := s.secrets.Delete(databaseSecretKey(name)); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
				return fmt.Errorf("connection saved, but its old password could not be removed: %w", err)
			}
		}
	}
	return nil
}

func (s *databaseStore) managerAndError() (*database.Manager, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.manager, s.err
}

// The imported database form and runtime use this narrow store interface.
func (s *databaseStore) Names() []string                                   { return s.names() }
func (s *databaseStore) Get(name string) (database.ConnectionConfig, bool) { return s.get(name) }
func (s *databaseStore) All() map[string]database.ConnectionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.profiles)
}
func (s *databaseStore) Save(next map[string]database.ConnectionConfig) error { return s.save(next) }
func (s *databaseStore) Manager() *database.Manager {
	m, _ := s.managerAndError()
	return m
}
func (s *databaseStore) Err() error {
	_, err := s.managerAndError()
	return err
}
