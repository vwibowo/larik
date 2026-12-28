// Package setup turns config + catalog + credentials into a ready provider.
package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"
	"github.com/anthropics/anthropic-sdk-go/option"
	oaopt "github.com/openai/openai-go/v4/option"

	"larik/internal/agent"
	"larik/internal/auth"
	"larik/internal/catalog"
	"larik/internal/config"
	"larik/internal/provider"
	"larik/internal/sandbox"
	"larik/internal/trace"
)

// Result is a provider plus what the agent needs to meter it.
type Result struct {
	Provider provider.Provider
	Prices   *agent.Prices
	Target   catalog.Target
	Auth     string // resolved credential category only, never credential contents
	Plan     bool   // signed in with ChatGPT
	Vision   bool   // the model takes images
}

// Build resolves cfg.Provider/cfg.Model. Credentials: the ChatGPT sign-in for OpenAI's own address when there is
// one (auth auto|chatgpt), otherwise the key from the environment or auth.json.
func Build(cfg *config.Config, store *auth.Store) (*Result, error) {
	if err := config.ValidateMode(cfg.Mode); err != nil {
		return nil, err
	}
	if cfg.EffectiveMode() == "plan" && (IsClaude(cfg) || IsACP(cfg)) {
		return nil, errors.New("Plan mode is not supported by delegated agents; use Build or a native model provider")
	}
	if IsClaude(cfg) {
		return buildClaude(cfg)
	}
	if IsACP(cfg) {
		return buildACP(cfg)
	}
	if cfg.Model == "" {
		for _, p := range catalog.Providers() {
			if string(p.ID) == cfg.Provider {
				cfg.Model = p.DefaultLargeModelID
			}
		}
	}
	t, err := catalog.Resolve(cfg.Provider, cfg.Model)
	if err != nil {
		return nil, err
	}
	if t.Custom && t.Model.ID == "" {
		return nil, fmt.Errorf("provider %q has no model: list its models under custom_providers in config.json, or set model", cfg.Provider)
	}
	if cfg.APIBase != "" && (cfg.HasOverride("api_base") || cfg.APIBase != config.Default().APIBase) {
		t.BaseURL = cfg.APIBase // an explicit endpoint (gateway, proxy) wins over the catalog
	}
	if cfg.APIType != "" && (cfg.HasOverride("api_type") || cfg.APIType != config.Default().APIType) {
		t.APIType = catwalk.Type(cfg.APIType)
	}
	if cfg.ContextWindow == nil && t.Model.ContextWindow > 0 {
		w := int(t.Model.ContextWindow)
		cfg.ContextWindow = &w
	}
	keyEnv := t.KeyEnv
	if cfg.APIKeyEnv != "" && (cfg.HasOverride("api_key_env") || cfg.APIKeyEnv != config.Default().APIKeyEnv) {
		keyEnv = cfg.APIKeyEnv
	}
	key := ""
	if keyEnv != "" {
		key = os.Getenv(keyEnv)
		if key == "" {
			key = store.APIKey(keyEnv)
		}
	}
	// A custom provider without api_key_env is a server that takes no key (a local llama.cpp, Ollama, vLLM).
	noKey := cfg.Auth == "none" || (t.Custom && keyEnv == "" && cfg.Auth == "auto")
	maxOut := cfg.MaxOutputTokens // not written back: after /model the next model's own limit applies
	effort := cfg.ReasoningEffort // a custom model's own reasoning_effort replaces the global one; "off" sends none
	if t.Custom && t.Model.Reasoning.DefaultEffortLevel != "" {
		effort = t.Model.Reasoning.DefaultEffortLevel
		if effort == config.EffortOff {
			effort = ""
		}
	}
	if t.Custom && t.Model.DefaultMaxTokens > 0 && maxOut == nil {
		n := int(t.Model.DefaultMaxTokens)
		maxOut = &n
	}
	plan := t.APIType == catwalk.TypeResponses && t.BaseURL == auth.Resource &&
		(cfg.Auth == "chatgpt" || (cfg.Auth == "auto" && store.HasLogin() && key == ""))
	if noKey {
		key = ""
		plan = false
	}
	if !plan && key == "" && !noKey {
		return nil, fmt.Errorf("no credentials for %s: run `larik login`%s", t.ProviderName, keyHint(keyEnv))
	}
	if cfg.Auth == "chatgpt" && !plan {
		return nil, fmt.Errorf("ChatGPT sign-in requires OpenAI Responses at its official endpoint; choose Automatic or API key for this provider")
	}
	trace.AddSecret(key) // never written to a session trace, even when a command prints it
	for _, v := range t.Headers {
		trace.AddSecret(v)
	}
	r := &Result{Target: t, Plan: plan, Vision: t.Model.Capabilities.Vision, Auth: "API key"}
	if plan {
		r.Auth = "ChatGPT"
	}
	if noKey {
		r.Auth = "no auth"
	}
	if cfg.Vision != nil {
		r.Vision = *cfg.Vision
	}
	if in, cached, out := t.Prices(); in > 0 || out > 0 {
		r.Prices = &agent.Prices{In: in, Cached: cached, Out: out}
	}
	extra := []oaopt.RequestOption{}
	if plainHTTP(t.BaseURL) { // The configured HTTP endpoint explicitly opts out of TLS.
		extra = append(extra, oaopt.WithUnsafeAllowHTTP())
	}
	for k, v := range t.Headers {
		extra = append(extra, oaopt.WithHeader(k, v))
	}
	if noKey {
		extra = append(extra, oaopt.WithHeaderDel("Authorization"), oaopt.WithHeaderDel("X-Api-Key"))
	}
	// The OpenAI SDK only permits authenticated HTTP on loopback. For an
	// explicitly configured remote HTTP endpoint, add the key at the transport
	// boundary instead, and never follow redirects with that credential.
	if plainHTTP(t.BaseURL) && !loopbackHTTP(t.BaseURL) && key != "" && (t.APIType == catwalk.TypeResponses || t.APIType == catwalk.TypeCompletions) {
		base, _ := url.Parse(t.BaseURL)
		extra = append(extra, oaopt.WithHeaderDel("Authorization"), oaopt.WithHTTPClient(&http.Client{
			Transport:     &httpKeyTransport{base: base, key: key, next: http.DefaultTransport},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}))
		key = ""
	}
	switch t.APIType {
	case catwalk.TypeResponses:
		p := provider.NewResponses(t.BaseURL, key, t.Model.ID, extra...)
		p.ReasoningEffort, p.MaxOutputTokens, p.Extra = effort, maxOut, cfg.RequestExtra
		if plan {
			p.Plan, p.Token = true, func(ctx context.Context, force bool) (string, error) {
				return store.AccessToken(ctx, force)
			}
		}
		r.Provider = p
	case catwalk.TypeCompletions:
		p := provider.NewCompletions(t.BaseURL, key, t.Model.ID, extra...)
		p.ReasoningEffort, p.MaxOutputTokens, p.Extra = effort, maxOut, cfg.RequestExtra
		r.Provider = p
	case catwalk.TypeMessages:
		var ao []option.RequestOption
		for k, v := range t.Headers {
			ao = append(ao, option.WithHeader(k, v))
		}
		if noKey {
			ao = append(ao, option.WithAuthToken(""), option.WithHeaderDel("Authorization"), option.WithHeaderDel("X-Api-Key"))
		}
		p := provider.NewAnthropic(t.BaseURL, key, t.Model.ID, ao...)
		if maxOut != nil {
			p.MaxTokens = *maxOut
		} else if t.Model.DefaultMaxTokens > 0 {
			p.MaxTokens = int(min(t.Model.DefaultMaxTokens, 32000))
		}
		p.Extra = cfg.RequestExtra
		r.Provider = p
	default:
		return nil, fmt.Errorf("unsupported API type %q", t.APIType)
	}
	return r, nil
}

