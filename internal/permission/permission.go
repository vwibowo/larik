// Package permission decides whether a tool call may run.
//
// Rules look like `tool` or `tool(pattern)`: `bash(git status*)`,
// `edit(src/**)`, `read`. Bash patterns match the command string with `*`
// as a wildcard; file-tool patterns are globs on the path relative to the
// working directory. MCP tools are matched by name (`mcp__github__get_issue`)
// or by server (`mcp__github` covers every tool of that server). Deny rules
// always win.
package permission

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"larik/internal/pathpolicy"
)

type Mode string

const (
	ModeBuild Mode = "build"
	ModeChat  Mode = "chat"
	ModePlan  Mode = "plan"
	ModeYolo  Mode = "yolo"
)

func ParseMode(s string) (Mode, error) {
	switch m := Mode(s); m {
	case ModeBuild, ModePlan, ModeChat, ModeYolo:
		return m, nil
	case "":
		return ModeBuild, nil
	}
	return "", fmt.Errorf("unknown mode %q (build, plan, chat, yolo)", s)
}

// ShellApproval is how much build mode trusts shell commands it doesn't
// recognize. Strict asks about every one; relaxed runs them unless Larik's
// danger list or the model's approval_reason says to ask; model leaves the
// call to the model, keeping only a small floor (privilege, pipe-to-shell,
// credentials, writes outside the project). Deny rules and the read-only
// modes apply at every level.
type ShellApproval string

const (
	ShellStrict  ShellApproval = "strict"
	ShellRelaxed ShellApproval = "relaxed"
	ShellModel   ShellApproval = "model"
)

func ParseShellApproval(s string) (ShellApproval, error) {
	switch a := ShellApproval(s); a {
	case ShellStrict, ShellRelaxed, ShellModel:
		return a, nil
	case "":
		return ShellRelaxed, nil
	}
	return "", fmt.Errorf("unknown shell_approval %q (strict, relaxed, model)", s)
}

type Decision int

const (
	Allow Decision = iota
	Ask
	Deny
)

type Rules struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}

type Checker struct {
	*state
	contextPath string
	scratchPath string
	restriction Mode
	strictShell bool   // judge shell commands at the strict level
	cwd         string // relative paths and path rules resolve against it
}

// state is shared by a checker and those derived from it with WithCwd,
// so mode changes and "always allow" answers apply to all of them.
type state struct {
	mu            sync.Mutex
	mode          Mode
	shell         ShellApproval
	rules         Rules
	secretPaths   []string
	sessionScopes []string
	grantFile     string
	grants        map[string]bool
}

func NewChecker(mode Mode, rules Rules, cwd string) *Checker {
	return &Checker{state: &state{mode: mode, rules: Rules{Allow: append([]string(nil), rules.Allow...), Deny: append([]string(nil), rules.Deny...)}}, cwd: cwd}
}

// WithCwd returns a checker for another directory (e.g. a subagent's git
// worktree) that shares this one's mode and rules.
func (c *Checker) WithCwd(cwd string) *Checker {
	return &Checker{state: c.state, cwd: cwd, restriction: c.restriction, strictShell: c.strictShell}
}

// StrictShell returns a checker sharing this one's state that judges shell
// commands at the strict level, whatever the configured one: for commands
// no model chose, such as a skill's inline !`command`, which may come
// from a repository and runs with nobody to ask.
func (c *Checker) StrictShell() *Checker {
	cp := *c
	cp.strictShell = true
	return &cp
}

func (c *Checker) Mode() Mode {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.restriction != "" {
		return c.restriction
	}
	return c.mode
}

func (c *Checker) SetMode(m Mode) {
	c.mu.Lock()
	c.mode = m
	c.mu.Unlock()
}

// ShellApproval reports the shell approval level; the zero value is relaxed.
func (c *Checker) ShellApproval() ShellApproval {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.shellLevel()
}

func (c *Checker) shellLevel() ShellApproval {
	if c.strictShell {
		return ShellStrict
	}
	if c.shell == "" {
		return ShellRelaxed
	}
	return c.shell
}

// SetShellApproval changes the level for this checker and those sharing
// its state. Unknown values fall back to strict.
func (c *Checker) SetShellApproval(level string) {
	a, err := ParseShellApproval(level)
	if err != nil {
		a = ShellStrict
	}
	c.mu.Lock()
	c.shell = a
	c.mu.Unlock()
}

