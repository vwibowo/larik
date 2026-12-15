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
//
// Outside the read-only modes the shell approval level decides what an
// unrecognized command costs: strict asks; relaxed runs it unless it is on
// Larik's danger list; model runs it unless it hits the small floor (see
// floorRisk). Whatever the level, deny rules, credential paths and writes
// outside the project are judged the same way, and the model can always
// ask with approval_reason.
func (c *Checker) decideShell(command string) (Decision, string) {
	return c.decideShellDepth(command, 0)
}

func (c *Checker) decideShellDepth(command string, depth int) (Decision, string) {
	tree, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return Deny, "invalid Bash: " + err.Error()
	}
	readOnly := c.mode == ModePlan || c.mode == ModeChat
	level := c.shellLevel()
	loose := !readOnly && level != ShellStrict
	decision, reason := Allow, ""
	unknown := func(why string) {
		if decision != Deny {
			decision, reason = Ask, why
			if readOnly {
				decision = Deny
			}
		}
	}
	// nested judges a script handed to a shell (bash -c, a here-document)
	// as if it were typed, so wrapping a command in bash -c hides nothing.
	nested := func(script string) {
		if depth >= 4 {
			unknown("deeply nested shell script needs approval")
			return
		}
		switch d, why := c.decideShellDepth(script, depth+1); d {
		case Deny:
			if decision != Deny {
				decision, reason = Deny, why
			}
		case Ask:
			unknown(why)
		}
	}
	syntax.Walk(tree, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.FuncDecl:
			// The commands inside are walked like any other; only strict
			// asks about the construct itself.
			if !loose {
				unknown("dynamic shell execution needs approval")
			}
			return true
		case *syntax.BinaryCmd:
			if loose && (n.Op == syntax.Pipe || n.Op == syntax.PipeAll) {
				if call, ok := n.Y.Cmd.(*syntax.CallExpr); ok && stdinInterpreter(call) {
					unknown("piping into an interpreter runs code Larik can't see")
				}
			}
		case *syntax.Stmt:
			if !loose {
				return true
			}
			call, ok := n.Cmd.(*syntax.CallExpr)
			if !ok || !stdinInterpreter(call) {
				return true
			}
			for _, r := range n.Redirs {
				switch r.Op {
				case syntax.Hdoc, syntax.DashHdoc:
					if !isShell(callName(call)) {
						continue // python3 - <<EOF: the script is in the command
					}
					if body, ok := literalWord(r.Hdoc); ok {
						nested(body)
					} else {
						unknown("dynamic shell script needs approval")
					}
				case syntax.WordHdoc:
					if body, ok := literalWord(r.Word); ok && isShell(callName(call)) {
						nested(body)
					} else if !ok {
						unknown("dynamic shell script needs approval")
					}
				case syntax.RdrIn:
					if target, ok := literalWord(r.Word); !ok || !c.shellPath(target) {
						unknown("running a script from outside the project needs approval")
					}
				}
			}
		case *syntax.Redirect:
			target, ok := literalWord(n.Word)
			if n.Op == syntax.Hdoc || n.Op == syntax.DashHdoc {
				return true
			}
			if n.Op == syntax.WordHdoc {
				// A here-string writes nothing; what it feeds is judged
				// with its statement.
				if !ok && !loose {
					unknown("dynamic redirect target")
				}
				return true
			}
			if !ok {
				unknown("dynamic redirect target")
				return false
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
			if len(n.Assigns) > 0 && !loose {
				ask("environment overrides need approval")
			}
			if len(n.Args) == 0 {
				return true
			}
			args := make([]string, len(n.Args))
			dynamic := false
			for i, w := range n.Args {
				var ok bool
				args[i], ok = literalWord(w)
				if !ok {
					if !loose || i == 0 {
						ask("dynamic shell arguments")
						return true
					}
					// Judge the command by its literal words; the
					// unknown one can't name a safe path.
					args[i], dynamic = dynamicArg, true
				}
			}
			name := args[0]
			if filepath.Base(name) != name {
				if !loose {
					ask("executable path needs approval")
					return true
				}
				args[0] = filepath.Base(name)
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
					if dynamic && arg == dynamicArg || !c.shellPath(arg) {
						ask("file operation leaves project scope")
					}
				}
				return true
			}
			if effect == "build" {
				return true
			}
			if !loose {
				// Exact/session rules are considered only after the entire
				// syntax tree has been inspected. They never bypass
				// read-only mode or a deny.
				ask("dangerous or unknown command needs approval")
				return true
			}
			inner := unwrapCommand(args)
			if len(inner) == 0 {
				return true
			}
			if text, found := desktopControlInput(inner); found {
				// `larik desktop control` types a command line into a
				// terminal pane; it is judged as if typed here.
				if text == dynamicArg {
					ask("dynamic terminal input needs approval")
				} else if _, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), ""); err != nil {
					ask("terminal input Larik can't inspect needs approval")
				} else {
					nested(text)
				}
				return true
			}
			if script, ok := shellScriptArg(inner); ok {
				if script == dynamicArg {
					ask("dynamic shell script needs approval")
				} else {
					nested(script)
				}
				return true
			}
			if why := c.floorRisk(inner); why != "" {
				ask(why)
				return true
			}
			if level == ShellRelaxed {
				if why := c.dangerRisk(inner); why != "" {
					ask(why)
				}
			}
		}
		return true
	})
	if decision == Ask && c.allows("bash", command) {
		return Allow, ""
	}
	return decision, reason
}