// ACPType is the API type of a delegated agent. Its transcript is not interchangeable with any other.
const ACPType = catwalk.Type("acp")

// IsACP reports whether the config selects an Agent Client Protocol agent instead of a model API.
func IsACP(cfg *config.Config) bool {
	return cfg.Provider == "agy" || cfg.APIType == string(ACPType)
}

// CheckAgents refuses a delegated agent while sandbox or bash_env limits are on, unless sandbox.allow_agents says the
// person knows the limits cannot confine it. limitsOn is whether any limit is on.
func CheckAgents(cfg *config.Config, limitsOn bool) error {
	if !IsDelegated(cfg) || !limitsOn || cfg.Sandbox.AllowAgents || cfg.ClaudeSandboxed() {
		return nil // ClaudeSandboxed: Claude Code runs its Bash in its own sandbox under the rook policy
	}
	hint := ""
	if IsClaude(cfg) {
		hint = ` For Claude Code, set sandbox.mode "project" with claude.permission "rook" to have it sandbox its own Bash.`
	}
	return errors.New("sandbox and bash_env cannot confine an agent that runs its own tools (agy, Claude Code). " +
		`To use one anyway while keeping them on for model providers, add "allow_agents": true under "sandbox" in ` +
		"config.json; otherwise turn them off." + hint)
}

