// Package sandbox limits what the model's bash commands can do to the machine. Both parts are opt-in, because the
// default design gives the model your full user permissions:
//
//   - Env decides which environment variables a command inherits, so API keys exported in your shell are not handed
//     to every command.
//   - Settings runs commands under macOS Seatbelt (sandbox-exec): writes only where the work happens, no reading
//     of credential folders, optionally no network, and no talking to local agents such as ssh-agent.
//
// It is a guard against mistakes and prompt injection, not a security boundary against a determined attacker: the
// kernel lets a process read the environment its parent started with, and Seatbelt is deprecated by Apple. For code
// you do not trust, use a VM.
package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"larik/internal/larikdir"
)

// Settings is the "sandbox" key of config.json.
type Settings struct {
	Mode         string   `json:"mode"`          // off (default) | project
	Network      string   `json:"network"`       // all (default) | local | none
	Write        []string `json:"write"`         // more places commands may write (absolute, or ~/...)
	DenyRead     []string `json:"deny_read"`     // more places commands may not read
	AllowRead    []string `json:"allow_read"`    // places the built-in list would deny, such as "~/.ssh" for git over ssh
	AllowSockets []string `json:"allow_sockets"` // unix sockets commands may connect to; all others are refused
	// AllowAgents lets agents that run their own tools (agy, Claude Code) be used while these limits are on. The limits
	// cannot confine them; they stay on for model providers. Without it, picking an agent is refused.
	AllowAgents bool `json:"allow_agents"`
}

// Env is the "bash_env" key of config.json.
type Env struct {
	Mode  string   `json:"mode"`  // inherit (default) | filter | clean
	Allow []string `json:"allow"` // names (globs) always passed; in clean mode, passed in addition to the basics
	Deny  []string `json:"deny"`  // names (globs) never passed, in filter mode in addition to the secret-looking ones
}

// Confinement applies both settings to commands.
type Confinement struct {
	s       Settings
	e       Env
	larik   string // the state folder (~/.config/larik)
	home    string
	environ []string
}

// New validates the settings. It fails rather than quietly running commands unconfined: a person who asked for a
// sandbox must never get none.
func New(s Settings, e Env, larikHome string) (*Confinement, error) {
	switch s.Mode {
	case "", "off", "project":
	default:
		return nil, fmt.Errorf(`sandbox.mode %q: use "off" or "project" (or "on")`, s.Mode)
	}
	switch s.Network {
	case "", "all", "local", "none":
	default:
		return nil, fmt.Errorf(`sandbox.network %q: use "all", "local" or "none"`, s.Network)
	}
	switch e.Mode {
	case "", "inherit", "filter", "clean":
	default:
		return nil, fmt.Errorf(`bash_env.mode %q: use "inherit", "filter" or "clean"`, e.Mode)
	}
	h, _ := os.UserHomeDir()
	c := &Confinement{s: s, e: e, larik: larikHome, home: h, environ: os.Environ()}
	if c.Sandboxed() {
		if runtime.GOOS != "darwin" {
			return nil, fmt.Errorf("sandbox.mode %q works on macOS only; turn it off, or run larik in a container or VM", s.Mode)
		}
		if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil {
			return nil, fmt.Errorf("sandbox.mode %q needs /usr/bin/sandbox-exec, which is missing", s.Mode)
		}
		for _, p := range append(append(append([]string(nil), s.Write...), s.DenyRead...), s.AllowRead...) {
			if _, err := c.path(p); err != nil {
				return nil, err
			}
		}
	}
	return c, nil
}

// Sandboxed reports whether commands run under Seatbelt.
func (c *Confinement) Sandboxed() bool { return c != nil && c.s.Mode == "project" }

// Filtered reports whether the environment is changed.
func (c *Confinement) Filtered() bool {
	return c != nil && (c.e.Mode == "filter" || c.e.Mode == "clean")
}

// Active reports whether either part is on.
func (c *Confinement) Active() bool { return c.Sandboxed() || c.Filtered() }

