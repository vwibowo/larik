package permission

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Shell inspection is an advisory policy, not a sandbox. In particular a
// recognized build command executes repository code with account privileges.
func (c *Checker) decideShell(command string) (Decision, string) {
	tree, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return Deny, "invalid Bash: " + err.Error()
	}
	readOnly := c.mode == ModePlan || c.mode == ModeChat
	decision, reason := Allow, ""
	unknown := func(why string) {
		if decision != Deny {
			decision, reason = Ask, why
			if readOnly {
				decision = Deny
			}
		}
	}
	syntax.Walk(tree, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.FuncDecl:
			unknown("dynamic shell execution needs approval")
			return true
		case *syntax.Redirect:
			target, ok := literalWord(n.Word)
			if !ok {
				unknown("dynamic redirect target")
				return false
			}
			if n.Op == syntax.Hdoc || n.Op == syntax.DashHdoc {
				return true
			}
			if n.Op == syntax.RdrIn {
				return true
			}
			if target == "/dev/null" || (n.Op == syntax.DplOut && (target == "1" || target == "2")) {
				return true
			}
			if readOnly && !c.runtimeWrite(target) {
				decision, reason = Deny, "read-only mode denies file redirection"
				return false
			}
			if !c.runtimeWrite(target) && !c.shellPath(target) {
				unknown("redirect leaves project scope")
			}
		case *syntax.CallExpr:
			if len(n.Assigns) > 0 {
				unknown("environment overrides need approval")
			}
			if len(n.Args) == 0 {
				return true
			}
			args := make([]string, len(n.Args))
			for i, w := range n.Args {
				var ok bool
				args[i], ok = literalWord(w)
				if !ok {
					unknown("dynamic shell arguments")
					return true
				}
			}
			name := args[0]
			if filepath.Base(name) != name {
				unknown("executable path needs approval")
				return true
			}
			for _, rule := range c.rules.Deny {
				if c.matches(rule, "bash", strings.Join(args, " ")) {
					decision, reason = Deny, fmt.Sprintf("denied by rule %q", rule)
					return false
				}
			}
			if tool, ok := MCPShellCall(args); ok {
				// `larik mcp call` is judged as the MCP tool it calls, by
				// the same mcp__ rules, so moving MCP into bash neither
				// loosens nor loses them.
				for _, rule := range c.rules.Deny {
					if c.denies(rule, tool, "") {
						decision, reason = Deny, fmt.Sprintf("denied by rule %q", rule)
						return false
					}
				}
				if c.allows(tool, "") {
					return true
				}
				if readOnly {
					decision, reason = Deny, "read-only mode requires a personally trusted MCP operation"
					return true
				}
				unknown(tool + " needs approval")
				return true
			}
			for _, arg := range args[1:] {
				if c.sensitivePath(arg) {
					unknown("credential path needs approval")
				}
			}
			effect := shellEffect(args)
			if effect == "read" {
				for _, arg := range args[1:] {
					lower := strings.ToLower(arg)
					if strings.Contains(lower, "auth.json") || strings.Contains(lower, ".env") || strings.Contains(lower, ".ssh/") || strings.Contains(lower, ".aws/") || strings.Contains(lower, "credentials") {
						unknown("credential access needs approval")
					}
				}
				for _, arg := range args[1:] {
					if strings.HasPrefix(arg, "-") && (strings.Contains(arg, "output") || strings.Contains(arg, "pre=") || arg == "--pre" || strings.Contains(arg, "hostname-bin") || strings.Contains(arg, "textconv") || strings.Contains(arg, "ext-diff") || arg == "-o" || arg == "-w" || arg == "-i" || strings.HasPrefix(arg, "--exec") || arg == "-exec" || arg == "-delete") {
						unknown("command option may write or execute")
					}
				}
				return true
			}
			if readOnly && effect == "write" {
				safe := len(args) > 1
				for _, arg := range args[1:] {
					if strings.HasPrefix(arg, "-") || !c.runtimeWrite(arg) {
						safe = false
					}
				}
				if safe {
					return true
				}
			}
			if readOnly {
				decision, reason = Deny, "read-only mode denies mutations and unknown commands"
				return true
			}
			if effect == "write" {
				for _, arg := range args[1:] {
					if !strings.HasPrefix(arg, "-") && !c.shellPath(arg) {
						unknown("file operation leaves project scope")
					}
				}
				return true
			}
			if effect == "build" {
				return true
			}
			// Exact/session rules are considered only after the entire syntax tree
			// has been inspected. They never bypass read-only mode or a deny.
			unknown("dangerous or unknown command needs approval")
		}
		return true
	})
	if decision == Ask && c.allows("bash", command) {
		return Allow, ""
	}
	return decision, reason
}

