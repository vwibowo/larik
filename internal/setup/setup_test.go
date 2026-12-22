package setup

import (
	"encoding/json"
	"strings"
	"testing"

	"larik/internal/auth"
	"larik/internal/config"
	"larik/internal/provider"
	"larik/internal/sandbox"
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

func TestBuildACPNeedsNoCatalogOrKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	cfg := config.Default()
	cfg.Provider, cfg.Workdir = "agy", "/work"
	if !IsACP(&cfg) {
		t.Fatal("provider agy selects ACP")
	}
	r, err := Build(&cfg, &auth.Store{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := r.Provider.(*provider.ACP)
	if !ok || p.Command != "agy" || len(p.Args) != 1 || p.Args[0] != "acp" || p.Dir != "/work" || p.Permission != "ask" {
		t.Fatalf("%T %+v", r.Provider, p)
	}
	if r.Target.APIType != ACPType || r.Target.ProviderID != "agy" || r.Target.Model.ID != "default" || r.Prices != nil || !r.Vision {
		t.Fatalf("%+v", r)
	}
	if _, ok := r.Provider.(provider.Delegating); !ok {
		t.Fatal("must be delegating")
	}
	// A session that recorded "default" must not ask the agent for a model of that name.
	cfg.Model = "default"
	r, _ = Build(&cfg, &auth.Store{Root: t.TempDir()})
	if r.Provider.(*provider.ACP).Model != "" {
		t.Fatal(`"default" means the agent's own choice`)
	}
	cfg.Model = "gemini-helium-high"
	r, _ = Build(&cfg, &auth.Store{Root: t.TempDir()})
	if r.Provider.(*provider.ACP).Model != "gemini-helium-high" || r.Target.Model.ID != "gemini-helium-high" {
		t.Fatalf("%+v", r.Target)
	}
}

func TestBuildACPValidatesItsSettings(t *testing.T) {
	cfg := config.Default()
	cfg.Provider, cfg.ACP.Permission = "agy", "sometimes"
	if _, err := Build(&cfg, &auth.Store{Root: t.TempDir()}); err == nil {
		t.Fatal("an unknown permission must stop startup")
	}
	cfg = config.Default()
	cfg.APIType = "acp" // another agent: it must say how to start it
	if _, err := Build(&cfg, &auth.Store{Root: t.TempDir()}); err == nil {
		t.Fatal("api_type acp without a command must be an error")
	}
	cfg.ACP = config.ACPSettings{Command: "other-agent", Args: []string{"serve"}, Permission: "allow"}
	r, err := Build(&cfg, &auth.Store{Root: t.TempDir()})
	if err != nil || r.Provider.(*provider.ACP).Command != "other-agent" || r.Provider.(*provider.ACP).Permission != "allow" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestBuildClaudeNeedsNoCatalogOrKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	cfg := config.Default()
	cfg.Provider, cfg.Workdir = "claude-code", "/work"
	if !IsClaude(&cfg) || !IsDelegated(&cfg) || IsACP(&cfg) {
		t.Fatal("provider claude-code selects the Claude Code CLI")
	}
	r, err := Build(&cfg, &auth.Store{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	p, ok := r.Provider.(*provider.ClaudeCode)
	if !ok || p.Dir != "/work" || p.Permission != "rook" || p.Sandbox || p.Model != "" {
		t.Fatalf("%T %+v", r.Provider, p) // unset permission follows larik's own policy; its sandbox is off
	}
	if v, key := DelegatedPermission(&cfg); v != "rook" || key != "claude.permission" {
		t.Fatal(v, key)
	}
	cfg.Sandbox.Mode = "project"
	if r, err := Build(&cfg, &auth.Store{Root: t.TempDir()}); err != nil || !r.Provider.(*provider.ClaudeCode).Sandbox {
		t.Fatalf("sandbox.mode project reaches the rook policy: %v", err)
	}
	cfg.Sandbox.Mode = "off"
	if r.Target.APIType != ClaudeType || r.Target.ProviderID != "claude-code" || r.Target.Model.ID != "default" || r.Prices != nil || !r.Vision {
		t.Fatalf("%+v", r)
	}
	if _, ok := r.Provider.(provider.Delegating); !ok {
		t.Fatal("must be delegating")
	}
	if _, ok := r.Provider.(provider.ModelSwitcher); !ok {
		t.Fatal("must switch models")
	}
	cfg.Model = "haiku"
	cfg.Claude = config.ClaudeSettings{Command: "my-claude", Args: []string{"--add-dir", "x"}, Permission: "allow"}
	r, _ = Build(&cfg, &auth.Store{Root: t.TempDir()})
	p = r.Provider.(*provider.ClaudeCode)
	if p.Model != "haiku" || p.Command != "my-claude" || p.Permission != "allow" || len(p.Args) != 2 || r.Target.Model.ID != "haiku" {
		t.Fatalf("%+v", p)
	}
	if v, key := DelegatedPermission(&cfg); v != "allow" || key != "claude.permission" {
		t.Fatalf("%q %q", v, key)
	}
	cfg.Claude.Permission = "sometimes"
	if _, err := Build(&cfg, &auth.Store{Root: t.TempDir()}); err == nil {
		t.Fatal("an unknown permission must stop startup")
	}
	cfg.Provider, cfg.Claude.Permission = "agy", ""
	if _, key := DelegatedPermission(&cfg); key != "acp.permission" || !IsDelegated(&cfg) {
		t.Fatalf("%q", key)
	}
}

func TestAgentsAreRefusedWhileLimitsAreOnUnlessAllowed(t *testing.T) {
	cfg := config.Default()
	cfg.Provider = "claude-code"
	err := CheckAgents(&cfg, true)
	if err == nil || !strings.Contains(err.Error(), `"allow_agents": true`) {
		t.Fatalf("the refusal must name the line to add: %v", err)
	}
	if CheckAgents(&cfg, false) != nil {
		t.Fatal("nothing is on: nothing to refuse")
	}
	cfg.Sandbox.AllowAgents = true
	if CheckAgents(&cfg, true) != nil {
		t.Fatal("allow_agents lets an agent be used with limits on")
	}
	cfg = config.Default() // a model provider is never refused: the limits apply to it
	cfg.Provider = "anthropic"
	if CheckAgents(&cfg, true) != nil {
		t.Fatal("limits apply to model providers; nothing to refuse")
	}
	cfg.Provider = "agy"
	if CheckAgents(&cfg, true) == nil {
		t.Fatal("agy is an agent too")
	}
}

func TestAgentEnvAllowNamesOnlyTheAgentsOwnSignIn(t *testing.T) {
	cfg := config.Default()
	cfg.Provider = "claude-code"
	if got := strings.Join(AgentEnvAllow(&cfg), " "); got != "ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN" {
		t.Fatal(got)
	}
	cfg.Provider = "agy"
	if got := strings.Join(AgentEnvAllow(&cfg), " "); got != "GEMINI_API_KEY GOOGLE_API_KEY GOOGLE_APPLICATION_CREDENTIALS" {
		t.Fatal(got)
	}
	cfg.Provider = "anthropic" // a model provider runs no agent process
	if AgentEnvAllow(&cfg) != nil {
		t.Fatal("nothing to allow for a model provider")
	}
}

func TestExplicitDefaultValuedConnectionOverrides(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "only-this-key")
	t.Setenv("OPENROUTER_API_KEY", "")
	cfg, e := (config.Document{"provider": "openrouter", "api_type": "responses", "api_key_env": "OPENAI_API_KEY"}).Config()
	if e != nil {
		t.Fatal(e)
	}
	r, e := Build(&cfg, &auth.Store{Root: t.TempDir()})
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := r.Provider.(*provider.Responses); !ok {
		t.Fatal("explicit Responses protocol ignored because it equals the built-in default")
	}
	cfg, e = (config.Document{"provider": "anthropic", "api_base": "https://api.openai.com/v1", "api_key_env": "OPENAI_API_KEY"}).Config()
	if e != nil {
		t.Fatal(e)
	}
	r, e = Build(&cfg, &auth.Store{Root: t.TempDir()})
	if e != nil || r.Target.BaseURL != "https://api.openai.com/v1" {
		t.Fatal("explicit default-valued endpoint ignored")
	}
}

func TestACPExplicitArgumentsSurviveDefaultCommand(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {}} {
		cfg := config.Default()
		cfg.Provider = "agy"
		cfg.ACP.Args = args
		r, e := Build(&cfg, &auth.Store{Root: t.TempDir()})
		if e != nil {
			t.Fatal(e)
		}
		p := r.Provider.(*provider.ACP)
		if p.Command != "agy" || len(p.Args) != len(args) {
			t.Fatal("explicit arguments were replaced by defaults")
		}
		for i := range args {
			if p.Args[i] != args[i] {
				t.Fatal("explicit arguments changed")
			}
		}
	}
	// Custom path to agy without explicit args still defaults to ["acp"].
	cfg := config.Default()
	cfg.Provider = "agy"
	cfg.ACP.Command = "/opt/agy/agy"
	r, e := Build(&cfg, &auth.Store{Root: t.TempDir()})
	if e != nil {
		t.Fatal(e)
	}
	p := r.Provider.(*provider.ACP)
	if p.Command != "/opt/agy/agy" || len(p.Args) != 1 || p.Args[0] != "acp" {
		t.Fatalf("got command=%q args=%v, want /opt/agy/agy [acp]", p.Command, p.Args)
	}
}

// Under the rook policy Claude Code sandboxes its own Bash, so the project sandbox does not need allow_agents for
// it. Any other policy, or any other agent, still does.
func TestClaudeUnderRookIsAllowedWithTheProjectSandbox(t *testing.T) {
	cfg := config.Default()
	cfg.Provider, cfg.Sandbox.Mode = "claude-code", "project"
	if err := CheckAgents(&cfg, true); err != nil {
		t.Fatalf("rook (the default) with mode project: %v", err)
	}
	cfg.Claude.Permission = "ask"
	if err := CheckAgents(&cfg, true); err == nil || !strings.Contains(err.Error(), `claude.permission "rook"`) {
		t.Fatalf("ask leaves Bash unconfined; the refusal names the rook route: %v", err)
	}
	cfg.Claude.Permission, cfg.Sandbox.Mode = "rook", "off"
	if CheckAgents(&cfg, true) == nil {
		t.Fatal("bash_env limits without the sandbox: rook confines nothing")
	}
	cfg.Provider, cfg.Sandbox.Mode = "agy", "project"
	if CheckAgents(&cfg, true) == nil {
		t.Fatal("agy has no sandbox of its own")
	}
}

func TestClaudeSandboxSettingsFollowTheNetworkPolicy(t *testing.T) {
	type net struct {
		AllowLocalBinding bool     `json:"allowLocalBinding"`
		AllowedDomains    []string `json:"allowedDomains"`
		DeniedDomains     []string `json:"deniedDomains"`
		AllowUnixSockets  []string `json:"allowUnixSockets"`
	}
	type doc struct {
		Sandbox struct {
			Enabled, AutoAllowBashIfSandboxed bool
			Filesystem                        struct{ AllowWrite, AllowRead, DenyRead []string }
			Network                           net
		}
	}
	parse := func(p sandbox.AgentPolicy) doc {
		var d doc
		if err := json.Unmarshal([]byte(ClaudeSandboxSettings(p)), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := parse(sandbox.AgentPolicy{Write: []string{"/c"}, AllowRead: []string{"/r"}, DenyRead: []string{"/d"}, Sockets: []string{"/s"}, Network: "all"})
	s := d.Sandbox
	if !s.Enabled || !s.AutoAllowBashIfSandboxed || s.Filesystem.AllowWrite[0] != "/c" || s.Filesystem.AllowRead[0] != "/r" ||
		s.Filesystem.DenyRead[0] != "/d" || s.Network.AllowUnixSockets[0] != "/s" {
		t.Fatalf("%+v", s)
	}
	if !s.Network.AllowLocalBinding || len(s.Network.AllowedDomains) != 1 || s.Network.AllowedDomains[0] != "*" || s.Network.DeniedDomains != nil {
		t.Fatalf("all: %+v", s.Network)
	}
	if n := parse(sandbox.AgentPolicy{Network: "local"}).Sandbox.Network; !n.AllowLocalBinding || n.AllowedDomains != nil || n.DeniedDomains != nil {
		t.Fatalf("local: %+v", n)
	}
	if n := parse(sandbox.AgentPolicy{Network: "none"}).Sandbox.Network; n.AllowLocalBinding || n.DeniedDomains[0] != "*" || n.AllowedDomains != nil {
		t.Fatalf("none: %+v", n)
	}
}