// Command builds the command that runs cmd for the model. The caller sets Dir, output and the process group.
func (c *Confinement) Command(cmd, workdir, sessionDir string) *exec.Cmd {
	var x *exec.Cmd
	if c.Sandboxed() {
		x = exec.Command("/usr/bin/sandbox-exec", "-p", c.profile(workdir, sessionDir), "bash", "-lc", cmd)
	} else {
		x = exec.Command("bash", "-lc", cmd)
	}
	if c != nil {
		x.Env = c.Environ()
	}
	return x
}

// Describe is a short line for the person: what is on.
func (c *Confinement) Describe() string {
	if !c.Active() {
		return ""
	}
	var parts []string
	if c.Sandboxed() {
		n := c.s.Network
		if n == "" {
			n = "all"
		}
		parts = append(parts, "sandbox: writes limited to the project, credential folders unreadable, network "+n)
	}
	if c.Filtered() {
		parts = append(parts, "environment: "+c.e.Mode)
	}
	return strings.Join(parts, " · ")
}

// Note tells the model, in plain words, the limits it will meet, so an "Operation not permitted" is understood.
func (c *Confinement) Note() string {
	if !c.Sandboxed() {
		return ""
	}
	net := map[string]string{"": "Network access is open.", "all": "Network access is open.",
		"local": "Only connections to this machine work; the internet is unreachable.",
		"none":  "There is no network access."}[c.s.Network]
	return "<sandbox>\nYour commands run in a macOS sandbox. They can write only in the working folder, this session's " +
		"folder, temporary folders and tool caches; elsewhere a write fails with \"Operation not permitted\". " +
		"Credential folders (~/.ssh, ~/.aws, ...) cannot be read, and local agents such as ssh-agent cannot be " +
		"reached. " + net + " If a command is refused for these reasons, tell the person instead of looking for a way around it.\n</sandbox>"
}

// path expands ~/ and requires an absolute path; symlinks are resolved because Seatbelt matches real paths.
func (c *Confinement) path(p string) (string, error) {
	if strings.ContainsAny(p, "\n\r\x00") {
		return "", fmt.Errorf("sandbox path %q has a control character", p)
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = filepath.Join(c.home, strings.TrimPrefix(p, "~"))
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("sandbox path %q must be absolute or start with ~/", p)
	}
	return real(p), nil
}