// dynamicArg stands in for a word whose value is only known when the
// command runs.
const dynamicArg = "\x00dynamic"

var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}

func isShell(name string) bool { return shells[name] }

// interpreters run a program they are given, from a file operand or stdin.
var interpreters = map[string]bool{"python": true, "python2": true, "python3": true, "node": true, "deno": true, "bun": true, "perl": true, "ruby": true, "php": true, "lua": true, "osascript": true}

// callName is a call's command name, wrappers like env and nohup removed.
func callName(call *syntax.CallExpr) string {
	args := make([]string, 0, len(call.Args))
	for _, w := range call.Args {
		a, ok := literalWord(w)
		if !ok {
			a = dynamicArg
		}
		args = append(args, a)
	}
	inner := unwrapCommand(args)
	if len(inner) == 0 {
		return ""
	}
	return filepath.Base(inner[0])
}

// stdinInterpreter reports whether a call runs a shell or interpreter on a
// program read from stdin: one with no script operand and no -c or -e.
func stdinInterpreter(call *syntax.CallExpr) bool {
	args := make([]string, 0, len(call.Args))
	for _, w := range call.Args {
		a, ok := literalWord(w)
		if !ok {
			a = dynamicArg
		}
		args = append(args, a)
	}
	inner := unwrapCommand(args)
	if len(inner) == 0 {
		return false
	}
	name := filepath.Base(inner[0])
	if !shells[name] && !interpreters[name] && !strings.HasPrefix(name, "python3.") {
		return false
	}
	for _, arg := range inner[1:] {
		switch {
		case arg == "-" || arg == "-s" || arg == "--":
			return true
		case arg == "-c" || arg == "-e" || arg == "-m" || arg == "--eval" || arg == "-E" ||
			(shells[name] && strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.Contains(arg, "c")):
			return false
		case !strings.HasPrefix(arg, "-"):
			return false // a script file
		}
	}
	return true
}

