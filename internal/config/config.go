// Package config holds larik's settings: ~/.config/larik/config.json over built-in defaults.
package config

import (
	"errors"
	"os"
	"path/filepath"

	"larik/internal/catalog"
	"larik/internal/compaction"
	"larik/internal/larikdir"
	"larik/internal/mcp"
	"larik/internal/sandbox"
)

// Config mirrors FreeHand's DEFAULT_CONFIG. Zero pointers mean "unlimited" or "unset".
type Config struct {
	Mode string `json:"mode"` // build (default) or read-only plan

	// explicit distinguishes a saved default-valued connection override from an omitted one.
	explicit           map[string]bool
	Model              string   `json:"model"`
	Provider           string   `json:"provider"` // catwalk provider id, e.g. openai, anthropic
	APIType            string   `json:"api_type"` // responses | completions | messages
	APIBase            string   `json:"api_base"`
	APIKeyEnv          string   `json:"api_key_env"`
	Auth               string   `json:"auth"` // auto | chatgpt | api_key | none
	Stream             bool     `json:"stream"`
	ReasoningEffort    string   `json:"reasoning_effort"`
	MaxOutputTokens    *int     `json:"max_output_tokens"`
	Workdir            string   `json:"workdir"`
	BashTimeoutS       int      `json:"bash_timeout_s"`
	ToolOutputMaxChars int      `json:"tool_output_max_chars"`
	StatusLine         bool     `json:"status_line"`
	MaxTurns           int      `json:"max_turns"`
	MaxCostUSD         *float64 `json:"max_cost_usd"`
	ContextWindow      *int     `json:"context_window"`
	// Vision overrides whether the model takes images (the catalog says; set it for a model the catalog lacks).
	Vision               *bool          `json:"vision"`
	RequestExtra         map[string]any `json:"request_extra"`
	RequestMaxRetries    int            `json:"request_max_retries"`
	RequestTimeoutS      int            `json:"request_timeout_s"`
	StreamIdleTimeoutS   int            `json:"stream_idle_timeout_s"`
	ConnectionMaxRetries int            `json:"connection_max_retries"`
	RetryTimeoutS        int            `json:"retry_timeout_s"`
	TaskTimeoutS         int            `json:"task_timeout_s"`
	SnapshotTimeoutS     int            `json:"snapshot_timeout_s"`
	DebugTimings         bool           `json:"debug_timings"`
	// Trace records a session's debug trace (trace.jsonl) for `larik trace`.
	Trace TraceSettings `json:"debug_trace"`
	// MCPServers are the person's own: they come from config.json only, never from a repository.
	Subagents  SubagentSettings    `json:"subagents"`
	Compaction compaction.Settings `json:"compaction"`
	// Sandbox and BashEnv are opt-in limits on the model's commands (see package sandbox).
	Sandbox sandbox.Settings `json:"sandbox"`
	// ACP says how to reach an Agent Client Protocol agent (provider "agy", or api_type "acp").
	ACP ACPSettings `json:"acp"`
	// Claude says how to run the Claude Code CLI (provider "claude-code").
	Claude     ClaudeSettings        `json:"claude"`
	BashEnv    sandbox.Env           `json:"bash_env"`
	MCPServers map[string]mcp.Server `json:"mcp_servers"`
	// Providers are custom endpoints (OpenAI-compatible gateways, local servers) keyed by provider id.
	Providers map[string]CustomProvider `json:"custom_providers"`
}

// TraceSettings is the "debug_trace" key of config.json.
type TraceSettings struct {
	Level string `json:"level"`  // off (default) | meta (no content) | full
	MaxMB int    `json:"max_mb"` // rotation size; 0 means 64
}

// ACPSettings is the "acp" key of config.json: the agent larik hands its turns to.
type ACPSettings struct {
	Command string            `json:"command"` // default "agy"
	Args    []string          `json:"args"`    // default ["acp"]
	Env     map[string]string `json:"env"`
	// Permission is what happens when the agent asks to run a command or edit: ask (default; you are asked, and in
	// -p mode the request is denied), allow or deny.
	Permission string `json:"permission"`
}

