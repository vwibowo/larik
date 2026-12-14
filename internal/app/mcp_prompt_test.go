package app

import (
	"strings"
	"testing"

	"larik/internal/config"
)

func TestMCPPromptLineNamesEnabledServers(t *testing.T) {
	cfg := &config.Config{MCPServers: map[string]config.MCPServer{
		"zeta": {}, "alpha": {}, "off": {Disabled: true},
	}}
	line := mcpPromptLine(cfg)
	if !strings.HasPrefix(line, "MCP servers: alpha, zeta. ") || !strings.Contains(line, "larik mcp call SERVER TOOL") {
		t.Fatalf("line = %q", line)
	}
	if got := mcpPromptLine(&config.Config{}); got != "" {
		t.Fatalf("no servers = %q", got)
	}
}
