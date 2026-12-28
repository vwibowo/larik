package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// Field is shared by the editor, validation, and schema coverage tests. Defaults
// here describe effective values, not overrides to write into config.json.
type Field struct {
	Path, Section, Label, Help, Example, Kind, Effect string
	Choices                                           []Option
	Sensitive                                         bool
}
type Option struct{ Value, Label string }

const (
	NextTask = "next task"
	Restart  = "restart required"
	NextMCP  = "next MCP invocation"
)

func options(s string) []Option {
	var out []Option
	for _, pair := range strings.Split(s, "|") {
		v, l, ok := strings.Cut(pair, ":")
		if !ok {
			l = v
		}
		out = append(out, Option{v, l})
	}
	return out
}

// Fields includes every leaf in Config except MCP's dynamically named children.
var Fields = []Field{
	{Path: "provider", Section: "Provider & model", Label: "Provider", Help: "Startup default. /provider starts a new session and saves its selection here.", Example: "openai", Kind: "provider", Effect: Restart},
	{Path: "model", Section: "Provider & model", Label: "Model", Help: "Use default lets the provider choose. Custom model IDs are accepted. /model also saves its selection here.", Example: "sonnet", Kind: "model", Effect: Restart},
	{Path: "auth", Section: "Provider & model", Label: "Authentication", Help: "Automatic prefers an available API key, otherwise ChatGPT for OpenAI. No authentication sends no stored key.", Kind: "choice", Choices: options("auto:Automatic|chatgpt:ChatGPT plan|api_key:API key|none:No authentication"), Effect: Restart},
	{Path: "mode", Section: "Provider & model", Label: "Startup mode", Help: "Build permits tools under existing limits. Plan exposes only scoped file readers for native providers. /plan and /build switch the current mode between tasks.", Kind: "choice", Choices: options("build:Build|plan:Plan (read-only)"), Effect: Restart},
	{Path: "api_type", Section: "Advanced connection", Label: "API protocol", Help: "Use default follows the catalog. ACP delegates to an external agent.", Kind: "choice", Choices: options("responses:OpenAI Responses|completions:Chat Completions|messages:Anthropic Messages|acp:Agent Client Protocol"), Effect: Restart},
	{Path: "api_base", Section: "Advanced connection", Label: "API endpoint", Help: "Use default follows the provider catalog. HTTP sends credentials and content unencrypted. Never put credentials in a URL.", Example: "https://gateway.example.com/v1", Kind: "url", Effect: Restart},
	{Path: "api_key_env", Section: "Advanced connection", Label: "API key variable", Help: "Name of the variable or saved key, not the key itself. Exported variables override saved keys.", Example: "OPENAI_API_KEY", Kind: "envname", Effect: Restart},
	{Path: "stream", Section: "Responses & context", Label: "Progressive response display", Help: "Off buffers each model response until complete. Network transport still streams internally.", Kind: "bool", Effect: Restart},
	{Path: "reasoning_effort", Section: "Responses & context", Label: "Reasoning effort", Help: "Provider dependent (Responses/Completions only). Use custom for provider-specific values.", Example: "high", Kind: "reasoning", Choices: options("low:Low|medium:Medium|high:High"), Effect: Restart},
	{Path: "max_output_tokens", Section: "Responses & context", Label: "Output token limit", Help: "Off uses the provider/model default; it does not mean unlimited output.", Example: "8192", Kind: "optional-int", Effect: Restart},
	{Path: "context_window", Section: "Responses & context", Label: "Context capacity", Help: "Automatic follows the catalog or delegated agent. /model resets the running window to the new model's catalog value.", Example: "128000", Kind: "auto-int", Effect: Restart},
	{Path: "vision", Section: "Responses & context", Label: "Image input", Help: "Automatic follows the model catalog. A forced On/Off persists across /model switches.", Kind: "auto-bool", Effect: Restart},
	{Path: "request_extra", Section: "Advanced connection", Label: "Extra request fields", Help: "Advanced JSON object merged into each request. Provider-specific; may override standard request fields. Review for secrets.", Example: `{"temperature": 0.2}`, Kind: "json", Sensitive: true, Effect: Restart},
	{Path: "request_max_retries", Section: "Limits & commands", Label: "API status-error retries", Help: "0 disables status retries. Connection failures have a separate retry policy.", Example: "4", Kind: "nonnegative", Effect: NextTask},
	{Path: "workdir", Section: "Limits & commands", Label: "Default working folder", Help: "Use default uses the folder where larik starts. Does not move this session.", Example: "~/Code/my-project", Kind: "path", Effect: Restart},
	{Path: "bash_timeout_s", Section: "Limits & commands", Label: "Command timeout (seconds)", Help: "Limits larik's own model shell commands, not delegated tools or your !commands.", Example: "120", Kind: "positive", Effect: NextTask},
	{Path: "tool_output_max_chars", Section: "Limits & commands", Label: "Visible command output (characters)", Help: "Output shown to the model. Off removes visible truncation, not the separate 32 MiB output-file cap.", Example: "40000", Kind: "output-limit", Effect: NextTask},
	{Path: "max_turns", Section: "Limits & commands", Label: "Turns per message", Help: "Off means no turn limit. Counts model calls, not chat messages.", Example: "100", Kind: "turn-limit", Effect: NextTask},
	{Path: "max_cost_usd", Section: "Limits & commands", Label: "Session cost limit (USD)", Help: "Off means no cost limit. Uses reported/known cost; a request can overshoot. 0 stops before the next call. Antigravity does not report cost.", Example: "5.00", Kind: "money", Effect: NextTask},
	{Path: "status_line", Section: "Interface", Label: "Per-turn status output", Help: "Adds status to the model context and headless output. Does not hide the TUI meter.", Kind: "bool", Effect: NextTask},
	{Path: "compaction.enabled", Section: "Compaction", Label: "Compact before overflow", Help: "Off STILL permits last-resort overflow compaction. Not used by delegated agents.", Kind: "bool", Effect: NextTask},
	{Path: "compaction.threshold_tokens", Section: "Compaction", Label: "Early-compaction threshold (tokens)", Help: "Automatic is the model window minus the reserve. Clamped to fit the window.", Example: "100000", Kind: "auto-int", Effect: NextTask},
	{Path: "compaction.reserve_tokens", Section: "Compaction", Label: "Reply reserve (tokens)", Help: "Room kept free for the next reply. Effective default: 16384.", Example: "16384", Kind: "default-int", Effect: NextTask},
	{Path: "compaction.keep_recent_tokens", Section: "Compaction", Label: "Recent context kept (tokens)", Help: "Recent items stay intact; older context may be summarized. Effective default: 20000.", Example: "20000", Kind: "default-int", Effect: NextTask},
	{Path: "sandbox.mode", Section: "Sandbox & environment", Label: "Limit model shell commands", Help: "On = project sandbox (macOS only). Not a strong security boundary; use a VM for untrusted code. Your !commands are not confined.", Kind: "sandbox", Effect: Restart},
	{Path: "sandbox.network", Section: "Sandbox & environment", Label: "Command network access", Help: "Applies only with sandbox On. Does not affect harness model API requests. Narrowing may block installs and git push.", Kind: "choice", Choices: options("all:All network access|local:This machine only|none:No network access"), Effect: Restart},
	{Path: "sandbox.write", Section: "Sandbox & environment", Label: "Additional writable paths", Help: "Paths granted to model commands in addition to project, session, temporary and cache folders.", Example: "~/Code/shared", Kind: "paths", Effect: Restart},
	{Path: "sandbox.deny_read", Section: "Sandbox & environment", Label: "Additional blocked read paths", Help: "Credential folders are blocked by default. Add private paths here.", Example: "~/Private", Kind: "paths", Effect: Restart},
	{Path: "sandbox.allow_read", Section: "Sandbox & environment", Label: "Exceptions to blocked reads", Help: "Security warning: these exceptions may expose credentials to model commands.", Example: "~/.ssh", Kind: "paths", Effect: Restart},
	{Path: "sandbox.allow_sockets", Section: "Sandbox & environment", Label: "Allowed Unix sockets", Help: "Security warning: access to local agents/Docker can grant broad authority.", Example: "~/.docker/run/docker.sock", Kind: "paths", Effect: Restart},
	{Path: "sandbox.allow_agents", Section: "Sandbox & environment", Label: "Allow unconfined delegated agents", Help: "On permits ACP/Claude while restrictions are on. Their tools are NOT sandboxed. Their launch environment is still filtered. Not needed for Claude Code under Match larik with mode project: it sandboxes its own Bash.", Kind: "bool", Effect: Restart},
	{Path: "bash_env.mode", Section: "Sandbox & environment", Label: "Command environment", Help: "Filtering is not a security boundary: commands may still inspect their parent's environment through the process table. Keep credentials in auth.json.", Kind: "choice", Choices: options("inherit:Inherit everything|filter:Filter secret-looking variables|clean:Minimal environment"), Effect: Restart},
	{Path: "bash_env.allow", Section: "Sandbox & environment", Label: "Allowed variable names/globs", Help: "Additional variables passed to commands (deny wins). Delegated agents retain their documented sign-in variables.", Example: "MY_TOOL_*", Kind: "globs", Effect: Restart},
	{Path: "bash_env.deny", Section: "Sandbox & environment", Label: "Blocked variable names/globs", Help: "These names/globs are never passed in filtered/clean mode; deny wins over allow.", Example: "PRIVATE_*", Kind: "globs", Effect: Restart},
}