// unwrapCommand strips commands that only run another one (env, nohup,
// time, timeout, xargs …), so `env rm -rf x` is judged as rm.
func unwrapCommand(args []string) []string {
	for len(args) > 0 {
		name := filepath.Base(args[0])
		rest := args[1:]
		switch name {
		case "env":
			for len(rest) > 0 && (strings.Contains(rest[0], "=") || strings.HasPrefix(rest[0], "-")) {
				if rest[0] == "-u" || rest[0] == "-C" || rest[0] == "-S" {
					rest = rest[min(2, len(rest)):]
					continue
				}
				rest = rest[1:]
			}
		case "nohup", "command", "exec", "builtin", "caffeinate", "time", "stdbuf", "unbuffer":
			for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
				rest = rest[1:]
			}
		case "nice", "ionice", "taskpolicy":
			for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
				if rest[0] == "-n" || rest[0] == "-c" {
					rest = rest[min(2, len(rest)):]
					continue
				}
				rest = rest[1:]
			}
		case "timeout", "gtimeout":
			for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
				if rest[0] == "-s" || rest[0] == "-k" {
					rest = rest[min(2, len(rest)):]
					continue
				}
				rest = rest[1:]
			}
			if len(rest) > 0 {
				rest = rest[1:] // the duration
			}
		case "xargs":
			for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
				switch rest[0] {
				case "-I", "-n", "-P", "-L", "-s", "-d", "-E", "-a":
					rest = rest[min(2, len(rest)):]
				default:
					rest = rest[1:]
				}
			}
			if len(rest) == 0 {
				return []string{"echo"} // xargs runs echo by default
			}
		default:
			return args
		}
		args = rest
	}
	return args
}

// shellScriptArg returns the script of `bash -c SCRIPT` and the like.
func shellScriptArg(args []string) (string, bool) {
	if !shells[filepath.Base(args[0])] {
		return "", false
	}
	for i, arg := range args[1:] {
		if arg == "--" || !strings.HasPrefix(arg, "-") {
			return "", false
		}
		if !strings.HasPrefix(arg, "--") && strings.Contains(arg, "c") {
			if i+2 < len(args) {
				return args[i+2], true
			}
			return "", false
		}
	}
	return "", false
}

// desktopControlInput returns the command line that `larik desktop control`
// would type into a terminal: --run of `pane open terminal`, --text of
// `pane N send`. Browser input (`pane N type --text`) goes to a web page, not
// a shell, and is not it.
func desktopControlInput(a []string) (text string, found bool) {
	if len(a) < 4 || filepath.Base(a[0]) != "larik" || a[1] != "desktop" || a[2] != "control" {
		return "", false
	}
	var flag string
	for _, arg := range a[3:] {
		switch arg {
		case "send":
			flag = "text"
		case "open":
			if flag == "" {
				flag = "run"
			}
		}
	}
	if flag == "" {
		return "", false
	}
	args := a[3:]
	for i := 0; i < len(args); i++ {
		name := strings.TrimLeft(args[i], "-")
		if len(name) == len(args[i]) || len(args[i])-len(name) > 2 {
			continue
		}
		if value, ok := strings.CutPrefix(name, flag+"="); ok {
			return value, true
		}
		if name == flag {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", false
		}
	}
	return "", false
}

// floorRisk names what Larik asks about even when it leaves risk to the
// model: privilege changes, the keychain, and evaluating code built at run
// time. Credentials and writes outside the project are checked elsewhere.
func (c *Checker) floorRisk(a []string) string {
	name := filepath.Base(a[0])
	switch name {
	case "sudo", "doas", "su", "pkexec", "run0":
		return "privilege escalation needs approval"
	case "security":
		return "keychain access needs approval"
	case "eval", "source", ".":
		for _, arg := range a[1:] {
			if arg == dynamicArg {
				return "evaluating generated code needs approval"
			}
		}
	}
	if (shells[name] || interpreters[name]) && len(operands(a)) > 0 && operands(a)[0] == dynamicArg {
		return "running a generated script needs approval"
	}
	return ""
}

