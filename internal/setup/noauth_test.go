package setup

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"larik/internal/auth"
	"larik/internal/config"
	"larik/internal/provider"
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

func TestRemoteHTTPWithAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	for _, protocol := range []string{"responses", "completions"} {
		t.Run(protocol, func(t *testing.T) {
			received := make(chan string, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received <- r.Header.Get("Authorization")
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer srv.Close()
			// Route a non-loopback URL to the test server without relying on DNS or a network.
			old := http.DefaultTransport
			transport := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}}
			http.DefaultTransport = transport
			defer func() { http.DefaultTransport = old; transport.CloseIdleConnections() }()
			cfg, err := (config.Document{"provider": "openai", "model": "test", "api_type": protocol, "api_base": "http://example.invalid/v1", "auth": "api_key"}).Config()
			if err != nil {
				t.Fatal(err)
			}
			r, err := Build(&cfg, &auth.Store{Root: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			_, sendErr := r.Provider.Send(context.Background(), provider.Request{Instructions: "test"}, func(string) {})
			select {
			case got := <-received:
				if got != "Bearer test-key" {
					t.Fatalf("unexpected authorization header: %q", got)
				}
			default:
				t.Fatalf("HTTP request did not reach server: %v", sendErr)
			}
		})
	}
}
