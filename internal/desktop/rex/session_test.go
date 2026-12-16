package rex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionEnvExcludesDatabaseCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	data := []byte(`{"remote":{"driver":"postgres","url_env":"TEST_DB_URL_SECRET","dsn_env":"TEST_DB_DSN_SECRET","password_env":"TEST_DB_PASSWORD_SECRET"}}`)
	if err := os.WriteFile(filepath.Join(dir, "database-connections.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "database-connections-v2.json"), []byte(`{"new":{"password_env":"TEST_DB_V2_SECRET"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TEST_DB_URL_SECRET", "TEST_DB_DSN_SECRET", "TEST_DB_PASSWORD_SECRET", "TEST_DB_V2_SECRET"} {
		t.Setenv(name, "hidden")
	}
	env := sessionEnv("test", []string{"TEST_DB_PASSWORD_SECRET=extra", "SAFE_VARIABLE=visible", "TERM=wrong", "LARIK_DESKTOP_SESSION=wrong"}, "")
	joined := strings.Join(env, "\n")
	for _, name := range []string{"TEST_DB_URL_SECRET=", "TEST_DB_DSN_SECRET=", "TEST_DB_PASSWORD_SECRET=", "TEST_DB_V2_SECRET="} {
		if strings.Contains(joined, name) {
			t.Fatalf("secret environment reached shell: %s", name)
		}
	}
	if !strings.Contains(joined, "SAFE_VARIABLE=visible") || !strings.Contains(joined, "LARIK_DESKTOP_CONTROL=") {
		t.Fatal("session environment missing nonsecret values")
	}
	if strings.Contains(joined, "TERM=wrong") || strings.Contains(joined, "LARIK_DESKTOP_SESSION=wrong") || !strings.Contains(joined, "LARIK_DESKTOP_SESSION=test") {
		t.Fatal("window environment overrode terminal identity")
	}
}
