package setup

import (
	"larik-rook/internal/auth"
	"larik-rook/internal/config"
	"strings"
	"testing"
)

func TestPlanRejectsDelegatedBeforeStartup(t *testing.T) {
	for _, name := range []string{"agy", "claude-code"} {
		cfg := config.Default()
		cfg.Provider, cfg.Mode = name, "plan"
		if _, err := Build(&cfg, &auth.Store{Root: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "Plan mode") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
