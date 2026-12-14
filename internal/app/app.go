// Package app wires configuration, tools and services into agents. The
// process-wide parts (MCP connections, language servers, skills)
// are built once by Setup; each session gets its own Agent from Open.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"larik/internal/agent"
	"larik/internal/audio"
	"larik/internal/checkpoint"
	"larik/internal/config"
	"larik/internal/hooks"
	"larik/internal/llm"
	"larik/internal/lsp"
	"larik/internal/mcp"
	"larik/internal/memory"
	"larik/internal/permission"
	"larik/internal/providers"
	"larik/internal/session"
	"larik/internal/skills"
	"larik/internal/subagent"
	"larik/internal/telemetry"
	"larik/internal/tools"
	"larik/internal/trace"
	"larik/internal/web"
)

const (
	catwalkCacheName = "catwalk.json"
	catwalkCacheTTL  = 7 * 24 * time.Hour
)

// LoadCatwalkCache adds previously fetched public metadata before users choose
// a model or provider. Configured model entries already in the catalog win.
func LoadCatwalkCache(dataDir string) {
	entries, err := readCatwalkCache(filepath.Join(dataDir, catwalkCacheName))
	if err != nil {
		return // built-in providers and models remain available offline
	}
	providers.SetCatwalkProviders(entries)
	for id, info := range llm.CatalogEntries(entries) {
		llm.AddCatalogEntry(id, info)
	}
}

// RefreshCatwalkCache fetches metadata in the background for the next launch.
// It never updates the process-wide catalog mid-session, so model metadata
// stays stable for the running session.
func RefreshCatwalkCache(dataDir string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = refreshCatwalkCache(ctx, filepath.Join(dataDir, catwalkCacheName), llm.CatwalkURL, nil)
	}()
}

