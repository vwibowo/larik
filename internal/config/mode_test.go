package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModeConfig(t *testing.T) {
	for _, tc := range []struct {
		body, want string
		invalid    bool
	}{
		{`{}`, "build", false}, {`{"mode":"plan"}`, "plan", false},
		{`{"mode":"build"}`, "build", false}, {`{"mode":""}`, "build", false},
		{`{"mode":"write"}`, "", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(home)
			if tc.invalid {
				if err == nil {
					t.Fatal("invalid mode accepted")
				}
				return
			}
			if err != nil || cfg.EffectiveMode() != tc.want {
				t.Fatalf("%q %v", cfg.EffectiveMode(), err)
			}
		})
	}
}
