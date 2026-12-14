package permission

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

// MCPPrefix starts every MCP tool name.
const MCPPrefix = "mcp__"

// maxMCPToolName is the tightest limit across providers (^[a-zA-Z0-9_-]{1,64}$).
const maxMCPToolName = 64

var unsafeMCPChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// MCPToolName is the rule name for a server's tool, mcp__<server>__<tool>.
// Permission rules, hooks and `larik mcp call` all use it, so a rule
// written for an MCP tool applies however the tool is reached.
func MCPToolName(server, tool string) string {
	return ShortenMCPName(MCPPrefix + SanitizeMCPName(server) + "__" + SanitizeMCPName(tool))
}

// SanitizeMCPName replaces characters providers reject in tool names.
func SanitizeMCPName(s string) string { return unsafeMCPChars.ReplaceAllString(s, "_") }

// ShortenMCPName keeps a name within provider limits, adding a hash to
// stay unique.
func ShortenMCPName(s string) string {
	if len(s) <= maxMCPToolName {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return s[:maxMCPToolName-9] + "_" + hex.EncodeToString(sum[:4])
}
