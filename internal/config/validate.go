package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"larik/internal/catalog"
	"larik/internal/sandbox"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ValidEnvName(s string) bool { return envName.MatchString(s) }
func ExpandPath(s string) string {
	if s == "~" || strings.HasPrefix(s, "~/") {
		if h, e := os.UserHomeDir(); e == nil {
			if s == "~" {
				return h
			}
			return filepath.Join(h, strings.TrimPrefix(s, "~/"))
		}
	}
	return s
}

// ParseInput never returns the entered value in an error (it may be a secret).
func ParseInput(f Field, text string) (any, error) {
	if f.Kind == "literal" {
		if strings.ContainsRune(text, 0) {
			return nil, errors.New("Values must not contain NUL characters")
		}
		return text, nil
	}
	text = strings.TrimSpace(text)
	switch f.Kind {
	case "positive", "default-int", "deadline", "nonnegative", "optional-int", "auto-int", "turn-limit", "output-limit":
		n, e := strconv.Atoi(text)
		if e != nil {
			return nil, errors.New("Enter a whole number, for example " + f.Example)
		}
		if n < 0 || (n == 0 && f.Kind != "nonnegative" && f.Kind != "deadline" && f.Kind != "turn-limit" && f.Kind != "output-limit" && f.Kind != "default-int") {
			return nil, errors.New("Enter a positive whole number")
		}
		return n, nil
	case "money":
		n, e := strconv.ParseFloat(text, 64)
		if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return nil, errors.New("Enter a nonnegative USD amount, for example 5.00")
		}
		return n, nil
	case "json":
		var v Document
		if DecodeDocument([]byte(text), &v) != nil || !json.Valid([]byte(text)) || v == nil {
			return nil, errors.New("Enter one valid JSON object, for example {\"temperature\": 0.2}")
		}
		return map[string]any(v), nil
	case "envname":
		if !ValidEnvName(text) {
			return nil, errors.New("Use a variable name such as OPENAI_API_KEY")
		}
	case "url":
		if err := validURL(text, f.Path == "api_base"); err != nil {
			return nil, err
		}
	}
	if text == "" {
		return nil, errors.New("Enter a value, or choose Use default")
	}
	if strings.ContainsRune(text, 0) {
		return nil, errors.New("Values must not contain NUL characters")
	}
	return text, nil
}
func validURL(s string, allowRemoteHTTP bool) error {
	u, e := url.Parse(s)
	if e != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("Use a complete http:// or https:// URL")
	}
	if u.User != nil {
		return errors.New("Do not put credentials in a URL; use a saved key or header")
	}
	if u.Fragment != "" {
		return errors.New("URLs must not contain a fragment")
	}
	if u.Scheme == "http" && !allowRemoteHTTP {
		h := u.Hostname()
		ip := net.ParseIP(h)
		if !strings.EqualFold(h, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return errors.New("Use HTTPS for remote endpoints; plain HTTP is allowed only on loopback")
		}
	}
	return nil
}
func validateField(f Field, v any) error {
	v = Canonical(f.Path, v)
	if v == nil {
		switch f.Kind {
		case "optional-int", "auto-int", "auto-bool", "money", "json", "list", "paths", "globs", "envmap", "map":
			return nil
		}
		return errors.New("Use default instead of null for this setting")
	}
	switch f.Kind {
	case "bool", "auto-bool":
		if _, ok := v.(bool); !ok {
			return errors.New("Choose On or Off")
		}
	case "list", "paths", "globs":
		arr, ok := v.([]any)
		if !ok { // callers may use typed Go slices
			b, _ := json.Marshal(v)
			if json.Unmarshal(b, &arr) != nil {
				return errors.New("Expected a list")
			}
		}
		for _, item := range arr {
			s, ok := item.(string)
			if !ok || (strings.TrimSpace(s) == "" && f.Kind != "list") || strings.ContainsRune(s, 0) {
				return errors.New("Each row must contain text")
			}
			if f.Kind == "paths" {
				p := ExpandPath(s)
				if !filepath.IsAbs(p) {
					return errors.New("Use absolute paths or ~/ paths")
				}
			}
			if f.Kind == "globs" {
				if _, e := filepath.Match(s, "TEST"); e != nil {
					return errors.New("Enter a valid variable-name glob, for example MY_TOOL_*")
				}
			}
		}
	case "map", "envmap":
		b, _ := json.Marshal(v)
		var m map[string]string
		if json.Unmarshal(b, &m) != nil {
			return errors.New("Expected text keys and text values")
		}
		for k, val := range m {
			if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "\x00\r\n") || strings.ContainsRune(val, 0) {
				return errors.New("Keys must be nonempty and contain no control characters")
			}
			if f.Kind == "envmap" && !ValidEnvName(k) {
				return errors.New("Use variable names such as MY_TOKEN")
			}
			if f.Kind == "map" && strings.ContainsAny(val, "\r\n") {
				return errors.New("Header values cannot contain newlines")
			}
		}
	case "json":
		b, e := json.Marshal(v)
		if e != nil {
			return errors.New("Expected a JSON object")
		}
		_, e = ParseInput(f, string(b))
		return e
	case "choice":
		s, ok := v.(string)
		if !ok {
			return errors.New("Choose a listed option")
		}
		if s == "" {
			return nil
		}
		for _, o := range f.Choices {
			if o.Value == s {
				return nil
			}
		}
		return errors.New("Choose a listed option")
	case "sandbox":
		s, ok := v.(string)
		if !ok || (s != "" && s != "off" && s != "project") {
			return errors.New("Choose On (project) or Off")
		}
	case "positive", "default-int", "deadline", "nonnegative", "optional-int", "auto-int", "turn-limit", "output-limit", "money":
		// Validate lexical integer shape too; the typed decoder is the final type check.
		b, e := json.Marshal(v)
		if e != nil {
			return errors.New("Enter a valid number")
		}
		_, e = ParseInput(f, string(b))
		return e
	default:
		s, ok := v.(string)
		if !ok {
			return errors.New("Enter text")
		}
		if s == "" {
			return nil
		}
		_, e := ParseInput(f, s)
		return e
	}
	return nil
}