// ClaudeSandboxSettings is the --settings JSON that makes Claude Code's own Bash sandbox follow larik's: the
// same tool caches and sandbox.write folders writable, the same folders unreadable (sandbox.allow_read reopening
// its own hidden credentials too), the allowed sockets, and the network policy. "all" allows every domain and local
// listeners; "local" allows local listeners, and any other domain is a request to approve; "none" denies every
// domain.
func ClaudeSandboxSettings(p sandbox.AgentPolicy) string {
	fs := map[string]any{}
	if len(p.Write) > 0 {
		fs["allowWrite"] = p.Write
	}
	if len(p.AllowRead) > 0 {
		fs["allowRead"] = p.AllowRead
	}
	if len(p.DenyRead) > 0 {
		fs["denyRead"] = p.DenyRead
	}
	network := map[string]any{"allowLocalBinding": p.Network != "none"}
	switch p.Network {
	case "all":
		network["allowedDomains"] = []string{"*"}
	case "none":
		network["deniedDomains"] = []string{"*"}
	}
	if len(p.Sockets) > 0 {
		network["allowUnixSockets"] = p.Sockets
	}
	sb := map[string]any{"enabled": true, "autoAllowBashIfSandboxed": true, "network": network}
	if len(fs) > 0 {
		sb["filesystem"] = fs
	}
	b, _ := json.Marshal(map[string]any{"sandbox": sb})
	return string(b)
}

// AgentEnvAllow names the variables a delegated agent needs to sign in. bash_env would drop them (they look like
// credentials), and the agent could not start. Anything else it needs (Bedrock or Vertex credentials, say) goes in
// bash_env.allow.
func AgentEnvAllow(cfg *config.Config) []string {
	if IsClaude(cfg) {
		return []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"}
	}
	if IsACP(cfg) && cfg.Provider == "agy" {
		return []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_APPLICATION_CREDENTIALS"}
	}
	return nil
}

// ProviderInfo describes one provider a session can use.
type ProviderInfo struct {
	ID        string
	Kind      string // the API type, or "agent" for agy and Claude Code
	Detail    string
	Delegated bool   // an agent that runs its own tools
	Missing   string // for an agent: the command that was not found on PATH ("" when it is there)
}

// Providers lists the agents first, then the catalog's providers. cfg says which commands the agents run.
func Providers(cfg *config.Config) []ProviderInfo {
	agent := func(id, kind, cmd, def, note string) ProviderInfo {
		if cmd == "" {
			cmd = def
		}
		p := ProviderInfo{ID: id, Kind: kind, Detail: note, Delegated: true}
		if _, err := exec.LookPath(cmd); err != nil {
			p.Missing = cmd
		}
		return p
	}
	out := []ProviderInfo{
		agent("agy", "agent (ACP)", cfg.ACP.Command, "agy", "Google Antigravity; runs its own tools"),
		agent("claude-code", "agent (CLI)", cfg.Claude.Command, "claude", "your claude CLI; runs its own tools"),
	}
	for _, p := range catalog.Providers() {
		out = append(out, ProviderInfo{ID: string(p.ID), Kind: string(p.Type), Detail: fmt.Sprintf("%d models", len(p.Models))})
	}
	return out
}

// ClaudeType is the API type of the Claude Code CLI as a delegated agent.
const ClaudeType = catwalk.Type("claude-code")

// IsClaude reports whether the config selects the Claude Code CLI.
func IsClaude(cfg *config.Config) bool {
	return cfg.Provider == "claude-code" || cfg.APIType == string(ClaudeType)
}

// IsDelegated reports whether the config selects an agent that runs its own loop and tools (agy, Claude Code).
func IsDelegated(cfg *config.Config) bool { return IsClaude(cfg) || IsACP(cfg) }