func init() {
	for _, a := range []struct{ prefix, label, command, args string }{{"acp", "ACP agent", "agy", "acp"}, {"claude", "Claude Code", "claude", "--add-dir"}} {
		sec := a.label
		Fields = append(Fields,
			Field{Path: a.prefix + ".command", Section: sec, Label: "Executable", Help: "Program to run (no shell expansion). Default: " + a.command + ". Does not start it while editing.", Example: a.command, Kind: "text", Effect: Restart},
			Field{Path: a.prefix + ".args", Section: sec, Label: "Arguments", Help: "One argument per row; spaces inside an argument are preserved. provider \"agy\" uses [acp] when args are omitted; Claude gets extra arguments.", Example: a.args, Kind: "list", Effect: Restart},
			Field{Path: a.prefix + ".env", Section: sec, Label: "Agent environment", Help: "Literal key/value overrides, not MCP ${VAR} expansion. Secret values stay masked.", Example: "TOOL_MODE", Kind: "envmap", Sensitive: true, Effect: Restart},
			permissionField(a.prefix, sec))
	}
}

func permissionField(prefix, sec string) Field {
	f := Field{Path: prefix + ".permission", Section: sec, Label: "Permission policy", Help: "Ask requests are denied in headless mode. Always allow gives the agent your full permissions.", Kind: "choice", Choices: options("ask:Ask each time|allow:Always allow|deny:Always deny"), Effect: Restart}
	if prefix == "claude" {
		f.Help = "Match larik follows sandbox.mode: off approves everything (like larik's own shell); project runs Claude Code's Bash in its own sandbox and accepts project edits, asking only for the rest. " + f.Help
		f.Choices = options("rook:Match larik|ask:Ask each time|allow:Always allow|deny:Always deny")
	}
	return f
}