// ClaudeSettings is the "claude" key of config.json: the Claude Code CLI larik hands its turns to.
type ClaudeSettings struct {
	Command string            `json:"command"` // default "claude"
	Args    []string          `json:"args"`    // extra arguments, for example ["--add-dir", "../other"]
	Env     map[string]string `json:"env"`
	// Permission is what happens when Claude Code asks to run a command or edit: rook (default; as larik's own
	// shell: everything is approved with sandbox.mode off, and with "project" Claude Code sandboxes its Bash and
	// accepts project edits itself, asking only for the rest), ask (you are asked; in -p mode the request is
	// denied), allow or deny.
	Permission string `json:"permission"`
}

// ClaudeSandboxed reports that Claude Code follows the project sandbox with its own (claude.permission "rook", the
// default): its Bash runs confined to the project, so it is usable with the sandbox on without sandbox.allow_agents.
// Its other tools are not confined; edits outside the project and anything else its sandbox does not cover still
// ask.
func (c *Config) ClaudeSandboxed() bool {
	claude := c.Provider == "claude-code" || c.APIType == "claude-code"
	p := c.Claude.Permission
	return claude && (p == "" || p == "rook") && c.Sandbox.Mode == "project"
}

// Default returns the built-in settings.
func Default() Config {
	return Config{
		Mode: "build", Model: "", Provider: "openai", APIType: "responses", APIBase: "https://api.openai.com/v1",
		APIKeyEnv: "OPENAI_API_KEY", Auth: "auto", Stream: true, ReasoningEffort: "high",
		BashTimeoutS: 120, ToolOutputMaxChars: 40000, StatusLine: true, MaxTurns: 1000, RequestMaxRetries: 4,
		RequestTimeoutS: 600, StreamIdleTimeoutS: 120, ConnectionMaxRetries: 4, RetryTimeoutS: 120, SnapshotTimeoutS: 30,
		// Match FreeHand: commands run with user permissions and the full environment.
		Sandbox:   sandbox.Settings{Mode: "off", Network: "all"},
		BashEnv:   sandbox.Env{Mode: "inherit"},
		Subagents: DefaultSubagents(),
	}
}

// Home is the state directory: $LARIK_HOME, else $XDG_CONFIG_HOME/larik or ~/.config/larik, which it shares
// with Larik Desktop.
func Home() string {
	if h := os.Getenv("LARIK_HOME"); h != "" {
		return h
	}
	return larikdir.Config()
}

// StateDirs are the folders holding credentials and app state that read-only tools (plan mode, subagents) must
// not read: Home, Larik's data dir (Desktop's browser profile, logs) and Larik Desktop's server dir (agent grants).
func StateDirs() []string {
	return []string{Home(), larikdir.Data(), larikdir.Desktop()}
}

// Load reads config.json from home over the defaults; a missing file is not an error.
func Load(home string) (Config, error) {
	cfg := Default()
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	cfg, err = decode(b)
	if err != nil {
		return cfg, err
	}
	if err = ValidatePerformance(cfg); err != nil {
		return cfg, err
	}
	if err = ValidateProviders(cfg.Providers); err != nil {
		return cfg, err
	}
	catalog.SetCustom(cfg.CatalogProviders())
	return cfg, cfg.Subagents.Validate()
}

// HasOverride reports explicit JSON keys, even when equal to the built-in value.
func (c Config) HasOverride(path string) bool { return c.explicit[path] }

// WithoutOverrides makes a copy so provider switches can discard connection provenance.
func (c Config) WithoutOverrides(paths ...string) Config {
	m := map[string]bool{}
	for p, v := range c.explicit {
		m[p] = v
	}
	for _, p := range paths {
		delete(m, p)
	}
	c.explicit = m
	return c
}
