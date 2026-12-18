package setup

import (
	"testing"

	"larik-rook/internal/auth"
	"larik-rook/internal/config"
	"larik-rook/internal/provider"
)

func build(t *testing.T, prov, model string) (*Result, error) {
	t.Helper()
	cfg := config.Default()
	cfg.Provider, cfg.Model = prov, model
	return Build(&cfg, &auth.Store{Root: t.TempDir()})
}

func TestBuildPicksAdapterByAPIType(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "k")
	t.Setenv("ANTHROPIC_API_KEY", "k")
	t.Setenv("OPENROUTER_API_KEY", "k")
	r, err := build(t, "openai", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Provider.(*provider.Responses); !ok || r.Target.Model.ID == "" || r.Prices == nil {
		t.Fatalf("%T %+v", r.Provider, r.Target.Model)
	}
	if r, err = build(t, "anthropic", "claude-fable-5-2"); err != nil {
		t.Fatal(err)
	} else if _, ok := r.Provider.(*provider.Anthropic); !ok {
		t.Fatalf("%T", r.Provider)
	}
	if r, err = build(t, "openrouter", ""); err != nil {
		t.Fatal(err)
	} else if _, ok := r.Provider.(*provider.Completions); !ok {
		t.Fatalf("%T", r.Provider)
	}
}

func TestBuildNeedsCredentials(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	if _, err := build(t, "openai", ""); err == nil {
		t.Fatal("expected a credentials error")
	}
}

func TestBuildUsesSavedKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	cfg := config.Default()
	store := &auth.Store{Root: t.TempDir()}
	if err := store.SetAPIKey("OPENAI_API_KEY", "saved"); err != nil {
		t.Fatal(err)
	}
	r, err := Build(&cfg, store)
	if err != nil || r.Plan {
		t.Fatalf("%v plan=%v", err, r.Plan)
	}
}

func TestLoopbackHTTPOnly(t *testing.T) {
	for u, want := range map[string]bool{"http://127.0.0.1:4000/v1": true, "http://localhost:4000": true,
		"http://[::1]:1/v1": true, "http://example.com/v1": false, "http://127.0.0.1.evil.com/v1": false,
		"https://127.0.0.1/v1": false, "http://10.0.0.5/v1": false} {
		if got := loopbackHTTP(u); got != want {
			t.Errorf("%s: got %v want %v", u, got, want)
		}
	}
}