// dangerRisk is relaxed mode's danger list: commands that are destructive,
// irreversible, reach outside the project, or change shared or remote
// state. Everything else runs without asking.
func (c *Checker) dangerRisk(a []string) string {
	name := filepath.Base(a[0])
	args := a[1:]
	has := func(flags ...string) bool {
		for _, arg := range args {
			for _, f := range flags {
				if arg == f || strings.HasPrefix(arg, f+"=") {
					return true
				}
			}
		}
		return false
	}
	shortFlag := func(letters string) bool {
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.ContainsAny(arg[1:], letters) {
				return true
			}
		}
		return false
	}
	outside := func(paths []string) bool {
		for _, p := range paths {
			if p == dynamicArg || !c.shellPath(p) {
				return true
			}
		}
		return false
	}
	sub := ""
	if ops := operands(a); len(ops) > 0 {
		sub = ops[0]
	}
	switch name {
	case "rm", "rmdir", "unlink", "shred", "srm", "truncate":
		if name == "rm" && (shortFlag("rRf") || has("--recursive", "--force")) {
			return "recursive or forced delete needs approval"
		}
		if name == "shred" || name == "srm" || name == "truncate" {
			return "destroying file contents needs approval"
		}
		if outside(operands(a)) {
			return "delete outside the project needs approval"
		}
	case "eval":
		return "eval needs approval"
	case "source", ".":
		if outside(operands(a)) {
			return "sourcing a script from outside the project needs approval"
		}
	case "git":
		return gitRisk(args)
	case "ssh", "scp", "sftp", "rsync", "nc", "ncat", "netcat", "socat", "telnet", "ftp", "mosh":
		return "remote access needs approval"
	case "kill", "pkill", "killall":
		return "stopping processes needs approval"
	case "chmod", "chown", "chgrp", "chflags", "xattr":
		if shortFlag("R") || has("--recursive") {
			return "recursive permission change needs approval"
		}
		if ops := operands(a); len(ops) > 1 && outside(ops[1:]) {
			return "permission change outside the project needs approval"
		}
	case "ln", "install", "tee":
		if ops := operands(a); len(ops) > 0 && (name == "tee" && outside(ops) || name != "tee" && outside(ops[len(ops)-1:])) {
			return "writing outside the project needs approval"
		}
	case "dd":
		for _, arg := range args {
			if p, ok := strings.CutPrefix(arg, "of="); ok && outside([]string{p}) {
				return "dd writing outside the project needs approval"
			}
		}
	case "mkfs", "fdisk", "diskutil", "parted", "shutdown", "reboot", "halt", "poweroff",
		"launchctl", "systemctl", "service", "osascript", "crontab", "defaults", "scutil", "networksetup", "pmset", "csrutil", "spctl", "tccutil", "dscl":
		return "system change needs approval"
	case "curl", "wget", "http", "https", "xh":
		if has("-d", "--data", "--data-binary", "--data-raw", "--data-urlencode", "--json", "-F", "--form", "--form-string", "-T", "--upload-file", "--post-data", "--post-file", "--body-data", "--body-file") ||
			(name == "curl" || name == "wget") && requestMethod(args) {
			return "sending data to a server needs approval"
		}
		for i, arg := range args {
			if (arg == "-o" || arg == "--output" || arg == "-O" && name == "wget" || arg == "--output-document") && i+1 < len(args) && outside(args[i+1:i+2]) {
				return "download outside the project needs approval"
			}
		}
	case "npm", "pnpm", "yarn", "bun":
		switch sub {
		case "publish", "unpublish", "deprecate", "dist-tag", "owner", "access", "login", "logout", "adduser", "token", "team":
			return name + " " + sub + " needs approval"
		case "config":
			if len(operands(a)) > 1 && operands(a)[1] != "get" && operands(a)[1] != "list" {
				return name + " config change needs approval"
			}
		case "global":
			return "global install needs approval"
		case "install", "i", "add", "remove", "uninstall", "rm", "link", "update", "upgrade":
			if has("-g", "--global", "--location=global") {
				return "global install needs approval"
			}
		}
	case "cargo":
		switch sub {
		case "publish", "yank", "login", "logout", "owner", "install", "uninstall":
			return "cargo " + sub + " needs approval"
		}
	case "pip", "pip3", "pipx":
		if (sub == "install" || sub == "uninstall") && !inVirtualEnv(a[0]) {
			return "installing packages outside a virtualenv needs approval"
		}
	case "gem":
		if sub == "install" || sub == "uninstall" || sub == "push" || sub == "yank" {
			return "gem " + sub + " needs approval"
		}
	case "brew", "port", "apt", "apt-get", "dnf", "yum", "pacman", "apk", "snap", "flatpak", "mas":
		switch sub {
		case "list", "info", "search", "show", "outdated", "deps", "uses", "leaves", "config", "doctor", "--version", "":
		default:
			return name + " " + sub + " changes the system"
		}
	case "gh":
		return ghRisk(args)
	case "docker", "podman", "nerdctl":
		switch sub {
		case "ps", "images", "logs", "inspect", "version", "info", "build", "history", "stats", "top", "diff", "search", "port":
		case "compose":
			if len(operands(a)) > 1 {
				switch operands(a)[1] {
				case "ps", "logs", "config", "ls", "images", "top", "version", "build":
					return ""
				}
			}
			return "docker compose change needs approval"
		default:
			return name + " " + sub + " needs approval"
		}
	case "kubectl", "helm", "terraform", "tofu", "pulumi", "aws", "gcloud", "az", "flyctl", "fly", "vercel", "netlify", "heroku", "wrangler", "firebase":
		if !cloudRead(name, operands(a)) {
			return name + " " + sub + " may change remote state"
		}
	case "psql", "mysql", "mariadb", "mongosh", "mongo", "redis-cli", "cqlsh", "clickhouse-client":
		return "database client needs approval"
	case "sqlite3":
		if len(operands(a)) == 0 || outside(operands(a)[:1]) {
			return "database outside the project needs approval"
		}
	case "python", "python3", "python2":
		// python -m pip install …
		if len(args) > 2 && args[0] == "-m" && (args[1] == "pip" || args[1] == "pip3") && (args[2] == "install" || args[2] == "uninstall") && !inVirtualEnv(a[0]) {
			return "installing packages outside a virtualenv needs approval"
		}
	}
	return ""
}

