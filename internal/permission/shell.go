package permission

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
			// A rule vouches for one simple command, judged by its own source
			// text, so approving `tree*` also covers `tree | head` and a chain
			// is allowed only when each command in it is. Rules never lift a
			// read-only mode, a deny, or a substitution or redirect found
			// elsewhere in the tree.
			text := callText(command, n)
			for _, rule := range c.rules.Deny {
				if c.matches(rule, "bash", text) {
					decision, reason = Deny, fmt.Sprintf("denied by rule %q", rule)
					return false
				}
			}
			covered := !readOnly && c.allowsPart(text)
			ask := func(why string) {
				if !covered {
					unknown(why)
				}
			}
			if len(n.Assigns) > 0 {
				ask("environment overrides need approval")
			}
			if len(n.Args) == 0 {
				return true
			}
			args := make([]string, len(n.Args))
			for i, w := range n.Args {
				var ok bool
				args[i], ok = literalWord(w)
				if !ok {
					ask("dynamic shell arguments")
					return true
				}
			}
			name := args[0]
			if filepath.Base(name) != name {
				ask("executable path needs approval")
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
				ask(tool + " needs approval")
				return true
			}
			for _, arg := range args[1:] {
				if c.sensitivePath(arg) {
					ask("credential path needs approval")
				}
			}
			effect := shellEffect(args)
			if effect == "read" {
				if why := readRisk(args); why != "" {
					ask(why)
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
				for _, arg := range writeTargets(args) {
					if !c.shellPath(arg) {
						ask("file operation leaves project scope")
					}
				}
				return true
			}
			if effect == "build" {
				return true
			}
			// Exact/session rules are considered only after the entire syntax tree
			// has been inspected. They never bypass read-only mode or a deny.
			ask("dangerous or unknown command needs approval")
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
	case "pwd", "ls", "cat", "head", "tail", "rg", "grep", "egrep", "fgrep", "wc", "stat", "file", "which", "date", "echo", "printf", "true", "false",
		"nl", "tac", "rev", "cut", "tr", "column", "comm", "paste", "fold", "diff", "cmp", "basename", "dirname", "realpath", "readlink",
		"du", "df", "tree", "sort", "strings", "od", "hexdump", "md5", "md5sum", "shasum", "sha1sum", "sha256sum", "test", "[", "seq":
		return "read"
	case "uniq", "xxd":
		// A second file operand is where they write their output.
		if len(operands(a)) <= 1 {
			return "read"
		}
	case "find":
		return "read" // primaries that run or write are caught by readRisk
	case "sed":
		return sedEffect(a)
	case "awk":
		if awkReads(a) {
			return "read"
		}
	case "jq":
		// $ENV and env expose the process environment, secrets included.
		if !strings.Contains(strings.Join(a[1:], " "), "env") && !strings.Contains(strings.Join(a[1:], " "), "ENV") {
			return "read"
		}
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
			case "status", "diff", "log", "show", "ls-files", "rev-parse", "grep", "blame", "ls-tree", "cat-file", "describe", "merge-base", "rev-list", "shortlog":
				return "read"
			}
		}
	case "go":
		if len(a) > 1 {
			switch a[1] {
			case "version", "doc", "list", "env":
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

// operands returns the arguments after the command name that are not options.
func operands(a []string) []string {
	var out []string
	for _, arg := range a[1:] {
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			out = append(out, arg)
		}
	}
	return out
}

// readRisk names what makes a read command unsafe to run without asking:
// a credential operand, or an option that writes a file or runs a program.
// Options are judged per command, so `grep -i` and `rg -o` stay reads.
func readRisk(a []string) string {
	for _, arg := range a[1:] {
		lower := strings.ToLower(arg)
		if strings.Contains(lower, "auth.json") || strings.Contains(lower, ".env") || strings.Contains(lower, ".ssh/") || strings.Contains(lower, ".aws/") || strings.Contains(lower, "credentials") {
			return "credential access needs approval"
		}
	}
	for _, arg := range a[1:] {
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		if arg == "--pre" || strings.HasPrefix(arg, "--pre=") {
			return "command option may write or execute"
		}
		for _, bad := range []string{"output", "exec", "hostname-bin", "textconv", "ext-diff", "compress-program", "open-files-in-pager", "toolexec", "files0-from"} {
			if strings.Contains(arg, bad) {
				return "command option may write or execute"
			}
		}
	}
	// Single letters are short flags, found anywhere in a cluster such as
	// -no; longer names must match whole, or with =value.
	var bad []string
	switch a[0] {
	case "find":
		bad = []string{"-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls"}
	case "sort", "tree":
		bad = []string{"o"}
	case "xxd":
		bad = []string{"r"}
	case "git":
		bad = []string{"O"}
	case "go":
		bad = []string{"-toolexec", "-exec"}
		if len(a) > 1 && a[1] == "env" {
			bad = append(bad, "w", "u")
		}
	}
	for _, arg := range a[1:] {
		if !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--") {
			continue
		}
		for _, b := range bad {
			if len(b) == 1 && strings.Contains(arg[1:], b) || arg == b || strings.HasPrefix(arg, b+"=") {
				return "command option may write or execute"
			}
		}
	}
	return ""
}