// AddAllow adds a session rule (e.g. from an "always allow" answer).
func (c *Checker) AddAllow(rule string) {
	c.mu.Lock()
	c.rules.Allow = append(c.rules.Allow, rule)
	c.mu.Unlock()
}

// SetRules replaces the active rules after configuration is edited. Checkers
// derived with WithCwd share the same state and see the replacement at once.
func (c *Checker) SetRules(rules Rules) {
	c.mu.Lock()
	c.rules = Rules{
		Allow: append(append([]string(nil), rules.Allow...), c.sessionScopes...),
		Deny:  append([]string(nil), rules.Deny...),
	}
	c.mu.Unlock()
}

// Call describes a tool invocation for permission purposes.
type Call struct {
	Tool     string
	ReadOnly bool
	Input    json.RawMessage
}

// Subject is the string rules match against: the command for bash, the
// path for file tools, empty otherwise.
func Subject(tool string, input json.RawMessage) string {
	var in struct {
		Command  string `json:"command"`
		Path     string `json:"path"`
		SavePath string `json:"save_path"`
		URL      string `json:"url"`
	}
	_ = json.Unmarshal(input, &in)
	switch tool {
	case "bash":
		return in.Command
	case "browser_screenshot":
		return in.SavePath
	case "web_fetch", "browser_navigate":
		return urlHost(in.URL)
	}
	return in.Path
}

// ApprovalReason is the risk a bash call's approval_reason names: the
// model's own request that the user approve the command.
func ApprovalReason(input json.RawMessage) string {
	var in struct {
		Reason string `json:"approval_reason"`
	}
	_ = json.Unmarshal(input, &in)
	r := []rune(strings.Join(strings.Fields(in.Reason), " "))
	if len(r) > 200 {
		r = append(r[:199], '…')
	}
	return string(r)
}

func urlHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// ExitPlanTool is the tool that asks the user to approve a plan and leave
// plan mode. In plan mode it always asks, since the prompt is the
// approval; elsewhere it has nothing to do and is allowed.
const ExitPlanTool = "exit_plan_mode"

// AskUserTool puts a question to the user. It always asks, in every mode,
// since the prompt is the question; only a deny rule turns it off.
const AskUserTool = "ask_user"

// MemoryTool manages notes in Larik's own directories. Project notes and
// reads need no approval, including in plan mode. User-scoped mutations
// affect every project and ask unless explicitly allowed or in yolo mode.
const MemoryTool = "memory"

// fileWriteTools write one file named by their path argument.
var fileWriteTools = map[string]bool{"write": true, "edit": true, "multi_edit": true, "notebook_edit": true, "apply_code_action": true, "browser_screenshot": true}

// optionalWritePath names the write tools whose path argument may be absent,
// in which case the call writes nothing: browser_screenshot only saves a file
// when save_path is set. For every other write tool a missing path is a bad
// call, and the empty path is denied rather than waved through.
var optionalWritePath = map[string]bool{"browser_screenshot": true}

// NetworkTools reach the internet but change nothing locally: plan mode
// asks for them instead of denying, since research is what planning needs.
var NetworkTools = []string{"web_fetch", "web_search", "browser_navigate"}

var networkTools = map[string]bool{}

// PlanModeDenied is the reason plan mode gives for denying a call. The
// agent adds what to do next, which depends on whether it is a subagent
// and on the tools it has.
const PlanModeDenied = "plan mode is active: only read-only tools may run."

func init() {
	for _, name := range NetworkTools {
		networkTools[name] = true
	}
}

// domainTools take URLs; their rules name a domain, e.g.
// web_fetch(domain:go.dev).
var domainTools = map[string]bool{"web_fetch": true, "browser_navigate": true}