func requestMethod(args []string) bool {
	for i, arg := range args {
		m := ""
		switch {
		case (arg == "-X" || arg == "--request" || arg == "--method") && i+1 < len(args):
			m = args[i+1]
		case strings.HasPrefix(arg, "-X") && len(arg) > 2:
			m = arg[2:]
		case strings.HasPrefix(arg, "--request=") || strings.HasPrefix(arg, "--method="):
			m = arg[strings.IndexByte(arg, '=')+1:]
		}
		if m != "" && !strings.EqualFold(m, "GET") && !strings.EqualFold(m, "HEAD") && !strings.EqualFold(m, "OPTIONS") {
			return true
		}
	}
	return false
}

func inVirtualEnv(command string) bool {
	return os.Getenv("VIRTUAL_ENV") != "" || os.Getenv("CONDA_PREFIX") != "" || strings.Contains(command, "venv"+string(os.PathSeparator)) || strings.Contains(command, ".venv")
}

// gitRisk names the git operations that discard work or change a remote.
func gitRisk(args []string) string {
	// Skip global options: -C dir, -c key=value, --git-dir=…
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if args[0] == "-C" || args[0] == "-c" || args[0] == "--git-dir" || args[0] == "--work-tree" || args[0] == "--namespace" {
			args = args[min(2, len(args)):]
			continue
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return ""
	}
	rest := args[1:]
	has := func(flags ...string) bool {
		for _, a := range rest {
			for _, f := range flags {
				if a == f || strings.HasPrefix(a, f+"=") {
					return true
				}
			}
		}
		return false
	}
	switch args[0] {
	case "push", "filter-branch", "filter-repo", "update-ref", "replace", "send-email", "svn", "p4":
		return "git " + args[0] + " needs approval"
	case "reset":
		if has("--hard", "--merge", "--keep") {
			return "git reset " + rest[0] + " discards work"
		}
	case "clean":
		return "git clean deletes untracked files"
	case "checkout":
		if has("--", ".", "-f", "--force", "-p", "--patch") {
			return "git checkout may discard changes"
		}
	case "restore":
		if !has("--staged", "-S") || has("--worktree", "-W") {
			return "git restore discards changes"
		}
	case "switch":
		if has("-f", "--force", "--discard-changes", "-C", "--force-create") {
			return "forced git switch discards changes"
		}
	case "rebase", "cherry-pick", "revert", "am":
		if has("--abort", "--quit", "--continue", "--skip") && args[0] != "rebase" {
			return ""
		}
		return "git " + args[0] + " rewrites history"
	case "branch":
		if has("-D", "-d", "--delete", "-M", "-C", "-f", "--force") {
			return "git branch deletion or overwrite needs approval"
		}
	case "tag":
		if has("-d", "--delete", "-f", "--force") {
			return "git tag deletion or overwrite needs approval"
		}
	case "stash":
		if len(rest) > 0 && (rest[0] == "drop" || rest[0] == "clear") {
			return "git stash " + rest[0] + " discards work"
		}
	case "reflog":
		if len(rest) > 0 && (rest[0] == "expire" || rest[0] == "delete") {
			return "git reflog " + rest[0] + " discards history"
		}
	case "gc", "prune":
		if has("--prune", "--aggressive") || args[0] == "prune" {
			return "git " + args[0] + " discards unreachable objects"
		}
	case "remote":
		if len(rest) > 0 && rest[0] != "-v" && rest[0] != "show" && rest[0] != "get-url" {
			return "git remote change needs approval"
		}
	case "config":
		if has("--global", "--system") && !has("--get", "--get-all", "--list", "-l") {
			return "global git config change needs approval"
		}
	case "worktree":
		if len(rest) > 0 && rest[0] == "remove" && has("-f", "--force") {
			return "forced worktree removal discards work"
		}
	case "submodule":
		if len(rest) > 0 && rest[0] == "deinit" {
			return "git submodule deinit discards work"
		}
	}
	return ""
}

