package setup

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"larik/internal/auth"
	"larik/internal/catalog"
	"larik/internal/config"
	"larik/internal/provider"
)

type seen struct {
	path, auth, team string
	body             map[string]any
}

func gateway(t *testing.T) (*httptest.Server, chan seen) {
	got := make(chan seen, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		got <- seen{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Team"), body}
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func loadCustom(t *testing.T, doc map[string]any) config.Config {
	t.Helper()
	home := t.TempDir()
	b, _ := json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(home, "config.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { catalog.SetCustom(nil) })
	return cfg
}

func TestCustomProvider(t *testing.T) {
	t.Setenv("MY_GATEWAY_KEY", "gw-secret")
	t.Setenv("TEAM", "infra")
	srv, got := gateway(t)
	cfg := loadCustom(t, map[string]any{
		"provider": "my-gateway",
		"custom_providers": map[string]any{"my-gateway": map[string]any{
			"name": "My Gateway", "api_base": srv.URL + "/v1", "api_key_env": "MY_GATEWAY_KEY",
			"headers": map[string]any{"X-Team": "${TEAM}"},
			"models": []any{
				map[string]any{"id": "big", "context_window": 262144, "max_output_tokens": 8000, "vision": true,
					"price_in": 0.4, "price_out": 1.6},
				map[string]any{"id": "small", "context_window": 32768},
			},
		}},
	})
	r, err := Build(&cfg, &auth.Store{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Target.Custom || r.Target.Model.ID != "big" || r.Target.APIType != "completions" {
		t.Fatalf("target = %+v", r.Target)
	}
	if cfg.ContextWindow == nil || *cfg.ContextWindow != 262144 || !r.Vision || r.Prices == nil || r.Prices.In != 0.4 || r.Prices.Cached != 0.4 {
		t.Fatalf("window %v, vision %v, prices %+v", cfg.ContextWindow, r.Vision, r.Prices)
	}
	_, _ = r.Provider.Send(context.Background(), provider.Request{Instructions: "test"}, func(string) {})
	s := <-got
	if s.path != "/v1/chat/completions" || s.auth != "Bearer gw-secret" || s.team != "infra" || s.body["model"] != "big" {
		t.Fatalf("request = %+v", s)
	}
	if s.body["max_completion_tokens"] != float64(8000) && s.body["max_tokens"] != float64(8000) {
		t.Fatalf("model output limit not sent: %v", s.body)
	}

	// As /model does: another of its models, with its own window and no carried-over output limit.
	c := cfg
	c.Model, c.ContextWindow = "small", nil
	r2, err := Build(&c, &auth.Store{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if *c.ContextWindow != 32768 || r2.Vision || r2.Prices != nil || cfg.MaxOutputTokens != nil {
		t.Fatalf("switch: window %d, vision %v, prices %+v, max out %v", *c.ContextWindow, r2.Vision, r2.Prices, cfg.MaxOutputTokens)
	}
}

func TestCustomProviderWithoutKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "must-not-leak")
	srv, got := gateway(t)
	cfg := loadCustom(t, map[string]any{
		"provider": "local", "model": "qwen",
		"custom_providers": map[string]any{"local": map[string]any{"api_base": srv.URL + "/v1"}},
	})
	r, err := Build(&cfg, &auth.Store{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if r.Auth != "no auth" {
		t.Fatalf("auth = %q", r.Auth)
	}
	_, _ = r.Provider.Send(context.Background(), provider.Request{Instructions: "test"}, func(string) {})
	if s := <-got; s.auth != "" || s.body["model"] != "qwen" {
		t.Fatalf("request = %+v", s)
	}
}

func TestCustomProviderNeedsModel(t *testing.T) {
	cfg := loadCustom(t, map[string]any{
		"provider":         "local",
		"custom_providers": map[string]any{"local": map[string]any{"api_base": "http://127.0.0.1:1/v1"}},
	})
	if _, err := Build(&cfg, &auth.Store{Root: t.TempDir()}); err == nil {
		t.Fatal("a custom provider with no model built")
	}
}

func TestCustomModelReasoningEffort(t *testing.T) {
	srv, got := gateway(t)
	cfg := loadCustom(t, map[string]any{
		"provider": "local", "reasoning_effort": "high",
		"custom_providers": map[string]any{"local": map[string]any{"api_base": srv.URL + "/v1", "models": []any{
			map[string]any{"id": "thinker", "reasoning_effort": "low"},
			map[string]any{"id": "plain", "reasoning_effort": "off"},
			map[string]any{"id": "default"},
		}}},
	})
	for model, want := range map[string]any{"thinker": "low", "plain": nil, "default": "high"} {
		c := cfg
		c.Model = model
		r, err := Build(&c, &auth.Store{Root: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = r.Provider.Send(context.Background(), provider.Request{Instructions: "test"}, func(string) {})
		if s := <-got; s.body["reasoning_effort"] != want {
			t.Errorf("%s: reasoning_effort = %v, want %v", model, s.body["reasoning_effort"], want)
		}
	}
}