// MCPFields is the complete child schema for each dynamic mcp_servers entry.
var MCPFields = []Field{
	{Path: "command", Label: "Executable", Help: "Local process to start. Editing never starts it.", Example: "npx", Kind: "text", Effect: NextMCP},
	{Path: "args", Label: "Arguments", Help: "One argument per row, preserving spaces.", Example: "-y", Kind: "list", Effect: NextMCP},
	{Path: "env", Label: "Environment", Help: "Use ${NAME} references to avoid saving secrets in config.json.", Example: "TOKEN", Kind: "envmap", Sensitive: true, Effect: NextMCP},
	{Path: "cwd", Label: "Working folder", Help: "Optional working directory for the local server.", Example: "~/Code/my-project", Kind: "path", Effect: NextMCP},
	{Path: "url", Label: "HTTP endpoint", Help: "Redirects are not followed; credentials stay at this address.", Example: "https://example.com/mcp", Kind: "url", Effect: NextMCP},
	{Path: "headers", Label: "HTTP headers", Help: "Prefer references such as Bearer ${DOCS_TOKEN}. Values are masked.", Example: "Authorization", Kind: "map", Sensitive: true, Effect: NextMCP},
}

func Find(path string) (Field, bool) {
	for _, f := range Fields {
		if f.Path == path {
			return f, true
		}
	}
	return Field{}, false
}
func Sections() []string {
	var out []string
	for _, f := range Fields {
		if !contains(out, f.Section) {
			out = append(out, f.Section)
		}
	}
	return out
}
func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
func SectionFields(section string) []Field {
	var out []Field
	for _, f := range Fields {
		if f.Section == section {
			out = append(out, f)
		}
	}
	return out
}

// Document holds explicit overrides only. Never construct it from a resolved Config.
type Document map[string]any

func (d Document) Clone() Document {
	b, _ := json.Marshal(d)
	out := Document{}
	_ = DecodeDocument(b, &out)
	return out
}
func (d Document) Get(path string) (any, bool) {
	parts := strings.Split(path, ".")
	var cur map[string]any = d
	for i, p := range parts {
		v, ok := cur[p]
		if !ok {
			return nil, false
		}
		if i == len(parts)-1 {
			return v, true
		}
		cur, ok = v.(map[string]any)
		if !ok {
			return nil, false
		}
	}
	return nil, false
}
func (d Document) Set(path string, value any) {
	parts := strings.Split(path, ".")
	cur := map[string]any(d)
	for _, p := range parts[:len(parts)-1] {
		n, ok := cur[p].(map[string]any)
		if !ok {
			n = map[string]any{}
			cur[p] = n
		}
		cur = n
	}
	cur[parts[len(parts)-1]] = value
}
func (d Document) Remove(path string) { parts := strings.Split(path, "."); removePath(d, parts) }
func removePath(d map[string]any, parts []string) {
	if len(parts) == 1 {
		delete(d, parts[0])
		return
	}
	if n, ok := d[parts[0]].(map[string]any); ok {
		removePath(n, parts[1:])
		if len(n) == 0 {
			delete(d, parts[0])
		}
	}
}
func (d Document) Config() (Config, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return Config{}, err
	}
	return decode(b)
}
func DefaultsDocument() Document {
	c := Default()
	c.Compaction = c.Compaction.Fill()
	c.ACP.Command = "agy"
	c.ACP.Args = []string{"acp"}
	c.ACP.Permission = "ask"
	c.Claude.Command = "claude"
	c.Claude.Permission = "rook"
	b, _ := json.Marshal(c)
	d := Document{}
	_ = json.Unmarshal(b, &d)
	return d
}

