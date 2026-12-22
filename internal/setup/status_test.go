package setup

import (
	"larik-rook/internal/auth"
	"larik-rook/internal/config"
	"testing"
)

func TestRuntimeUsesResolvedAuthCategory(t *testing.T) {
	for _, category := range []string{"api_key", "none"} {
		t.Run(category, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", "synthetic-test-key")
			cfg := config.Default()
			cfg.Auth = category
			r, err := Build(&cfg, &auth.Store{Root: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			want := "API key"
			if category == "none" {
				want = "no auth"
			}
			if got := r.Runtime(); got.Auth != want || got.Effort != "high" {
				t.Fatal(got)
			}
		})
	}
}
