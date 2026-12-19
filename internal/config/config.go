// Package config holds larik-rook's settings: ~/.larik-rook/config.json over built-in defaults.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"larik-rook/internal/compaction"
	"larik-rook/internal/mcp"
	"larik-rook/internal/sandbox"
)

// Config mirrors FreeHand's DEFAULT_CONFIG. Zero pointers mean "unlimited" or "unset".
type Config struct {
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
	Vision            *bool          `json:"vision"`
	RequestExtra      map[string]any `json:"request_extra"`
	RequestMaxRetries int            `json:"request_max_retries"`
	// MCPServers are the person's own: they come from config.json only, never from a repository.
	Compaction compaction.Settings `json:"compaction"`
	// Sandbox and BashEnv are opt-in limits on the model's commands (see package sandbox).
	Sandbox sandbox.Settings `json:"sandbox"`
	// ACP says how to reach an Agent Client Protocol agent (provider "agy", or api_type "acp").
	ACP ACPSettings `json:"acp"`
	// Claude says how to run the Claude Code CLI (provider "claude-code").
	Claude     ClaudeSettings        `json:"claude"`
	BashEnv    sandbox.Env           `json:"bash_env"`
	MCPServers map[string]mcp.Server `json:"mcp_servers"`
}

// ACPSettings is the "acp" key of config.json: the agent larik-rook hands its turns to.
type ACPSettings struct {
	Command string            `json:"command"` // default "agy"
	Args    []string          `json:"args"`    // default ["acp"]
	Env     map[string]string `json:"env"`
	// Permission is what happens when the agent asks to run a command or edit: ask (default; you are asked, and in
	// -p mode the request is denied), allow or deny.
	Permission string `json:"permission"`
}

// ClaudeSettings is the "claude" key of config.json: the Claude Code CLI larik-rook hands its turns to.
type ClaudeSettings struct {
	Command string            `json:"command"` // default "claude"
	Args    []string          `json:"args"`    // extra arguments, for example ["--add-dir", "../other"]
	Env     map[string]string `json:"env"`
	// Permission is what happens when Claude Code asks to run a command or edit: ask (default; you are asked, and
	// in -p mode the request is denied), allow or deny.
	Permission string `json:"permission"`
}

// Default returns the built-in settings.
func Default() Config {
	return Config{
		Model: "", Provider: "openai", APIType: "responses", APIBase: "https://api.openai.com/v1",
		APIKeyEnv: "OPENAI_API_KEY", Auth: "auto", Stream: true, ReasoningEffort: "high",
		BashTimeoutS: 120, ToolOutputMaxChars: 40000, StatusLine: true, MaxTurns: 1000, RequestMaxRetries: 4,
	}
}

// Home is the state directory: $LARIK_ROOK_HOME or ~/.larik-rook.
func Home() string {
	if h := os.Getenv("LARIK_ROOK_HOME"); h != "" {
		return h
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return ".larik-rook"
	}
	return filepath.Join(u, ".larik-rook")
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
	// Decode onto the defaults so keys absent from the file keep their default. An unknown key is an error: a typo
	// such as "sandbx" would otherwise leave the protection it was meant to turn on silently off.
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config.json: %w", err)
	}
	return cfg, nil
}