func Validate(d Document, home string) error {
	// First check schema/types with the same strict decoder used at startup.
	c, e := d.Config()
	if e != nil {
		return errors.New("Configuration contains an unknown field or wrong value type; review the field names and types")
	}
	for _, f := range Fields {
		if v, ok := d.Get(f.Path); ok {
			if e := validateField(f, v); e != nil {
				return fmt.Errorf("%s: %w", f.Label, e)
			}
		}
	}
	if err := ValidatePerformance(c); err != nil {
		return err
	}

	if err := c.Subagents.Validate(); err != nil {
		return err
	}
	for name, server := range c.MCPServers {
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\x00\r\n") {
			return errors.New("MCP server names must be nonempty text")
		}
		if (server.Command == "") == (server.URL == "") {
			return errors.New("Each MCP server needs exactly one transport: executable or HTTP URL")
		}
		if server.URL != "" && (len(server.Args) > 0 || len(server.Env) > 0 || server.Cwd != "") {
			return errors.New("HTTP MCP servers cannot have local process arguments, environment, or working folder")
		}
		if server.Command != "" && len(server.Headers) > 0 {
			return errors.New("Local MCP servers cannot have HTTP headers")
		}
		b, _ := json.Marshal(server)
		entry := Document{}
		_ = json.Unmarshal(b, &entry)
		for _, f := range MCPFields {
			if v, ok := entry.Get(f.Path); ok {
				if e := validateField(f, v); e != nil {
					return fmt.Errorf("MCP %s: %w", f.Label, e)
				}
			}
		}
	}
	if err := ValidateProviders(c.Providers); err != nil {
		return err
	}
	if c.BashTimeoutS > 86400 {
		return errors.New("Command timeout must be between 1 and 86400 seconds")
	}
	// Catalog validation is offline; missing credentials never prevent saving.
	delegated := c.Provider == "agy" || c.Provider == "claude-code" || c.APIType == "acp"
	if !delegated {
		_, known := c.Providers[c.Provider] // the draft's own, not yet registered
		for _, p := range catalog.Providers() {
			if string(p.ID) == c.Provider {
				known = true
				break
			}
		}
		if !known {
			return errors.New("Choose a catalog provider, one under custom_providers, agy, claude-code, or a custom ACP agent")
		}
	}
	if c.APIType == "acp" && c.Provider != "agy" && c.ACP.Command == "" {
		return errors.New("A custom ACP agent needs an executable")
	}
	conf, e := sandbox.New(c.Sandbox, c.BashEnv, home)
	if e != nil {
		return e
	}
	if delegated && conf.Active() && !c.Sandbox.AllowAgents && !c.ClaudeSandboxed() {
		return errors.New("Delegated agents run their own tools outside the sandbox. Explicitly allow unconfined delegated agents or choose a model API provider")
	}
	return nil
}

// Risks produces human-readable confirmations without including field values.
func Risks(before, after Document) []string {
	var out []string
	for _, p := range Changed(before, after) {
		v, _ := after.Get(p)
		v = Canonical(p, v)
		switch p {
		case "subagents.enabled":
			if v == true {
				out = append(out, "Parallel read-only subagents send file excerpts in additional model requests and can increase usage/cost. Keep secrets out of ordinary source files. In-flight requests may overshoot reported-cost limits.")
			}
		case "sandbox.mode":
			if v == nil || v == "off" || v == "" {
				out = append(out, "Model shell commands will no longer be sandboxed.")
			}
		case "sandbox.network":
			if v == nil || v == "all" || v == "" {
				out = append(out, "Model shell commands will have unrestricted network access.")
			}
		case "sandbox.write", "sandbox.allow_read", "sandbox.allow_sockets":
			out = append(out, "Filesystem or socket exceptions change model command authority; review these carefully.")
		case "sandbox.allow_agents":
			if v == true {
				out = append(out, "Delegated agents' tools run unconfined, even with the sandbox enabled.")
			}
		case "bash_env.mode":
			if v == nil || v == "inherit" || v == "" {
				out = append(out, "Commands will inherit the full launch environment, including exported secrets.")
			}
		case "acp.permission", "claude.permission":
			if v == "allow" {
				out = append(out, "Always allow approves every delegated-agent permission request.")
			}
			if v == "rook" {
				out = append(out, "Match larik approves every Claude Code request while sandbox.mode is off.")
			}
		case "mcp_servers":
			out = append(out, "MCP server changes can start programs or contact servers on their next invocation.")
		case "custom_providers":
			out = append(out, "Custom provider changes decide which server receives your conversations and API key.")
		}
	}
	return out
}

// ValidateValue validates editor list/map values without saving a file.
func ValidateValue(f Field, v any) error { return validateField(f, v) }