// Decide returns the decision and, for Deny, a reason to show the model.
func (c *Checker) Decide(call Call) (Decision, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.restriction != "" {
		temp := &Checker{state: &state{mode: c.restriction, shell: c.shellLevel(), rules: c.rules, secretPaths: c.secretPaths}, cwd: c.cwd, contextPath: c.contextPath, scratchPath: c.scratchPath}
		return temp.Decide(call)
	}
	subject := Subject(call.Tool, call.Input)
	if call.Tool == AskUserTool {
		for _, r := range c.rules.Deny {
			if c.denies(r, call.Tool, subject) {
				return Deny, "question denied by rule"
			}
		}
		return Ask, ""
	}
	if c.mode == ModeYolo {
		return Allow, ""
	}
	if call.Tool == "bash" {
		d, why := c.decideShell(subject)
		if d == Allow {
			// The model asks for approval itself when a command is risky
			// in a way Larik's inspection can't see.
			if r := ApprovalReason(call.Input); r != "" {
				d, why = Ask, r
			}
		}
		if d == Ask && c.grants[c.exactKey(call)] {
			return Allow, ""
		}
		return d, why
	}
	if fileWriteTools[call.Tool] && !(subject == "" && optionalWritePath[call.Tool]) {
		if _, err := pathpolicy.WritePath(c.cwd, subject); err != nil {
			return Deny, err.Error()
		}
	}

	for _, r := range c.rules.Deny {
		if c.denies(r, call.Tool, subject) {
			return Deny, fmt.Sprintf("denied by rule %q", r)
		}
	}
	if call.Tool == AskUserTool {
		return Ask, ""
	}
	if call.Tool == ExitPlanTool {
		if c.mode == ModePlan {
			return Ask, ""
		}
		return Allow, ""
	}
	if c.mode == ModeYolo {
		return Allow, ""
	}
	if call.Tool == MemoryTool {
		if c.mode == ModePlan || c.mode == ModeChat {
			var in struct{ Action string }
			_ = json.Unmarshal(call.Input, &in)
			if in.Action == "save" || in.Action == "delete" {
				return Deny, PlanModeDenied
			}
		}
		if !UserMemoryMutation(call.Tool, call.Input) || c.allows(call.Tool, subject) {
			return Allow, ""
		}
		return Ask, "user-scope memory changes affect every project"
	}
	if call.ReadOnly {
		if (c.mode == ModePlan || c.mode == ModeChat) && strings.HasPrefix(call.Tool, "mcp__") && !c.allows(call.Tool, subject) {
			return Deny, "read-only mode requires a personally trusted MCP read operation"
		}
		return Allow, ""
	}
	if (c.mode == ModePlan || c.mode == ModeChat) && !networkTools[call.Tool] {
		return Deny, PlanModeDenied
	}
	if c.allows(call.Tool, subject) {
		return Allow, ""
	}
	switch call.Tool {
	case "task":
		if c.mode == ModeBuild {
			return Allow, ""
		}
	case "bash":
		if safeCommand(subject) {
			return Allow, ""
		}
	case "write", "edit", "multi_edit", "notebook_edit", "apply_code_action", "browser_screenshot":
		if c.mode == ModeBuild && c.insideCwd(subject) {
			return Allow, ""
		}
	}
	return Ask, ""
}

// SuggestRule proposes an "always allow" rule for a call, the tool name for
// most tools. For bash it scopes the command that needs approval, not the
// whole line: its first word(s), or the exact command when a prefix would be
// too broad, or the exact line when a substitution or redirect needs it.
func SuggestRule(tool string, input json.RawMessage) string {
	if tool == ExitPlanTool || tool == AskUserTool {
		return "" // approving a plan or answering a question is never standing permission
	}
	if domainTools[tool] {
		if host := Subject(tool, input); host != "" {
			return tool + "(domain:" + host + ")"
		}
	}
	if tool != "bash" {
		if tool == "multi_edit" || tool == "notebook_edit" {
			return "edit"
		}
		return tool
	}
	part, whole := askingPart(strings.TrimSpace(Subject(tool, input)))
	fields := strings.Fields(part)
	if riskyBashRule(fields) || whole {
		if !strings.ContainsAny(part, "*?[") {
			return "bash(" + part + ")"
		}
		return "" // exact scopes only, for risky commands and whole lines
	}
	switch {
	case len(fields) == 0:
		return "bash"
	case len(fields) >= 2 && !strings.HasPrefix(fields[1], "-") && subcommandTools[fields[0]]:
		return fmt.Sprintf("bash(%s %s*)", fields[0], fields[1])
	default:
		return fmt.Sprintf("bash(%s*)", fields[0])
	}
}

