package main

import (
	"os"
	"path/filepath"
	"testing"

	"larik/internal/config"
)

func TestProviderConfigDropsLaunchConnectionOverrides(t *testing.T) {
	home := t.TempDir()
	seed := `{"api_type":"messages","api_base":"http://localhost:1234/v1","api_key_env":"OLD_KEY","auth":"none","reasoning_effort":"high"}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	launch, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	next := providerConfig(launch)
	defaults := config.Default()
	if next.APIBase != defaults.APIBase || next.APIType != defaults.APIType || next.APIKeyEnv != defaults.APIKeyEnv {
		t.Fatalf("stale connection: %+v", next)
	}
	for _, path := range []string{"api_base", "api_type", "api_key_env"} {
		if next.HasOverride(path) {
			t.Fatalf("explicit override retained: %s", path)
		}
		if !launch.HasOverride(path) {
			t.Fatalf("original launch config mutated: %s", path)
		}
	}
	if next.Auth != "none" || next.ReasoningEffort != "high" {
		t.Fatal("unrelated settings lost")
	}
}