// sedScript matches sed programs that only print, delete from the output,
// quit or substitute: no w, W, e, r or R command and no w or e flag, so the
// script itself can neither write a file nor run one.
var sedScript = func() *regexp.Regexp {
	re := `(?:[^/\\\n]|\\.)*`
	addr := `(?:[0-9]+|\$|/` + re + `/)`
	cmd := `(?:[pdqQ=]|[qQ][0-9]+|s/` + re + `/` + re + `/[gpiI0-9]*|y/` + re + `/` + re + `/)`
	one := `\s*(?:` + addr + `(?:\s*,\s*(?:` + addr + `|\+[0-9]+))?)?\s*!?\s*` + cmd + `\s*`
	return regexp.MustCompile(`^` + one + `(?:[;\n]` + one + `)*;?\s*$`)
}()

// sedEffect is read for a printing script, write when -i edits files in
// place with such a script, and unknown for anything else.
func sedEffect(a []string) string {
	inPlace, scripts, files := false, []string(nil), []string(nil)
	for i := 1; i < len(a); i++ {
		arg := a[i]
		switch {
		case arg == "-e" || arg == "--expression":
			if i+1 >= len(a) {
				return "unknown"
			}
			i++
			scripts = append(scripts, a[i])
		case strings.HasPrefix(arg, "--expression="):
			scripts = append(scripts, strings.TrimPrefix(arg, "--expression="))
		case arg == "-i" || arg == "-I" || strings.HasPrefix(arg, "-i") || strings.HasPrefix(arg, "--in-place"):
			inPlace = true
			if (arg == "-i" || arg == "-I") && i+1 < len(a) && a[i+1] == "" {
				i++ // BSD sed's empty backup suffix: -i ''
			}
		case arg == "-n" || arg == "-E" || arg == "-r" || arg == "-s" || arg == "-u" || arg == "-z" || arg == "--quiet" || arg == "--silent" || arg == "-ne" || arg == "-nE" || arg == "-En":
		case strings.HasPrefix(arg, "-") && arg != "-":
			return "unknown" // -f reads a script file; others are unexpected
		case scripts == nil:
			scripts = append(scripts, arg)
		default:
			files = append(files, arg)
		}
	}
	if len(scripts) == 0 {
		return "unknown"
	}
	for _, script := range scripts {
		if !sedScript.MatchString(script) {
			return "unknown"
		}
	}
	if inPlace {
		if len(files) == 0 {
			return "unknown"
		}
		return "write"
	}
	return "read"
}