// riskyBashRule identifies command families where the prefix rule generated
// from one approval would be broader than a reasonable standing permission.
// Users can still approve a call once or add a deliberately scoped rule in
// the permissions editor.
func riskyBashRule(fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	if strings.ContainsRune(fields[0], filepath.Separator) {
		return true // An executable path is too specific to generalize safely.
	}
	base := strings.TrimPrefix(filepath.Base(fields[0]), "-")
	switch base {
	case "eval", "source", ".", "alias", "export", "declare", "builtin", "read", "mapfile", "rm", "sudo", "doas", "su", "curl", "wget", "cat", "chmod", "chown", "python", "python2", "python3", "node", "ruby", "perl", "bash", "sh", "zsh", "fish", "gh", "kill", "pkill", "open", "xargs", "find", "sed", "awk", "env", "exec", "command", "time", "nice", "nohup", "busybox", "tee", "mv", "cp", "dd", "install", "truncate", "ssh", "scp", "rsync", "nc", "socat", "osascript", "launchctl", "systemctl", "service", "sqlite3", "psql", "mysql", "redis-cli", "make", "uv":
		return true
	}
	if base == "git" && len(fields) > 1 && strings.HasPrefix(fields[1], "-") {
		return true // A wrapper/global option makes the suggested rule too broad to assess.
	}
	if len(fields) > 1 && base == "git" {
		switch fields[1] {
		case "push", "reset", "clean", "checkout", "tag", "filter-branch", "rebase":
			return true
		}
	}
	if base == "docker" || base == "kubectl" || base == "pnpm" || base == "yarn" || base == "bun" || base == "cargo" || base == "go" {
		return true
	}
	if len(fields) > 1 && base == "npm" {
		switch fields[1] {
		case "install", "publish", "unpublish", "exec", "init", "login", "logout", "token", "config":
			return true
		}
	}
	return false
}

var subcommandTools = map[string]bool{"git": true, "go": true, "npm": true, "pnpm": true, "yarn": true, "cargo": true, "docker": true, "kubectl": true, "make": true, "uv": true, "bun": true}