// ghRisk allows gh's read commands and asks about the rest, which change
// GitHub state on the user's behalf.
func ghRisk(args []string) string {
	ops := operands(append([]string{"gh"}, args...))
	if len(ops) == 0 {
		return ""
	}
	if ops[0] == "api" {
		for i, a := range args {
			if a == "-f" || a == "-F" || a == "--field" || a == "--raw-field" || a == "--input" || strings.HasPrefix(a, "--field=") || strings.HasPrefix(a, "--raw-field=") || strings.HasPrefix(a, "--input=") {
				return "gh api write needs approval"
			}
			if (a == "-X" || a == "--method") && i+1 < len(args) && !strings.EqualFold(args[i+1], "GET") {
				return "gh api write needs approval"
			}
			if strings.HasPrefix(a, "--method=") && !strings.EqualFold(strings.TrimPrefix(a, "--method="), "GET") {
				return "gh api write needs approval"
			}
		}
		return ""
	}
	if ops[0] == "search" || ops[0] == "status" || ops[0] == "browse" || ops[0] == "help" || ops[0] == "version" {
		return ""
	}
	if len(ops) > 1 {
		switch ops[1] {
		case "view", "list", "status", "diff", "checks", "watch", "download":
			return ""
		}
		return "gh " + ops[0] + " " + ops[1] + " changes GitHub state"
	}
	return "gh " + ops[0] + " needs approval"
}

// cloudRead reports whether a cloud or cluster CLI call only reads.
func cloudRead(name string, ops []string) bool {
	if len(ops) == 0 {
		return true
	}
	readVerbs := map[string]bool{"get": true, "describe": true, "logs": true, "explain": true, "version": true, "top": true, "api-resources": true, "api-versions": true,
		"list": true, "ls": true, "show": true, "status": true, "plan": true, "validate": true, "fmt": true, "output": true, "preview": true, "whoami": true, "info": true, "history": true, "diff": true, "template": true, "lint": true}
	if name == "kubectl" || name == "helm" {
		if ops[0] == "config" {
			return len(ops) > 1 && (ops[1] == "view" || ops[1] == "get-contexts" || ops[1] == "current-context")
		}
		return readVerbs[ops[0]]
	}
	for _, op := range ops {
		if readVerbs[op] || strings.HasPrefix(op, "describe") || strings.HasPrefix(op, "list") || strings.HasPrefix(op, "get") {
			return true
		}
	}
	return false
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