func literalWord(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b strings.Builder
	var parts func([]syntax.WordPart) bool
	parts = func(ps []syntax.WordPart) bool {
		for _, p := range ps {
			switch v := p.(type) {
			case *syntax.Lit:
				b.WriteString(v.Value)
			case *syntax.SglQuoted:
				b.WriteString(v.Value)
			case *syntax.DblQuoted:
				if !parts(v.Parts) {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	ok := parts(w.Parts)
	return b.String(), ok
}
func (c *Checker) shellPath(path string) bool {
	absolute := c.abs(path)
	for parent := absolute; ; parent = filepath.Dir(parent) {
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			rel, _ := filepath.Rel(parent, absolute)
			absolute = filepath.Join(resolved, rel)
			break
		}
		if filepath.Dir(parent) == parent {
			break
		}
	}
	root := c.cwd
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	rel, err := filepath.Rel(root, absolute)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && rel != ".git" && !strings.HasPrefix(rel, ".git"+string(os.PathSeparator))
}
func shellEffect(a []string) string {
	switch a[0] {
	case "cd":
		if len(a) == 1 || (len(a) == 2 && !strings.HasPrefix(a[1], "-")) {
			return "read"
		}
	case "pwd", "ls", "cat", "head", "tail", "rg", "grep", "wc", "stat", "file", "which", "date", "echo", "printf", "true", "false":
		return "read"
	case "larik":
		if len(a) > 2 && a[1] == "web" && (a[2] == "search" || a[2] == "fetch") {
			return "read"
		}
		// Listing servers and reading their schemas and resources sends
		// nothing but names to a server; calls go through MCPShellCall.
		if len(a) > 2 && a[1] == "mcp" {
			switch a[2] {
			case "list", "describe", "resources", "read":
				return "read"
			}
		}
	case "git":
		if len(a) > 1 {
			switch a[1] {
			case "status", "diff", "log", "show", "ls-files", "rev-parse":
				return "read"
			}
		}
	case "go":
		if len(a) > 1 {
			switch a[1] {
			case "version":
				return "read"
			case "build", "test", "vet":
				return "build"
			}
		}
	case "cargo":
		if len(a) > 1 && (a[1] == "build" || a[1] == "test" || a[1] == "check") {
			return "build"
		}
	case "npm", "pnpm", "yarn":
		if len(a) > 2 && a[1] == "run" && (a[2] == "build" || a[2] == "test") {
			return "build"
		}
	case "mkdir", "touch", "cp", "mv":
		return "write"
	case "rm":
		if len(a) == 2 && !strings.ContainsAny(a[1], "*?[") && !strings.HasPrefix(a[1], "-") {
			return "write"
		}
	}
	return "unknown"
}

// MCPShellCall reports whether argv is `larik mcp call SERVER TOOL …`, and
// the MCP tool name it calls.
func MCPShellCall(args []string) (string, bool) {
	if len(args) < 5 || args[0] != "larik" || args[1] != "mcp" || args[2] != "call" {
		return "", false
	}
	return MCPToolName(args[3], args[4]), true
}