// real resolves symlinks in the part of p that exists (a cache folder may not exist yet).
func real(p string) string {
	p = filepath.Clean(p)
	for q, rest := p, ""; ; {
		if r, err := filepath.EvalSymlinks(q); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(q)
		if parent == q {
			return p
		}
		rest, q = filepath.Join(filepath.Base(q), rest), parent
	}
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func subpaths(ps []string) string {
	var b strings.Builder
	for _, p := range ps {
		b.WriteString(" (subpath " + quote(p) + ")")
	}
	return b.String()
}

// writable is where commands may write.
func (c *Confinement) writable(workdir, sessionDir string) []string {
	ps := []string{real(workdir), real(sessionDir), real(filepath.Join(c.larik, "mcp-out")),
		real(os.TempDir()), "/private/tmp", "/private/var/folders"}
	return dedupe(append(ps, c.extraWritable()...))
}

// extraWritable is what commands may write beyond their working, session and temporary folders: the package and
// build caches ordinary tools use, and the configured sandbox.write exceptions.
func (c *Confinement) extraWritable() []string {
	h := c.home
	ps := []string{real(filepath.Join(h, "Library/Caches")), real(filepath.Join(h, ".cache")), real(filepath.Join(h, ".npm")),
		real(filepath.Join(h, "go/pkg")), real(filepath.Join(h, ".cargo/registry")), real(filepath.Join(h, ".cargo/git"))}
	for _, p := range c.s.Write {
		if r, err := c.path(p); err == nil {
			ps = append(ps, r)
		}
	}
	return dedupe(ps)
}

// AgentPolicy is this sandbox's policy, for an agent that confines its own commands with a sandbox of its own
// (Claude Code). Paths are absolute with symlinks resolved.
type AgentPolicy struct {
	Write     []string // beyond the agent's working folder and temporary space: tool caches, sandbox.write
	AllowRead []string // sandbox.allow_read: exceptions to the agent's own credential hiding as well as this one's
	DenyRead  []string // credentials, keychains, browser profiles, shell history, sandbox.deny_read
	Sockets   []string // sandbox.allow_sockets
	Network   string   // all | local | none
}

// AgentPolicy reports the policy an agent's own sandbox should follow to match this one.
func (c *Confinement) AgentPolicy() AgentPolicy {
	p := AgentPolicy{Write: c.extraWritable(), DenyRead: c.unreadable(), Network: c.s.Network}
	if p.Network == "" {
		p.Network = "all"
	}
	for _, a := range c.s.AllowRead {
		if r, err := c.path(a); err == nil {
			p.AllowRead = append(p.AllowRead, r)
		}
	}
	for _, s := range c.s.AllowSockets {
		if r, err := c.path(s); err == nil {
			p.Sockets = append(p.Sockets, r)
		}
	}
	return p
}

// browserData is where browsers built into apps keep their cookies and site data, Larik Desktop's among them: on
// macOS WebKit's folders of every app (Desktop's under dev.larik.desktop.panes), on Linux the sessions of Desktop's
// browser panes, and the Chromium profile the classic Desktop left behind.
func browserData(home string) []string {
	ps := []string{real(filepath.Join(home, "Library/WebKit")), real(filepath.Join(home, "Library/HTTPStorages")),
		real(filepath.Join(larikdir.Data(), "browser-profile")), real(filepath.Join(larikdir.Config(), "Sessions"))}
	if cache, err := os.UserCacheDir(); err == nil {
		ps = append(ps, real(filepath.Join(cache, "larik", "Sessions")))
	}
	return ps
}

// unreadable is what commands may not read: credentials, keychains, browser profiles, shell history.
func (c *Confinement) unreadable() []string {
	h := c.home
	def := []string{".ssh", ".aws", ".gnupg", ".config/gh", ".config/gcloud", ".azure", ".kube", ".netrc",
		".docker/config.json", ".zsh_history", ".bash_history", "Library/Keychains", "Library/Cookies", "Library/Safari",
		"Library/Application Support/Google/Chrome", "Library/Application Support/Firefox",
		"Library/Application Support/BraveSoftware"}
	var ps []string
	for _, d := range def {
		ps = append(ps, real(filepath.Join(h, d)))
	}
	ps = append(ps, real(filepath.Join(c.larik, "auth.json")), real(filepath.Join(c.larik, "auth.lock")))
	ps = append(ps, browserData(h)...)
	allowed := map[string]bool{}
	for _, a := range c.s.AllowRead {
		if r, err := c.path(a); err == nil {
			allowed[r] = true
		}
	}
	var out []string
	for _, p := range ps {
		if !allowed[p] {
			out = append(out, p)
		}
	}
	for _, p := range c.s.DenyRead {
		if r, err := c.path(p); err == nil {
			out = append(out, r)
		}
	}
	return dedupe(out)
}

func dedupe(in []string) []string {
	seen, out := map[string]bool{}, []string(nil)
	for _, p := range in {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// profile is the Seatbelt profile: everything allowed except what is listed, so ordinary tools keep working.
func (c *Confinement) profile(workdir, sessionDir string) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write*" + subpaths(c.writable(workdir, sessionDir)) +
		` (literal "/dev/null") (literal "/dev/tty") (literal "/dev/dtracehelper")` +
		` (regex #"^/dev/(ttys[0-9]+|fd/[0-9]+)$"))` + "\n")
	if un := c.unreadable(); len(un) > 0 {
		b.WriteString("(deny file-read*" + subpaths(un) + ")\n")
	}
	// Unix sockets reach local agents: ssh-agent holds your keys, the Docker socket is close to root. DNS and logging
	// need theirs. These rules come before the network ones: Seatbelt lets a later "remote unix-socket" deny swallow
	// an earlier allow for localhost.
	b.WriteString("(deny network-outbound (remote unix-socket))\n")
	socks := []string{"/private/var/run/mDNSResponder", "/private/var/run/syslog"}
	for _, s := range c.s.AllowSockets {
		if r, err := c.path(s); err == nil {
			socks = append(socks, r)
		}
	}
	for _, s := range socks {
		b.WriteString("(allow network-outbound (remote unix-socket (path-literal " + quote(s) + ")))\n")
	}
	switch c.s.Network {
	case "none":
		b.WriteString("(deny network*)\n")
	case "local":
		b.WriteString("(deny network-outbound (remote ip))\n(allow network-outbound (remote ip \"localhost:*\"))\n")
	}
	b.WriteString(`(deny mach-lookup (global-name "com.apple.coreservices.appleevents"))` + "\n") // AppleScript driving Finder
	return b.String()
}

// ---- environment ------------------------------------------------------------------------------------------ //

// basics are passed in clean mode: what ordinary tools need and nothing that looks like a credential.
var basics = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_*", "TERM", "COLORTERM", "NO_COLOR", "TMPDIR",
	"TZ", "EDITOR", "VISUAL", "PAGER", "XDG_*", "__CF_USER_TEXT_ENCODING", "LARIK_HOME",
	"GOPATH", "GOROOT", "GOBIN", "GOCACHE", "GOFLAGS", "CARGO_HOME", "RUSTUP_HOME", "NVM_DIR", "PYENV_ROOT", "VIRTUAL_ENV",
	"JAVA_HOME", "HOMEBREW_PREFIX", "HOMEBREW_CELLAR", "HOMEBREW_REPOSITORY", "http_proxy", "https_proxy", "no_proxy",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"}

// secretLike names look like credentials. SSH_AUTH_SOCK is here because it hands out keys without revealing them.
var secretLike = []string{"*KEY*", "*TOKEN*", "*SECRET*", "*PASSWORD*", "*PASSWD*", "*CREDENTIAL*", "*AUTH*", "AWS_*",
	"ANTHROPIC_*", "OPENAI_*", "GITHUB_*", "GH_*", "NPM_CONFIG_*"}

func match(patterns []string, name string) bool {
	n := strings.ToUpper(name)
	for _, p := range patterns {
		if ok, _ := filepath.Match(strings.ToUpper(p), n); ok {
			return true
		}
	}
	return false
}

// Environ is the environment commands get; nil means they inherit the process's own.
func (c *Confinement) Environ() []string { return c.EnvironFor(nil) }

// EnvironFor is Environ for a program that needs some credentials of its own (an agent's sign-in): the names in
// extra are passed on top, unless the person denied them. nil means the program inherits the process's own.
func (c *Confinement) EnvironFor(extra []string) []string {
	if !c.Filtered() {
		return nil
	}
	out := []string{} // empty, not nil: nil would mean "inherit everything"
	for _, kv := range c.environ {
		name, _, _ := strings.Cut(kv, "=")
		var ok bool
		needed := match(extra, name) && !match(c.e.Deny, name)
		if c.e.Mode == "clean" {
			ok = (match(basics, name) || match(c.e.Allow, name) || needed) && !match(c.e.Deny, name)
		} else { // filter: everything except what looks secret, unless the person allowed it
			ok = needed || match(c.e.Allow, name) || !(match(secretLike, name) || match(c.e.Deny, name))
		}
		if ok {
			out = append(out, kv)
		}
	}
	return out
}

// VisibleSecrets names the secret-looking variables of the running process. A command can still read them from the
// process table, even when the environment it was given is clean, because the kernel exposes a process's starting
// environment to its owner. Keys kept in auth.json (`larik login key`) are protected by the sandbox instead.
func (c *Confinement) VisibleSecrets() []string {
	var names []string
	for _, kv := range os.Environ() {
		name, v, _ := strings.Cut(kv, "=")
		if v != "" && match(secretLike, name) && !match([]string{"SSH_AUTH_SOCK"}, name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}