// writeTargets returns the operands a write command changes. For sed -i
// those are the files after the script.
func writeTargets(a []string) []string {
	if a[0] == "sed" {
		var files []string
		seenScript := false
		for i := 1; i < len(a); i++ {
			switch arg := a[i]; {
			case arg == "-e" || arg == "--expression":
				i++
				seenScript = true
			case (arg == "-i" || arg == "-I") && i+1 < len(a) && a[i+1] == "":
				i++
			case strings.HasPrefix(arg, "-"):
				if strings.HasPrefix(arg, "--expression=") {
					seenScript = true
				}
			case !seenScript:
				seenScript = true
			default:
				files = append(files, arg)
			}
		}
		return files
	}
	return operands(a)
}

// awkReads reports whether an awk program can only print to standard
// output: no system(), getline, pipe, output redirection or ENVIRON, and
// no option that loads code from a file.
func awkReads(a []string) bool {
	program := ""
	for i := 1; i < len(a); i++ {
		arg := a[i]
		switch {
		case arg == "-F" || arg == "-v":
			i++
		case strings.HasPrefix(arg, "-F") || strings.HasPrefix(arg, "-v"):
		case strings.HasPrefix(arg, "-"):
			return false
		default:
			program = arg
			i = len(a)
		}
	}
	if program == "" {
		return false
	}
	for _, bad := range []string{"system", "getline", "|", ">", "ENVIRON", "close", "fflush", "@"} {
		if strings.Contains(program, bad) {
			return false
		}
	}
	return true
}

// callText is the source of one simple command, quotes included, which is
// what bash rules match.
func callText(command string, n *syntax.CallExpr) string {
	start, end := int(n.Pos().Offset()), int(n.End().Offset())
	if start < 0 || end > len(command) || start > end {
		return ""
	}
	return strings.TrimSpace(command[start:end])
}

// allowsPart reports whether an allow rule covers one simple command.
func (c *Checker) allowsPart(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range c.rules.Allow {
		if c.matches(r, "bash", text) {
			return true
		}
	}
	return false
}

// askingPart returns the first simple command in a command line that would
// need approval on its own, so "don't ask again" names that command rather
// than whatever happens to come first. whole is true when no single command
// accounts for the question (a substitution or a redirect to a file is
// involved): then only the exact line can be remembered.
func askingPart(command string) (part string, whole bool) {
	tree, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return command, true
	}
	syntax.Walk(tree, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.FuncDecl:
			whole = true
		case *syntax.Redirect:
			target, ok := literalWord(n.Word)
			if !ok || (n.Op != syntax.Hdoc && n.Op != syntax.DashHdoc && n.Op != syntax.RdrIn && target != "/dev/null" && !(n.Op == syntax.DplOut && (target == "1" || target == "2"))) {
				whole = true
			}
		case *syntax.CallExpr:
			if part != "" || len(n.Args) == 0 {
				return true
			}
			args := make([]string, len(n.Args))
			for i, w := range n.Args {
				var ok bool
				if args[i], ok = literalWord(w); !ok {
					part = callText(command, n)
					return true
				}
			}
			if len(n.Assigns) > 0 || filepath.Base(args[0]) != args[0] {
				part = callText(command, n)
				return true
			}
			switch shellEffect(args) {
			case "read":
				if readRisk(args) != "" {
					part = callText(command, n)
				}
			case "build":
			case "write":
				for _, arg := range writeTargets(args) {
					if filepath.IsAbs(arg) || strings.HasPrefix(arg, "~") || strings.Contains(arg, "..") || strings.HasPrefix(arg, ".git") {
						part = callText(command, n)
					}
				}
			default:
				part = callText(command, n)
			}
		}
		return true
	})
	if whole {
		return command, true
	}
	if part == "" {
		return command, false
	}
	return part, false
}

// MCPShellCall reports whether argv is `larik mcp call SERVER TOOL …`, and
// the MCP tool name it calls.
func MCPShellCall(args []string) (string, bool) {
	if len(args) < 5 || args[0] != "larik" || args[1] != "mcp" || args[2] != "call" {
		return "", false
	}
	return MCPToolName(args[3], args[4]), true
}
