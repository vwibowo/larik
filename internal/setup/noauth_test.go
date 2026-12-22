package setup

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"larik-rook/internal/auth"
	"larik-rook/internal/config"
	"larik-rook/internal/provider"
)

func TestNoAuthenticationSendsNoCredentials(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "exported-openai-secret")
	t.Setenv("ANTHROPIC_API_KEY", "exported-anthropic-secret")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "exported-bearer-secret")
	for _, protocol := range []string{"responses", "completions", "messages"} {
		t.Run(protocol, func(t *testing.T) {
			received := make(chan http.Header, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received <- r.Header.Clone()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(400)
				_, _ = w.Write([]byte(`{"error":{"message":"test complete"}}`))
			}))
			defer srv.Close()
			cfg, e := (config.Document{"provider": "openai", "model": "test", "api_type": protocol, "api_base": srv.URL, "auth": "none"}).Config()
			if e != nil {
				t.Fatal(e)
			}
			r, e := Build(&cfg, &auth.Store{Root: t.TempDir()})
			if e != nil || r.Plan {
				t.Fatalf("no-auth setup failed: %v", e)
			}
			_, _ = r.Provider.Send(context.Background(), provider.Request{Instructions: "test"}, func(string) {})
			select {
			case h := <-received:
				if h.Get("Authorization") != "" || h.Get("X-Api-Key") != "" {
					t.Fatal("no-auth request carried a credential")
				}
			default:
				t.Fatal("no request received")
			}
		})
	}
}
func TestChatGPTModeDoesNotSilentlyBecomeAPIKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "test")
	cfg := config.Default()
	cfg.Provider = "anthropic"
	cfg.Auth = "chatgpt"
	if _, e := Build(&cfg, &auth.Store{Root: t.TempDir()}); e == nil {
		t.Fatal("ChatGPT mode silently fell back to API key")
	}
}