// aliases are the words /sandbox and /approvals use, accepted in config.json as well: "on" is sandbox.mode
// "project", "match" is claude.permission "rook". The rest of the program only ever sees the stored value.
var aliases = map[string]map[string]string{
	"sandbox.mode":      {"on": "project"},
	"claude.permission": {"match": "rook"},
}

// Canonical returns the stored value an alias stands for, and any other value unchanged.
func Canonical(path string, v any) any {
	if s, ok := v.(string); ok {
		if c, ok := aliases[path][s]; ok {
			return c
		}
	}
	return v
}

func canonicalString(path, s string) string { return Canonical(path, s).(string) }

func (d Document) Value(f Field) any {
	if v, ok := d.Get(f.Path); ok {
		return v
	}
	v, _ := DefaultsDocument().Get(f.Path)
	return v
}
func Summary(f Field, v any) string {
	v = Canonical(f.Path, v)
	if f.Kind == "deadline" && Equal(v, 0) {
		return "Off (no elapsed deadline)"
	}
	if v == nil {
		switch f.Kind {
		case "auto-int", "auto-bool":
			return "Automatic"
		case "optional-int":
			return "Off (provider default)"
		case "money":
			return "Off (no limit)"
		}
		return "Default"
	}
	if f.Sensitive {
		switch x := v.(type) {
		case map[string]any:
			return fmt.Sprintf("%d entries (values hidden)", len(x))
		default:
			return "Configured (hidden)"
		}
	}
	switch x := v.(type) {
	case bool:
		if x {
			return "On"
		}
		return "Off"
	case string:
		if f.Kind == "url" {
			u, e := url.Parse(x)
			if e != nil || u.User != nil {
				return "Endpoint configured (hidden)"
			}
			if u.RawQuery != "" {
				u.RawQuery = ""
				return u.String() + " (query hidden)"
			}
		}
		if f.Kind == "sandbox" {
			if x == "project" {
				return "On"
			}
			return "Off"
		}
		if x == "" {
			return "Default"
		}
		for _, o := range f.Choices {
			if o.Value == x {
				return o.Label
			}
		}
		return x
	case []any:
		return fmt.Sprintf("%d entries", len(x))
	case json.Number:
		if f.Kind == "output-limit" && x == "0" {
			return "Off (no visible truncation)"
		}
		if f.Kind == "turn-limit" && x == "0" {
			return "Off (no limit)"
		}
		if f.Kind == "default-int" && x == "0" {
			return "Default"
		}
	case int:
		if f.Kind == "output-limit" && x <= 0 {
			return "Off (no visible truncation)"
		}
		if f.Kind == "turn-limit" && x <= 0 {
			return "Off (no limit)"
		}
		if f.Kind == "default-int" && x == 0 {
			return "Default"
		}
	case float64:
		if f.Kind == "output-limit" && x <= 0 {
			return "Off (no visible truncation)"
		}
		if f.Kind == "default-int" && x == 0 {
			return "Default"
		}
		if f.Kind == "turn-limit" && x <= 0 {
			return "Off (no limit)"
		}
	}
	return fmt.Sprint(v)
}
func Changed(a, b Document) []string {
	var out []string
	for _, f := range Fields {
		x, xok := a.Get(f.Path)
		y, yok := b.Get(f.Path)
		if xok != yok || !Equal(x, y) {
			out = append(out, f.Path)
		}
	}
	for _, key := range []string{"mcp_servers", "custom_providers"} {
		x, xok := a[key]
		y, yok := b[key]
		if xok != yok || !Equal(x, y) {
			out = append(out, key)
		}
	}

	for _, group := range []string{"compaction", "sandbox", "bash_env", "acp", "claude", "subagents", "debug_trace"} {
		x, xok := a[group]
		y, yok := b[group]
		if xok == yok && Equal(x, y) {
			continue
		}
		child := false
		for _, p := range out {
			if strings.HasPrefix(p, group+".") {
				child = true
			}
		}
		if !child {
			out = append(out, group)
		}
	}
	sort.Strings(out)
	return out
}

// DecodeDocument preserves arbitrary JSON numbers in explicit overrides.
func DecodeDocument(b []byte, d *Document) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return dec.Decode(d)
}

func Equal(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
