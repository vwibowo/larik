package database

import (
	"testing"

	database "larik/internal/desktop/plugins/database/data"
)

type profileTestStore struct{}

func (profileTestStore) Get(string) (database.ConnectionConfig, bool) {
	return database.ConnectionConfig{}, false
}
func (profileTestStore) All() map[string]database.ConnectionConfig {
	return map[string]database.ConnectionConfig{}
}
func (profileTestStore) Save(map[string]database.ConnectionConfig) error { return nil }

func TestRemoteDraftKeepsPasswordEnvironmentVariable(t *testing.T) {
	for _, tc := range []struct {
		driver, port, ssl string
	}{
		{"postgres", "5432", "prefer"},
		{"mysql", "3306", "required"},
		{"sqlserver", "1433", ""},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			d := NewState()
			defer d.Close()
			d.DraftDriver, d.DraftHost, d.DraftPort = tc.driver, "localhost", tc.port
			d.DraftDatabase, d.DraftUser = "app", "reader"
			d.DraftPasswordEnv, d.DraftSSLMode = "DB_PASSWORD", tc.ssl
			config, err := DraftConfig(d, profileTestStore{})
			if err != nil || config.PasswordEnv != "DB_PASSWORD" {
				t.Fatalf("draft = %+v, %v", config, err)
			}
		})
	}
}