func readCatwalkCache(path string) ([]llm.CatwalkProvider, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() <= 0 || info.Size() > 16<<20 || time.Since(info.ModTime()) > catwalkCacheTTL {
		return nil, errors.New("invalid Catwalk cache file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var entries []llm.CatwalkProvider
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	if len(entries) == 0 || len(entries) > 10_000 {
		return nil, errors.New("invalid Catwalk cache entries")
	}
	models := 0
	for i := range entries {
		entries[i].ID = strings.TrimSpace(entries[i].ID)
		for j := range entries[i].Models {
			m := &entries[i].Models[j]
			m.ID = strings.TrimSpace(m.ID)
			models++
			if len(m.ID) > 256 || m.ContextWindow < 0 || m.MaxOutput < 0 || m.InputPrice < 0 || m.OutputPrice < 0 || m.CacheRead < 0 || m.CacheWrite < 0 {
				return nil, fmt.Errorf("invalid Catwalk model metadata")
			}
		}
	}
	if models > 100_000 {
		return nil, errors.New("too many Catwalk models")
	}
	return entries, nil
}

func refreshCatwalkCache(ctx context.Context, path, url string, client *http.Client) error {
	entries, err := llm.FetchCatwalk(ctx, client, url)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("empty Catwalk catalog")
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if len(data) > 16<<20 {
		return errors.New("Catwalk cache exceeds size limit")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".catwalk-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// App holds everything shared by the sessions of one project directory.
type App struct {
	Cfg         *config.Config
	Cwd         string
	RepoRoot    string
	ProjectRoot string
	SessionDir  string
	Version     string

	Skills    *skills.Set
	AgentDefs *subagent.Set
	MCP       *mcp.Manager
	LSP       *lsp.Manager
	// SecretPaths and SecretEnv are Larik credential locations retained for
	// per-session tool environment policy.
	SecretPaths []string
	SecretEnv   []string
	// Memory is the notes kept across sessions; nil when switched off.
	Memory *memory.Store
	// Audio is the optional local STT/TTS service used by interactive front ends.
	Audio audio.Service

	// Debug traces every session opened (debug setting, --debug or
	// LARIK_DEBUG); /debug turns it on or off for one session.
	Debug bool

	// Resolve turns a provider/model spec into a provider; tests replace it.
	Resolve func(cfg *config.Config, spec string) (providers.Resolved, error)

	// Warnings for front ends to surface.
	SearchNote string
	// TelemetryNote says why trace export is off although it was asked for.
	TelemetryNote string

	// Telemetry exports traces to an OpenTelemetry collector; nil unless
	// configured (see config.Telemetry).
	Telemetry *telemetry.Exporter

	toolGroups map[string][]tools.Tool
	closeOnce  sync.Once

	// bridge serves `larik mcp` to the sessions' bash commands; started
	// on first use by a session with the MCP add-on.
	bridgeOnce sync.Once
	bridge     *mcp.Bridge
}

// Setup loads config for cwd and starts the shared services. Call Close
// when done.
func Setup(cwd, version string) (*App, error) {
	cfg, err := config.Load(cwd)
	if err != nil {
		return nil, err
	}
	gitRoot := agent.GitRoot(cwd)
	projectRoot := gitRoot
	if projectRoot == "" {
		projectRoot = cwd
	}
	LoadCatwalkCache(cfg.DataDir)
	a := &App{Cfg: cfg, Cwd: cwd, RepoRoot: gitRoot, ProjectRoot: projectRoot, SessionDir: session.Dir(cfg.DataDir, cwd), Version: version, Resolve: providers.Resolve, Debug: cfg.DebugOn()}
	a.SecretEnv, a.SecretPaths = secretEnv(cfg), secretPaths(cfg)
	// The Claude CLI bridge keeps its private MCP configuration here.
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "runtime"), 0o700); err != nil {
		return nil, fmt.Errorf("create private runtime directory: %w", err)
	}

	home, _ := os.UserHomeDir()
	if keep := cfg.CheckpointRetention(); keep > 0 {
		_ = checkpoint.Prune(filepath.Join(cfg.DataDir, "checkpoints"), keep)
	}
	if keep := cfg.DebugRetention(); keep > 0 {
		_ = trace.Prune(filepath.Join(cfg.DataDir, "sessions"), keep)
	}
	a.Telemetry, a.TelemetryNote = startTelemetry(cfg, version)
	a.Skills = skills.Discover(skills.Roots(home, cfg.ConfigDir, cwd, gitRoot))
	a.Skills.Hide(cfg.Skills.Hide)
	a.Skills.HideProject(!cfg.InstructionsTrusted())
	a.toolGroups = map[string][]tools.Tool{
		tools.AddonNotebook: {tools.NotebookEdit{}},
	}
	if !cfg.Web.FetchDisabled {
		a.toolGroups[tools.AddonWeb] = append(a.toolGroups[tools.AddonWeb], web.FetchTool{F: web.NewFetcher()})
	}
	searcher, searchErr := web.NewSearcher(cfg.Web.Search)
	if searcher != nil {
		a.toolGroups[tools.AddonWeb] = append(a.toolGroups[tools.AddonWeb], web.SearchTool{S: searcher})
	}
	if searchErr != nil {
		a.SearchNote = searchErr.Error()
	}
	if cfg.MemoryOn() {
		a.Memory = memory.New(memory.Dir(cfg.DataDir, projectRoot), memory.UserDir(cfg.DataDir))
		a.toolGroups[tools.AddonMemory] = []tools.Tool{memory.Tool{S: a.Memory}}
	}
	if cfg.Audio.Enabled {
		a.Audio = audio.New(cfg.Audio)
	}

	a.LSP = lsp.NewManager(cfg.LSP, cwd, gitRoot, filepath.Join(cfg.DataDir, "logs"))
	if a.LSP.Enabled() {
		a.toolGroups[tools.AddonLSP] = []tools.Tool{lsp.Tool{M: a.LSP}, lsp.ApplyTool{M: a.LSP}}
	}

	a.AgentDefs = subagent.Discover(subagent.Dirs(home, cfg.ConfigDir, cwd, gitRoot))

	// MCP servers connect in the background for user commands and sessions
	// that opt in to their tools.
	a.MCP = mcp.NewManager(cfg, version)
	a.MCP.Base = nil // extensions must not reintroduce the retired built-in suite
	return a, nil
}

// systemPrompt reads instructions once per fresh context.
func (a *App) systemPrompt(addons tools.Addons) string {
	a.Skills.Reload()
	system := agent.BuildPrompt(a.Cwd, a.RepoRoot, a.Cfg.ConfigDir, a.Cfg.InstructionsTrusted())
	if addons.Has(tools.AddonSkills) {
		if idx := a.Skills.Index(); idx != "" {
			system += "\n\n" + idx
		}
	}
	if addons.Has(tools.AddonMCP) {
		if line := mcpPromptLine(a.Cfg); line != "" {
			system += "\n\n" + line
		}
	}
	// Read at each fresh context, like the instruction files: notes saved
	// during a session join the prompt at the next one.
	if addons.Has(tools.AddonMemory) {
		if mem := a.Memory.Prompt(); mem != "" {
			system += "\n\n" + mem
		}
	}
	return system + "\n\n" + agent.DateSection()
}

// childContext is what subagent prompts share with the main agent's; the
// task tool adds the skills index for agents that may load skills.
func (a *App) childContext() string {
	return agent.SafetySection + "\n\n" + agent.ContextSections(a.Cwd, a.Cfg.ConfigDir, a.Cfg.InstructionsTrusted()) + "\n\n" + agent.DateSection()
}

// minimalChildContext is childContext without the user's global
// instructions or the skills index, for roles with `context: "minimal"`.
func (a *App) minimalChildContext() string {
	return agent.SafetySection + "\n\n" + agent.MinimalContextSections(a.Cwd, a.Cfg.InstructionsTrusted()) + "\n\n" + agent.DateSection()
}

// loadTools snapshots the selected add-ons for a fresh context.
func (a *App) loadTools(ctx context.Context, addons tools.Addons, notify func(string)) *tools.Registry {
	reg := agent.CoreTools(addons)
	var deferred []tools.Tool
	for _, group := range addons {
		if group == tools.AddonSubagents {
			continue
		}
		deferred = append(deferred, a.toolGroups[group]...)
	}
	if addons.Has(tools.AddonSkills) && a.Skills.Index() != "" {
		deferred = append(deferred, skills.Tool{Set: a.Skills})
	}
	if addons.Has(tools.AddonMCP) {
		// MCP servers are reached from bash (`larik mcp`), not as tools:
		// start them now so the first call finds them connected.
		a.MCP.Start()
	}
	return reg.Defer(deferred...)
}

// TrustProjectOnce trusts the project's instruction files and skills for
// this process only (--trust-project). Call it before Open.
func (a *App) TrustProjectOnce() {
	a.Cfg.TrustProjectOnce = true
	a.Skills.HideProject(false)
}

// UntrustedContent names what an untrusted, undecided folder keeps from
// the model; empty once the user trusted or declined it.
func (a *App) UntrustedContent() []string {
	if a.Cfg.InstructionsTrusted() || a.Cfg.InstructionTrustDecided() {
		return nil
	}
	return a.ProjectContent()
}

// ProjectContent names the project's instruction files and model-usable
// project skills: what trusting the folder gives the model.
func (a *App) ProjectContent() []string {
	var out []string
	for _, f := range agent.ProjectInstructionFiles(a.Cwd, a.RepoRoot) {
		if rel, err := filepath.Rel(a.Cwd, f); err == nil && !strings.HasPrefix(rel, "..") {
			f = rel
		}
		out = append(out, f)
	}
	if n := len(a.Skills.HiddenProjectSkills()); n > 0 {
		out = append(out, fmt.Sprintf("%d project skill(s)", n))
	}
	return out
}

// mcpPromptLine tells the model which MCP servers it can reach from bash.
func mcpPromptLine(cfg *config.Config) string {
	var names []string
	for name, s := range cfg.MCPServers {
		if !s.Disabled {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return "MCP servers: " + strings.Join(names, ", ") + ". Reach them from bash: `larik mcp list [SERVER]`, `larik mcp describe SERVER TOOL`, `larik mcp call SERVER TOOL 'JSON'`, `larik mcp resources`, `larik mcp read SERVER URI`."
}

// mcpBridge starts the bridge once and returns the environment bash
// commands need to reach it. When it can't start (no Unix sockets),
// `larik mcp` falls back to connecting the servers itself.
func (a *App) mcpBridge() []string {
	a.bridgeOnce.Do(func() {
		if b, err := a.MCP.ServeBridge(); err == nil {
			a.bridge = b
		}
	})
	return a.bridge.Env()
}

// Close shuts down the shared services. It is safe to call more than once.
func (a *App) Close() {
	if a == nil {
		return
	}
	a.closeOnce.Do(func() {
		a.bridge.Close()
		a.MCP.Close()
		a.LSP.Close()
		a.Telemetry.Close()
	})
}

// Options select the session and runtime settings for Open. Empty fields
// fall back to the resumed session, then to config.
type Options struct {
	Model      string // provider/model
	Effort     string
	Mode       string
	ToolAddons tools.Addons
	ResumeID   string // session id or unique prefix
	Continue   bool   // resume the most recent session
	// Fork branches the resumed session into a new one instead of
	// appending to it, keeping the first *ForkAt messages (all if nil).
	Fork   bool
	ForkAt *int
	// Unattended marks a session nobody watches (print mode, the server):
	// the agent stops if it loops instead of waiting for someone to notice.
	Unattended bool
}

// Session is an opened agent plus what it owns.
type Session struct {
	ID         string
	Path       string
	ForkOf     string // parent session id, for branches
	Agent      *agent.Agent
	Hooks      *hooks.Runner
	History    []llm.Message // prior messages for display when resumed
	ToolAddons tools.Addons
	// TraceErr is why debug recording couldn't start, when App.Debug is on.
	TraceErr error
	sess     *session.Session
	trace    *trace.Recorder
}

// StartTrace turns on debug recording for the session, continuing its
// trace if it has one.
func (s *Session) StartTrace() (*trace.Recorder, error) {
	if s.trace != nil {
		return s.trace, nil
	}
	rec, err := trace.Open(session.TraceDir(s.Path))
	if err != nil {
		return nil, err
	}
	s.trace = rec
	s.Agent.SetTrace(rec.Tracer())
	return rec, nil
}

// StopTrace turns debug recording off.
func (s *Session) StopTrace() {
	if s.trace == nil {
		return
	}
	s.Agent.SetTrace(nil)
	s.trace.Close()
	s.trace = nil
}

// Trace is the session's recorder while debug recording is on, else nil.
func (s *Session) Trace() *trace.Recorder { return s.trace }

// Close stops background work, fires SessionEnd with reason and closes
// the session file.
func (s *Session) Close(reason string) {
	s.Agent.StopAllBackground()
	s.Agent.End(reason)
	s.StopTrace()
	s.sess.Close()
}

// Open creates or resumes a session and builds its agent.
func (a *App) Open(o Options) (*Session, error) {
	requested, err := tools.ParseAddons(o.ToolAddons)
	if err != nil {
		return nil, err
	}
	addons := requested
	var (
		sess  *session.Session
		state *session.State
	)
	resumeID := o.ResumeID
	if o.Fork && o.ResumeID == "" && !o.Continue {
		return nil, errors.New("fork needs a session to branch from")
	}
	if o.Continue {
		infos, err := session.List(a.SessionDir)
		if err != nil {
			return nil, err
		}
		if len(infos) == 0 {
			return nil, errors.New("no previous session in this directory")
		}
		resumeID = infos[0].ID
	}
	modelSpec := o.Model
	if resumeID != "" {
		readAddons := func(meta session.Meta) error {
			saved, err := tools.ParseAddons(meta.ToolAddons)
			if err != nil {
				return err
			}
			addons = saved
			return nil
		}
		path, err := session.Resume(a.SessionDir, resumeID)
		if err != nil {
			return nil, err
		}
		if o.Fork {
			keep := -1
			if o.ForkAt != nil {
				keep = *o.ForkAt
			}
			sess, state, err = session.Fork(a.SessionDir, path, keep, func(meta *session.Meta) error {
				if requested != nil {
					addons = requested
				} else if err := readAddons(*meta); err != nil {
					return err
				}
				meta.ToolAddons = addons
				return nil
			})
		} else {
			sess, state, err = session.Open(path, func(meta session.Meta) error {
				if err := readAddons(meta); err != nil {
					return err
				}
				return addons.CheckResume(requested)
			})
		}
		if err != nil {
			return nil, err
		}
		if modelSpec == "" && state.Meta.Model != "" {
			modelSpec = state.Meta.Provider + "/" + state.Meta.Model
		}
	}
	fail := func(err error) (*Session, error) {
		if sess != nil {
			sess.Close()
			if o.Fork { // a branch nobody will ever use
				_ = os.Remove(sess.Path)
				_ = os.RemoveAll(session.RawDir(sess.Path))
				_ = os.Remove(session.StatePath(sess.Path))
			}
		}
		return nil, err
	}
	resolved, err := a.Resolve(a.Cfg, modelSpec)
	if err != nil {
		return fail(err)
	}
	permMode := a.Cfg.Mode
	if o.Mode != "" {
		permMode = permission.Mode(o.Mode)
	}
	if permMode, err = permission.ParseMode(string(permMode)); err != nil {
		return fail(err)
	}
	eff := a.Cfg.Effort
	if o.Effort != "" {
		if eff, err = ParseEffort(o.Effort); err != nil {
			return fail(err)
		}
	}
	if sess == nil {
		meta := session.Meta{Cwd: a.Cwd, Provider: resolved.Provider.Name(), Model: resolved.Model, ToolAddons: addons}
		if sess, err = session.Create(a.SessionDir, meta); err != nil {
			return nil, err
		}
	}

	hookRunner := hooks.NewRunner(a.Cfg.ActiveHooks(), a.Cwd, sess.ID, sess.Path)
	perms := permission.NewChecker(permMode, a.Cfg.Permissions, a.ProjectRoot)
	perms.SetContextPath(sess.Path + ".context.json")
	perms.SetSecretPaths(a.SecretPaths)
	if err := perms.SetGrantFile(sess.Path + ".grants.json"); err != nil {
		return nil, fmt.Errorf("load session approvals: %w", err)
	}
	cwd := a.Cwd
	secrets := append([]string(nil), a.SecretEnv...)
	passthrough := append([]string(nil), a.Cfg.ShellEnvPassthrough...)
	var bridgeEnv []string
	if addons.Has(tools.AddonMCP) && len(a.Cfg.MCPServers) > 0 {
		bridgeEnv = a.mcpBridge()
	}
	buildSystem := func() string { return a.systemPrompt(addons) }
	registry := agent.CoreTools(addons)
	var loadTools func(context.Context, func(string)) *tools.Registry
	if len(addons) > 0 {
		loadTools = func(ctx context.Context, notify func(string)) *tools.Registry {
			return a.loadTools(ctx, addons, notify)
		}
	}
	var languageServers *lsp.Manager
	if addons.Has(tools.AddonLSP) {
		languageServers = a.LSP
	}
	ag := agent.New(agent.Options{
		RuntimeMeter: true,
		TaskControl: &subagent.Control{ConfigDir: a.Cfg.ConfigDir, Trusted: a.Cfg.InstructionsTrusted, Concurrent: a.Cfg.Tasks.Concurrent, MaxTurns: a.Cfg.Tasks.MaxTurns, Root: a.RepoRoot, WorktreeRoot: filepath.Join(a.Cfg.DataDir, "worktrees"), StatePath: sess.Path + ".tasks.json", Resolve: func(spec string) (llm.Provider, string, error) {
			r, e := a.Resolve(a.Cfg, spec)
			return r.Provider, r.Model, e
		}},
		Provider:    resolved.Provider,
		Runtime:     resolved.Runtime,
		Model:       resolved.Model,
		Effort:      eff,
		System:      buildSystem(),
		BuildSystem: buildSystem,
		Cwd:         cwd,
		MaxTurns:    a.Cfg.MaxTurns,
		Unattended:  o.Unattended,
		Observer:    a.Telemetry.Observer(sess.ID),
		Tools:       registry,

		Perms:       perms,
		Session:     sess,
		Checkpoints: checkpoint.New(filepath.Join(a.Cfg.DataDir, "checkpoints", sess.ID), a.ProjectRoot),
		OnAllowRule: perms.SaveScope,
		LoadTools:   loadTools,
		Hooks:       hookRunner,
		Skills:      a.Skills,
		MCP:         a.MCP,
		LSP:         languageServers,
		SecretPaths: a.SecretPaths,
		SecretEnv:   secrets,
		SanitizeEnv: func(env []string) []string { return append(tools.ScrubEnv(env, secrets, passthrough), bridgeEnv...) },

		SamplingFor:     func(provider, model string) *llm.Sampling { return a.Cfg.SamplingFor(provider, model) },
		NoAutoCompact:   !a.Cfg.AutoCompactOn(),
		TokenSaver:      a.Cfg.TokenSaverOn(),
		ProgressUpdates: a.Cfg.ProgressUpdatesOn(),
		Language:        a.Cfg.Language,
		CompactWith:     a.compactModel,
		Budget: func() (float64, float64) {
			b := a.Cfg.Routing().Budget
			return b.SessionUSD, b.WarnFraction()
		},
		TokenBudget: func() (int64, float64) {
			b := a.Cfg.Routing().Budget
			return b.SessionTokens, b.WarnFraction()
		},
	})
	hookRunner.SetEvaluator(a.hookEvaluator(ag))

	s := &Session{ID: sess.ID, Path: sess.Path, Agent: ag, Hooks: hookRunner, ToolAddons: addons, sess: sess}
	if state != nil {
		ag.Restore(state)
		s.History = state.All
		s.ForkOf = state.Meta.ForkOf
	}
	if a.Debug {
		_, s.TraceErr = s.StartTrace()
	}
	return s, nil
}

// ParseEffort validates a reasoning-effort name ("default" clears it).
func ParseEffort(s string) (llm.Effort, error) {
	switch s {
	case "", "default":
		return llm.EffortDefault, nil
	case "low", "medium", "high", "xhigh", "max":
		return llm.Effort(s), nil
	}
	return "", errors.New("unknown effort " + s + " (low, medium, high, xhigh, max, default)")
}

// roles describes the model roles for the task tool, from the current
// config, so /routing changes apply to the next request.
func (a *App) roles() []subagent.Role {
	var out []subagent.Role
	opts := a.Cfg.Routing().Options
	for _, name := range providers.RoleNames(a.Cfg) {
		if name == providers.RoleCompact {
			continue // not something a subagent runs on
		}
		spec, _ := providers.RoleSpec(a.Cfg, name)
		o := opts[name]
		out = append(out, subagent.Role{Name: name, Spec: spec, Hint: providers.RoleHints[name], Price: providers.PriceNote(spec), Isolation: o.Isolation, MaxTurns: o.MaxTurns, Context: o.Context})
	}
	for _, name := range []string{"opus", "sonnet", "haiku"} {
		if providers.IsLegacyAlias(a.Cfg, name) {
			o := opts[name]
			out = append(out, subagent.Role{Name: name, Legacy: true, Isolation: o.Isolation, MaxTurns: o.MaxTurns, Context: o.Context})
		}
	}
	return out
}

// compactModel is the model for summarizing the conversation: the
// compact role when it is set, else nil for the agent's own model.
func (a *App) compactModel() (llm.Provider, string) {
	spec, _ := providers.RoleSpec(a.Cfg, providers.RoleCompact)
	if spec == "" {
		return nil, ""
	}
	r, err := a.Resolve(a.Cfg, providers.RoleCompact)
	if err != nil {
		return nil, ""
	}
	return r.Provider, r.Model
}

// secretEnv lists the environment variables that hold provider credentials,
// so shell commands don't inherit them.
func secretEnv(cfg *config.Config) []string {
	names := []string{"ANTHROPIC_AUTH_TOKEN"}
	for _, c := range providers.Choices() {
		if c.KeyEnv != "" {
			names = append(names, c.KeyEnv)
		}
	}
	for _, pc := range cfg.Providers {
		if pc.APIKeyEnv != "" {
			names = append(names, pc.APIKeyEnv)
		}
	}
	return names
}

// secretPaths lists Larik's own credential files, which file tools
// could otherwise read.
func secretPaths(cfg *config.Config) []string {
	return []string{
		config.DesktopDatabasePath(),
		filepath.Join(cfg.ConfigDir, "chatgpt-auth.json"),
		filepath.Join(cfg.ConfigDir, "mcp-auth"),
		filepath.Join(cfg.DataDir, "runtime"),
	}
}

// startTelemetry starts the trace exporter when an endpoint is configured,
// in a personal config file or in LARIK_OTLP_ENDPOINT. Credentials come
// from LARIK_OTLP_HEADERS only, so they never sit in a settings file. It returns a note
// instead of an error: a broken collector setting must not stop the agent.
func startTelemetry(cfg *config.Config, version string) (*telemetry.Exporter, string) {
	endpoint := cfg.Telemetry.OTLPEndpoint
	if v := os.Getenv("LARIK_OTLP_ENDPOINT"); v != "" {
		endpoint = v
	}
	if endpoint == "" {
		return nil, ""
	}
	x, err := telemetry.New(telemetry.Config{
		Endpoint: endpoint, Headers: telemetry.ParseHeaders(os.Getenv("LARIK_OTLP_HEADERS")), Version: version,
		LogPath: filepath.Join(cfg.DataDir, "logs", "telemetry.log"),
	})
	if err != nil {
		return nil, "trace export is off: " + err.Error()
	}
	_ = os.MkdirAll(filepath.Join(cfg.DataDir, "logs"), 0o700)
	return x, ""
}