// DelegatedPermission is the permission policy of the selected agent and the config key it comes from.
func DelegatedPermission(cfg *config.Config) (value, key string) {
	if IsClaude(cfg) {
		if cfg.Claude.Permission == "" {
			return "rook", "claude.permission"
		}
		return cfg.Claude.Permission, "claude.permission"
	}
	return cfg.ACP.Permission, "acp.permission"
}

// buildClaude makes the provider for the Claude Code CLI. It signs in and prices its own calls, so there is no
// catalog entry or key here.
func buildClaude(cfg *config.Config) (*Result, error) {
	c := cfg.Claude
	switch c.Permission {
	case "", "rook", "ask", "allow", "deny":
	default:
		return nil, fmt.Errorf(`claude.permission %q: use "rook" (or "match"), "ask", "allow" or "deny"`, c.Permission)
	}
	if c.Permission == "" {
		c.Permission = "rook" // behave like larik's own shell: its sandbox setting decides
	}
	model := cfg.Model
	if model == "default" {
		model = "" // what a session's record says when Claude Code chose
	}
	shown := model
	if shown == "" {
		shown = "default"
	}
	p := &provider.ClaudeCode{Command: c.Command, Args: c.Args, Env: c.Env, Dir: cfg.Workdir, Model: model, Permission: c.Permission,
		Sandbox: cfg.Sandbox.Mode == "project"}
	r := &Result{Provider: p, Vision: true, Target: catalog.Target{ProviderID: "claude-code", ProviderName: "Claude Code",
		APIType: ClaudeType, Model: catwalk.Model{ID: shown, Name: shown}}}
	if cfg.Vision != nil {
		r.Vision = *cfg.Vision
	}
	return r, nil
}

// buildACP makes the provider for an ACP agent. The agent signs in and prices its own models, so there is no
// catalog entry, key or price here; its models come from the agent when it starts.
func buildACP(cfg *config.Config) (*Result, error) {
	a := cfg.ACP
	switch a.Permission {
	case "", "ask", "allow", "deny":
	default:
		return nil, fmt.Errorf(`acp.permission %q: use "ask", "allow" or "deny"`, a.Permission)
	}
	if a.Command == "" {
		if cfg.Provider != "agy" {
			return nil, errors.New(`api_type "acp" needs acp.command (provider "agy" defaults to "agy acp")`)
		}
		a.Command = "agy"
	}
	if cfg.Provider == "agy" && a.Args == nil {
		a.Args = []string{"acp"}
	}
	if a.Permission == "" {
		a.Permission = "ask"
	}
	model := cfg.Model
	if model == "default" {
		model = "" // what a session's record says when the agent chose
	}
	id := cfg.Provider
	if id == "" || id == config.Default().Provider {
		id = "agy"
	}
	shown := model
	if shown == "" {
		shown = "default"
	}
	p := &provider.ACP{Command: a.Command, Args: a.Args, Env: a.Env, Dir: cfg.Workdir, Model: model, Permission: a.Permission}
	r := &Result{Provider: p, Vision: true, Target: catalog.Target{ProviderID: id, ProviderName: id, APIType: ACPType,
		Model: catwalk.Model{ID: shown, Name: shown}}}
	if cfg.Vision != nil {
		r.Vision = *cfg.Vision
	}
	return r, nil
}

func keyHint(env string) string {
	if env == "" {
		return ""
	}
	return " or set " + env
}

// plainHTTP reports whether the configured endpoint uses unencrypted HTTP.
func plainHTTP(u string) bool {
	pu, err := url.Parse(u)
	return err == nil && pu.Scheme == "http" && pu.Hostname() != ""
}

// httpKeyTransport adds the credential only to the configured HTTP origin.
type httpKeyTransport struct {
	base *url.URL
	key  string
	next http.RoundTripper
}

func (t *httpKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "http" || !strings.EqualFold(req.URL.Host, t.base.Host) {
		return nil, errors.New("refusing to send HTTP API key to a different origin")
	}
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.key)
	return t.next.RoundTrip(req)
}

func loopbackHTTP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
}

// Runtime captures the effective adapter settings without exposing credentials.
func (r *Result) Runtime() provider.RuntimeInfo {
	info := provider.DescribeRuntime(r.Provider)
	if r.Auth != "" {
		info.Auth = r.Auth
	}
	return info
}