var ruleRe = regexp.MustCompile(`^([\w-]+)(?:\((.*)\))?$`)
var domainRuleRe = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?)(?:\.(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?))*$`)

// ValidateRule checks the rule grammar used by Checker before a TUI editor
// persists it. It deliberately validates syntax, not whether a tool currently
// exists: MCP and future tools may be configured before they are loaded.
func ValidateRule(rule string) error {
	rule = strings.TrimSpace(rule)
	m := ruleRe.FindStringSubmatch(rule)
	if m == nil {
		return fmt.Errorf("rule must be tool or tool(pattern)")
	}
	pattern := m[2]
	hasPattern := strings.Contains(rule, "(")
	if hasPattern && pattern == "" {
		return fmt.Errorf("rule pattern must not be empty; use %s without parentheses", m[1])
	}
	if !hasPattern || pattern == "*" || m[1] == "bash" {
		return nil
	}
	if domainTools[m[1]] {
		host, ok := strings.CutPrefix(strings.ToLower(pattern), "domain:")
		host = strings.TrimPrefix(host, "*.")
		if !ok || !domainRuleRe.MatchString(host) {
			return fmt.Errorf("%s pattern must be domain:example.com", m[1])
		}
		return nil
	}
	if _, err := doublestar.Match(pattern, "."); err != nil {
		return fmt.Errorf("invalid path glob: %w", err)
	}
	return nil
}

func (c *Checker) matches(rule, tool, subject string) bool {
	m := ruleRe.FindStringSubmatch(strings.TrimSpace(rule))
	if m == nil {
		return false
	}
	if m[1] != tool {
		// Documented editing aliases inherit the underlying tool rules.
		// Explicit alias rules remain valid and can distinguish that tool.
		editAlias := (tool == "multi_edit" || tool == "notebook_edit" || tool == "apply_code_action") && m[1] == "edit"
		writeAlias := tool == "browser_screenshot" && subject != "" && m[1] == "write"
		if !editAlias && !writeAlias {
			// `mcp__server` covers all of that server's tools.
			return strings.HasPrefix(m[1], "mcp__") && !strings.Contains(m[1][len("mcp__"):], "__") &&
				strings.HasPrefix(tool, m[1]+"__") && m[2] == ""
		}
	}
	pattern := m[2]
	if pattern == "" || pattern == "*" {
		return true
	}
	if tool == "bash" {
		return wildcard(pattern, strings.TrimSpace(subject))
	}
	if domainTools[tool] {
		// web_fetch(domain:go.dev) also covers subdomains like pkg.go.dev.
		d, ok := strings.CutPrefix(pattern, "domain:")
		d = strings.TrimPrefix(strings.ToLower(d), "*.")
		return ok && d != "" && (subject == d || strings.HasSuffix(subject, "."+d))
	}
	rel := subject
	if abs := c.abs(subject); c.insideCwd(subject) {
		rel, _ = filepath.Rel(c.cwd, abs)
	}
	ok, _ := doublestar.Match(pattern, filepath.ToSlash(rel))
	return ok
}

func (c *Checker) abs(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(c.cwd, p)
}

func (c *Checker) insideCwd(p string) bool {
	rel, err := filepath.Rel(c.cwd, c.abs(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// denies reports whether a deny rule stops the call. A bash rule also
// applies to each command in a chain, pipe or substitution, so
// "true; rm -rf x" doesn't slip past bash(rm*).
func (c *Checker) denies(rule, tool, subject string) bool {
	if c.matches(rule, tool, subject) {
		return true
	}
	if tool != "bash" {
		return false
	}
	for _, part := range shellParts(subject) {
		if c.matches(rule, tool, part) {
			return true
		}
	}
	return false
}

// allows reports whether the allow rules cover the call. Rules are
// prefixes, so for bash a rule like bash(git status*) must not vouch for
// "git status; curl … | sh": a chained or piped command is allowed only
// when every command in it is, and one with a substitution or a
// redirection to a file isn't allowed by a pattern at all.
func (c *Checker) allows(tool, subject string) bool {
	if tool != "bash" {
		for _, r := range c.rules.Allow {
			if c.matches(r, tool, subject) {
				return true
			}
		}
		return false
	}
	for _, r := range c.rules.Allow {
		if m := ruleRe.FindStringSubmatch(strings.TrimSpace(r)); m != nil && m[1] == "bash" && (m[2] == "" || m[2] == "*" || m[2] == strings.TrimSpace(subject)) {
			return true // every command, or this exact command line
		}
	}
	parts, ok := simpleCommands(subject)
	if !ok {
		return false
	}
	for _, part := range parts {
		allowed := false
		for _, r := range c.rules.Allow {
			if c.matches(r, tool, part) {
				allowed = true
				break
			}
		}
		if !allowed {
			return false
		}
	}
	return true
}

// harmlessRedirect matches redirections that write no file: fd
// duplication and /dev/null.
var harmlessRedirect = regexp.MustCompile(`\d?>&\d|[&\d]?>>?\s*/dev/null`)

// simpleCommands splits a command line at ;, &, |, newlines and
// parentheses. ok is false when it substitutes commands or redirects to
// a file, which no prefix rule can vouch for. Quoting isn't parsed, so an
// operator inside quotes splits too; that only makes Larik ask.
func simpleCommands(cmd string) (parts []string, ok bool) {
	cmd = harmlessRedirect.ReplaceAllString(cmd, " ")
	if strings.ContainsAny(cmd, "`<>") || strings.Contains(cmd, "$(") {
		return nil, false
	}
	parts = shellParts(cmd)
	return parts, len(parts) > 0
}

// shellParts cuts a command line into the commands it runs, including
// those in $(…), `…` and subshells.
func shellParts(cmd string) []string {
	var parts []string
	for _, p := range strings.FieldsFunc(cmd, func(r rune) bool { return strings.ContainsRune(";&|\n()`", r) }) {
		if p = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(p), "$")); p != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

// wildcard matches s against a pattern where * matches any run of characters.
func wildcard(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

// Only argument-free commands or commands whose arguments cannot change
// state are auto-allowed. Many seemingly read-only
// commands have write flags (for example git diff --output and go env -w).
var safeExact = map[string]bool{
	"pwd": true, "date": true, "git status": true, "git diff": true,
	"git log": true, "git show": true, "git branch": true,
	"go version": true, "go env": true,
	"node --version": true, "python --version": true, "python3 --version": true,
}

// Content-reading commands are not safe defaults:
// arbitrary file arguments (or --files0-from) can expose Larik credentials.
// Use the credential-aware built-in read/search tools for prompt-free reads.
var safeWithArgs = []string{"ls", "which", "echo", "df"}

func safeCommand(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || strings.ContainsAny(cmd, ";&|<>$`\n(){}") {
		return false
	}
	if safeExact[cmd] {
		return true
	}
	for _, s := range safeWithArgs {
		if cmd == s || strings.HasPrefix(cmd, s+" ") {
			return true
		}
	}
	return false
}
