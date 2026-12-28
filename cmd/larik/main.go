// Command larik is a terminal coding agent, a Go port of microsoft/FreeHand (one bash tool, a tiny prompt, a
// model-editable context), and Larik Desktop (larik desktop).
package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"larik/internal/agent"
	"larik/internal/agentsmd"
	"larik/internal/auth"
	"larik/internal/catalog"
	"larik/internal/config"
	"larik/internal/mcp"
	"larik/internal/provider"
	"larik/internal/sandbox"
	"larik/internal/session"
	"larik/internal/setup"
	"larik/internal/skills"
	"larik/internal/snapshots"
	"larik/internal/telemetry"
	"larik/internal/termproto"
	"larik/internal/trace"
	"larik/internal/tui"
)

//go:embed prompt.md
var promptTmpl string

func main() {
	if len(os.Args) > 1 && os.Args[1] == "desktop" { // Desktop parses its own flags
		if err := runDesktop(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "larik:", err)
			os.Exit(1)
		}
		return
	}
	provFlag := flag.String("provider", "", "provider id: a catalog provider, or the agents agy and claude-code (see 'larik providers')")
	modeFlag := flag.String("mode", "", "startup mode: plan (read-only) or build (default)")
	modelFlag := flag.String("model", "", "model id")
	prompt := flag.String("p", "", "run headless: activity on stderr, final reply on stdout")
	initialPrompt := flag.String("prompt", "", "open the TUI and send this as the first message")
	cont := flag.Bool("c", false, "continue the last session in this directory")
	resumeID := flag.String("r", "", "continue the session with this id (see 'larik sessions')")
	flag.Var(&traceFlag, "trace", "record a session trace to inspect with larik trace: --trace (full content) or --trace=meta|full|off")
	flag.Usage = func() {
		w := flag.CommandLine.Output()
		fmt.Fprintf(w, "Usage of %s:\n", os.Args[0])
		flag.PrintDefaults()
		fmt.Fprintln(w, "\nCommands:")
		fmt.Fprintln(w, "  config                          open the settings editor (works before signing in)")
		fmt.Fprintln(w, "  login [--new-account]           sign in with ChatGPT")
		fmt.Fprintln(w, "  login key NAME                  store an API key, e.g. login key OPENAI_API_KEY")
		fmt.Fprintln(w, "  logout                          sign out of ChatGPT")
		fmt.Fprintln(w, "  providers                       list every provider: the agents, then the catalog")
		fmt.Fprintln(w, "  models [provider]               list a provider's models")
		fmt.Fprintln(w, "  sessions                        list this folder's sessions")
		fmt.Fprintln(w, "  sessions rename ID TITLE        retitle a session")
		fmt.Fprintln(w, "  sessions delete ID              delete a session")
		fmt.Fprintln(w, "  mcp list                        list MCP servers")
		fmt.Fprintln(w, "  mcp tools SERVER [TOOL]         list a server's tools, or describe one")
		fmt.Fprintln(w, "  mcp call SERVER TOOL [JSON|-]   call a tool (arguments as JSON, or - for stdin)")
		fmt.Fprintln(w, "  skills                          list the skills you can run")
		fmt.Fprintln(w, "  trust | untrust                 let this folder's AGENTS.md and skills load, or stop")
		fmt.Fprintln(w, "  undo                            take back the last turn's file changes")
		fmt.Fprintln(w, "  trace [ID] [--port N] [--no-open]  inspect session traces in your browser (local only)")
		fmt.Fprintln(w, "  desktop                         open Larik Desktop (see larik desktop -h)")
		fmt.Fprintln(w, "  version                         print larik's version")
	}
	flag.Parse()
	resumeToken = termproto.TakeToken() // before anything is started that could inherit it
	if moved, err := config.SetAsideClassic(config.Home()); err != nil {
		fmt.Fprintln(os.Stderr, "larik:", err)
		os.Exit(1)
	} else if moved != "" {
		fmt.Fprintf(os.Stderr, "larik: the earlier Larik agent's settings are now in %s; this larik starts on its defaults (run `larik config`, `larik login`)\n", moved)
	}
	var err error
	switch flag.Arg(0) {
	case "version":
		fmt.Println("larik", version)
	case "config":
		err = configCmd()
	case "login":
		err = login(flag.Args()[1:])
	case "mcp":
		err = mcpCmd(flag.Args()[1:])
	case "trust", "untrust":
		err = trustCmd(flag.Arg(0) == "trust")
	case "sessions":
		err = sessionsCmd(flag.Args()[1:])
	case "skills":
		err = skillsCmd()
	case "undo":
		err = undoCmd()
	case "providers":
		err = providersCmd()
	case "trace":
		err = traceCmd(flag.Args()[1:])
	case "models":
		err = models(flag.Arg(1))
	case "logout":
		err = logout()
	default:
		switch {
		case *prompt != "" && *initialPrompt != "":
			err = fmt.Errorf("use --prompt for the TUI or -p for headless mode, not both")
		case *cont && *resumeID != "":
			err = fmt.Errorf("use -c for the newest session here or -r ID for one session, not both")
		default:
			err = run(*prompt, *cont, *resumeID, *provFlag, *modelFlag, *initialPrompt, *modeFlag)
		}
	}
	var reload *reloadError
	if errors.As(err, &reload) {
		err = execReload(reload.args) // returns only when the program could not start again
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "larik:", err)
		os.Exit(1)
	}
}

func run(prompt string, cont bool, resumeID, prov, model, initialPrompt, mode string) error {
	sources := map[string]string{}
	if prov != "" {
		sources["provider"] = "CLI --provider"
	}
	if model != "" {
		sources["model"] = "CLI --model"
	}
	home := config.Home()
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	if mode != "" {
		if err := config.ValidateMode(mode); err != nil {
			return err
		}
		cfg.Mode = mode
		sources["mode"] = "CLI --mode"
	}
	if traceFlag != "" {
		cfg.Trace.Level = string(traceFlag)
	}
	if cfg.Workdir != "" {
		cfg.Workdir = config.ExpandPath(cfg.Workdir)
	}
	if cfg.Workdir == "" {
		if cfg.Workdir, err = os.Getwd(); err != nil {
			return err
		}
	}
	// One spelling of the folder everywhere: sessions are matched to folders by it.
	if r, err := filepath.EvalSymlinks(cfg.Workdir); err == nil {
		cfg.Workdir = r
	}
	var resumed *session.Listed
	if cont || resumeID != "" {
		l, ok := session.Latest(home, cfg.Workdir)
		if resumeID != "" {
			if l, err = findSession(home, resumeID); err != nil {
				return err
			}
			ok = true
		}
		if !ok {
			return fmt.Errorf("no earlier session in %s", cfg.Workdir)
		}
		resumed = &l
		if prov == "" && model == "" && l.Info.Provider != "" { // the session keeps its provider and model
			prov, model = l.Info.Provider, l.Info.Model
			sources["provider"] = "resumed session"
			sources["model"] = "resumed session"
		}
	}
	if prov != "" {
		cfg.Provider, cfg.Model = prov, ""
	}
	if model != "" {
		cfg.Model = model
	}
	store := &auth.Store{Root: home}
	built, err := setup.Build(&cfg, store)
	if err != nil {
		return err
	}
	defer func() { // ends a delegated agent's process (the provider in use at the end, after any /provider switch)
		if c, ok := built.Provider.(interface{ Close() }); ok {
			c.Close()
		}
	}()
	apiType := string(built.Target.APIType)
	var dir string
	if resumed == nil {
		if dir, err = session.NewDir(home); err != nil {
			return err
		}
	}
	if resumed != nil {
		if resumed.Info.APIType != "" && resumed.Info.APIType != apiType {
			return fmt.Errorf("that session speaks %s but %s speaks %s; its transcript cannot be carried over",
				resumed.Info.APIType, built.Target.ProviderID+"/"+built.Target.Model.ID, apiType)
		}
		dir = resumed.Dir
	}
	sess, err := session.Open(dir)
	if err != nil {
		return err
	}
	if err := sess.Lock(); err != nil {
		return err
	}
	defer sess.Unlock()
	sess.Info.Workdir, sess.Info.APIType = cfg.Workdir, apiType
	sess.Info.Provider, sess.Info.Model = built.Target.ProviderID, built.Target.Model.ID
	render := func(d string) string {
		return strings.NewReplacer("{transcript_path}", filepath.Join(d, "transcript.json"), "{workdir}", cfg.Workdir,
			"{os}", osName()).Replace(promptTmpl)
	}
	snap := snapshots.New(home, dir, cfg.Workdir)
	a := agent.New(cfg, built.Provider, sess, render(dir))
	defer func() { a.Sess.Unlock() }() // /clear, /resume and /provider may replace the initial session
	a.Prices, a.Snap, a.Vision = built.Prices, snap, built.Vision
	// A person who asked for limits must never get none: a bad setting stops the program here.
	conf, err := sandbox.New(cfg.Sandbox, cfg.BashEnv, home)
	if err != nil {
		return err
	}
	delegated := setup.IsDelegated(&cfg)
	if err := setup.CheckAgents(&cfg, conf.Active()); err != nil {
		return err
	}
	applyAgentEnv(built.Provider, &cfg, conf)
	a.Confine = conf
	safety := conf.Describe()
	if delegated {
		safety = delegatedSafety(&cfg, prompt != "")
	}
	if vis := conf.VisibleSecrets(); conf.Active() && len(vis) > 0 {
		safety += "\n⚠ commands can still read these variables from the process table: " + strings.Join(vis, ", ") +
			". Keep keys in auth.json instead (`larik login key NAME`) and start larik without them."
	}
	am := agentsmd.Load(home, cfg.Workdir)
	firstContext := func() string {
		var parts []string
		if t := agentsmd.Load(home, cfg.Workdir).Text; t != "" {
			parts = append(parts, t)
		}
		if n := conf.Note(); n != "" && !delegated { // an agent's own tools are not inside the sandbox it describes
			parts = append(parts, n)
		}
		if n := skills.Note(skills.Load(home, cfg.Workdir).Skills); n != "" {
			parts = append(parts, n)
		}
		mcpCfg := cfg
		if latest, err := config.Load(home); err == nil {
			mcpCfg.MCPServers = latest.MCPServers
		}
		if names := mcpNames(mcpCfg); len(names) > 0 {
			parts = append(parts, mcp.Note(names, commandName()+" mcp"))
		}
		return strings.Join(parts, "\n\n")
	}
	a.FirstContext = firstContext()
	a.Ev = agent.Events{
		Stage: func(s agent.Stage) {
			if s.Name != "receiving_response" {
				fmt.Fprintf(os.Stderr, "… %s (task %.1fs)\n", strings.ReplaceAll(s.Name, "_", " "), time.Since(s.TaskStarted).Seconds())
			}
		},
		Timing: func(r telemetry.Report) { fmt.Fprintln(os.Stderr, telemetry.Summary(r)) },
		Retry: func(n int, wait time.Duration, why string) {
			fmt.Fprintf(os.Stderr, "retry %d in %.1fs: %s\n", n, wait.Seconds(), why)
		},
		ToolStart: func(cmd, desc string) { fmt.Fprintf(os.Stderr, "• %s\n  $ %s\n", desc, cmd) },
		Notice:    func(t string) { fmt.Fprintln(os.Stderr, "⟲", t) },
		Status:    func(l string) { fmt.Fprintln(os.Stderr, l) },
	}
	// An undo made from the shell leaves a note for the model of the session it touched.
	notePath := filepath.Join(dir, "pending_note.txt")
	if b, err := os.ReadFile(notePath); err == nil {
		a.Note(strings.TrimSpace(string(b)))
		_ = os.Remove(notePath)
	}
	// switchTo moves the running agent into another session directory (resume, fork).
	switchTo := func(dir string) error {
		s, err := session.Open(dir)
		if err != nil {
			return err
		}
		if err := s.Lock(); err != nil { // another larik has it: stay in the current session
			return err
		}
		s.Info.Workdir, s.Info.APIType = cfg.Workdir, apiType
		snap = snapshots.New(home, dir, cfg.Workdir)
		old := a.Sess
		a.Rebind(s, render(dir), snap)
		old.Unlock()
		return nil
	}
	// newProvider starts a new session on another provider. The running session cannot move: its transcript is in the
	// first provider's own format.
	newProvider := func(spec string) (*setup.Result, string, error) {
		c := providerConfig(cfg)
		c.Mode = a.Cfg.Mode // mode switches are runtime authority, not the launch default
		c.Provider, c.Model, c.ContextWindow = spec, "", nil
		var info *setup.ProviderInfo
		for _, p := range setup.Providers(&c) {
			if p.ID == spec {
				p := p
				info = &p
			}
		}
		if info == nil {
			return nil, "", fmt.Errorf("unknown provider %q (see /provider)", spec)
		}
		if info.Missing != "" {
			return nil, "", fmt.Errorf("%s was not found on PATH: install it and sign in first", info.Missing)
		}
		nb, err := setup.Build(&c, store)
		if err != nil {
			return nil, "", err
		}
		if err := setup.CheckAgents(&c, conf.Active()); err != nil {
			return nil, "", err
		}
		applyAgentEnv(nb.Provider, &c, conf)
		ndir, err := session.NewDir(home)
		if err != nil {
			return nil, "", err
		}
		s, err := session.Open(ndir)
		if err != nil {
			return nil, "", err
		}
		if err := s.Lock(); err != nil {
			return nil, "", err
		}
		s.Info.Workdir, s.Info.APIType = cfg.Workdir, string(nb.Target.APIType)
		s.Info.Provider, s.Info.Model = nb.Target.ProviderID, nb.Target.Model.ID
		var win *int
		if w := int(nb.Target.Model.ContextWindow); w > 0 {
			win = &w
		}
		oldProv, oldSess := built.Provider, a.Sess
		snap = snapshots.New(home, ndir, cfg.Workdir)
		a.Switch(nb.Provider, nb.Prices, win)
		a.Vision = nb.Vision
		a.Rebind(s, render(ndir), snap)
		a.FirstContext = firstContext()
		oldSess.Unlock()
		if cl, ok := oldProv.(interface{ Close() }); ok {
			cl.Close()
		}
		built, apiType = nb, string(nb.Target.APIType)
		delegated = setup.IsDelegated(&c)
		notice := ""
		if setup.IsDelegated(&c) {
			notice = delegatedSafety(&c, false)
		}
		return nb, notice, nil
	}
	if prompt == "" {
		rerr := runTUI(a, func() *setup.Result { return built }, cfg, store, tuiHooks{
			configSources: sources,
			initialPrompt: initialPrompt,
			newProvider:   newProvider,
			newSession: func() error {
				next, err := freshSession(home, a, render, firstContext)
				if err == nil {
					snap = next
				}
				return err
			},
			undo:     func() (*snapshots.Result, error) { return snap.Undo() },
			sessions: func() []session.Listed { return sameFolder(home, cfg.Workdir, a.Sess.Dir) },
			resume: func(l session.Listed) error {
				if l.Info.APIType != "" && l.Info.APIType != apiType {
					return fmt.Errorf("that session speaks %s; this one %s. Start larik with --provider/--model for it",
						l.Info.APIType, apiType)
				}
				return switchTo(l.Dir)
			},
			fork: func() error {
				dst, err := session.Fork(home, a.Sess.Dir)
				if err != nil {
					return err
				}
				return switchTo(dst)
			},
			models: func() []tui.Choice {
				if p, ok := built.Provider.(provider.ModelSwitcher); ok {
					return delegatedChoices(p, built.Target.ProviderID)
				}
				return modelChoices(built.Target)
			},
			configRefresh: func() {
				if len(a.Sess.Items) == 0 {
					a.FirstContext = firstContext()
				}
			},
			history: resumed != nil,
			startup: pendingHint(am.Pending, skills.Load(home, cfg.Workdir).Pending),
			untrusted: func() string {
				return pendingHint(agentsmd.Load(home, cfg.Workdir).Pending, skills.Load(home, cfg.Workdir).Pending)
			},
			safety: safety,
			term:   newTermReporter(cfg.Workdir, func() *session.Session { return a.Sess }),
			skills: func() []tui.Skill { return tuiSkills(home, cfg.Workdir) },
			rename: func(title string) error { return a.Sess.SetTitle(title) },
			delete: func(l session.Listed) error {
				if l.Dir == a.Sess.Dir {
					return fmt.Errorf("that is the session you are in")
				}
				return session.Delete(home, l.Dir)
			},
			trust: func() (string, error) {
				dirs, err := trustFolders(home, cfg.Workdir, true)
				if err != nil {
					return "", err
				}
				if len(a.Sess.Items) == 0 { // nothing sent yet: this session can still start with it
					a.FirstContext = firstContext()
					return "trusted " + strings.Join(dirs, ", ") + "; its AGENTS.md and skills will be used in this session", nil
				}
				return "trusted " + strings.Join(dirs, ", ") + "; its AGENTS.md and skills apply to new sessions", nil
			},
		})
		if errors.Is(rerr, tui.ErrReload) { // /reload: main starts the program again once everything has shut down
			return &reloadError{args: reloadArgs(a.Sess, a.Cfg.EffectiveMode())}
		}
		return rerr
	}
	if safety != "" {
		fmt.Fprintln(os.Stderr, "🔒", safety)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	status := newHeadlessStatus()
	status.report(termproto.Working, prompt)
	reply, err := a.Submit(ctx, prompt)
	status.done(err)
	if cfg.Trace.Level != "" && cfg.Trace.Level != "off" {
		fmt.Fprintf(os.Stderr, "trace: %s (open with: larik trace %s)\n", filepath.Join(a.Sess.Dir, "trace.jsonl"), filepath.Base(a.Sess.Dir))
	}
	if err != nil {
		return err
	}
	fmt.Println(reply)
	return nil
}

// applyAgentEnv gives a delegated agent larik's sandbox policy (Claude Code under rook) and the environment bash_env makes (its own sign-in variables kept), so neither
// it nor the tools it runs inherit the person's other secrets. With bash_env off it inherits everything, as before.
func applyAgentEnv(p provider.Provider, cfg *config.Config, conf *sandbox.Confinement) {
	if s, ok := p.(provider.EnvSetter); ok {
		s.SetEnviron(conf.EnvironFor(setup.AgentEnvAllow(cfg))) // nil when bash_env is off: inherit
	}
	// Under the rook policy Claude Code's own sandbox follows larik's: same writable caches, hidden folders,
	// sockets and network.
	if s, ok := p.(interface{ SetSandboxSettings(string) }); ok && cfg.ClaudeSandboxed() {
		s.SetSandboxSettings(setup.ClaudeSandboxSettings(conf.AgentPolicy()))
	}
}

// delegatedSafety says what is and is not limited when an agent runs its own tools.
func delegatedSafety(cfg *config.Config, headless bool) string {
	s := "the agent runs its own tools with your permissions; the sandbox does not apply."
	if cfg.ClaudeSandboxed() {
		s = "the agent runs its own tools with your permissions; larik's sandbox does not apply, but Claude Code runs its Bash in its own sandbox, confined to the project."
	}
	if cfg.Sandbox.AllowAgents {
		s += " (sandbox.allow_agents: your limits stay on for model providers.)"
	}
	if m := cfg.BashEnv.Mode; m == "filter" || m == "clean" {
		s += " Its environment is filtered by bash_env (its own sign-in variables are kept)."
	}
	perm, key := setup.DelegatedPermission(cfg)
	sandboxOn := cfg.Sandbox.Mode == "project"
	switch {
	case perm == "allow":
		return s + " Every request it makes is allowed (" + key + ")."
	case perm == "rook" && !sandboxOn:
		return s + " As larik's own shell with sandbox.mode off, every request it makes is allowed (" + key + ")."
	case perm == "rook" && headless:
		return s + " Its Bash runs in Claude Code's own sandbox and project edits are accepted; other requests are denied."
	case perm == "rook":
		return s + " Its Bash runs in Claude Code's own sandbox and project edits are accepted; other requests are asked here."
	case !headless && perm != "deny":
		return s + " Its requests to run commands or edit files are asked here."
	}
	return s + ` Its requests to run commands or edit files are denied; set ` + key + ` to "allow" to allow them.`
}

// sameFolder lists sessions started in workdir, leaving out the one in use.
func sameFolder(home, workdir, current string) []session.Listed {
	var out []session.Listed
	for _, l := range session.List(home) {
		if l.Info.Workdir == workdir && l.Dir != current {
			out = append(out, l)
		}
	}
	return out
}

// login signs in with ChatGPT, or with `login key NAME` saves an API key read from stdin under env-var NAME.
func login(args []string) error {
	store := &auth.Store{Root: config.Home()}
	if len(args) >= 2 && args[0] == "key" {
		fmt.Fprintf(os.Stderr, "Paste the key for %s and press Enter: ", args[1])
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		return store.SetAPIKey(args[1], strings.TrimSpace(line))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	opener := func(u string) error { return exec.Command("open", u).Start() } // macOS; the URL is printed too
	acct, err := store.Login(ctx, len(args) > 0 && args[0] == "--new-account", auth.DefaultPort,
		func(m string) { fmt.Fprintln(os.Stderr, m) }, opener)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Signed in as %s.\n", acct.Email)
	return nil
}

func logout() error {
	revoked, err := (&auth.Store{Root: config.Home()}).Logout(context.Background())
	if err == nil && !revoked {
		fmt.Fprintln(os.Stderr, "Signed out locally; the server could not confirm revocation.")
	}
	return err
}

// models lists catalog providers, or one provider's models with context window and prices.
// providersCmd lists every provider a session can use: the agents first, then the catalog.
func providersCmd() error {
	cfg, err := config.Load(config.Home())
	if err != nil {
		return err
	}
	for _, p := range setup.Providers(&cfg) {
		note := p.Detail
		if p.Missing != "" {
			note = "not found on PATH: " + p.Missing
		}
		fmt.Printf("%-18s %-14s %s\n", p.ID, p.Kind, note)
	}
	fmt.Println("\nuse one with: larik --provider <id> [--model <model>]   (or /provider inside)")
	return nil
}

func models(provID string) error {
	if _, err := config.Load(config.Home()); err != nil { // registers custom_providers
		return err
	}
	switch provID {
	case "claude-code":
		fmt.Println("Claude Code takes an alias or a full model id:")
		fmt.Println("  opus, sonnet, haiku   (the latest of each)")
		fmt.Println("use one with: larik --provider claude-code --model sonnet   (or /model inside)")
		return nil
	case "agy":
		fmt.Println("Antigravity offers the models of your account; they are listed by the agent itself.")
		fmt.Println("start larik --provider agy and use /model to see and pick them.")
		return nil
	}
	for _, p := range catalog.Providers() {
		if provID == "" {
			fmt.Printf("%-18s %-12s %d models\n", p.ID, p.Type, len(p.Models))
		} else if string(p.ID) == provID {
			for _, m := range p.Models {
				fmt.Printf("%-40s %9d ctx  $%.2f in / $%.2f out\n", m.ID, m.ContextWindow, m.Pricing.Input, m.Pricing.Output)
			}
			return nil
		}
	}
	if provID != "" {
		return fmt.Errorf("unknown provider %q", provID)
	}
	return nil
}

type tuiHooks struct {
	configSources map[string]string
	configRefresh func()
	initialPrompt string
	newProvider   func(spec string) (*setup.Result, string, error)
	newSession    func() error
	undo          func() (*snapshots.Result, error)
	sessions      func() []session.Listed
	resume        func(session.Listed) error
	history       bool
	fork          func() error
	models        func() []tui.Choice
	startup       string
	trust         func() (string, error)
	skills        func() []tui.Skill
	safety        string
	term          tui.Term // OSC 7501 status and OSC 7577 resume reports; nil when stdout is not a terminal
	untrusted     func() string
	rename        func(string) error
	delete        func(session.Listed) error
}

// providerConfig drops connection overrides belonging to the previous provider.
func providerConfig(cfg config.Config) config.Config {
	cfg = cfg.WithoutOverrides("api_type", "api_base", "api_key_env")
	d := config.Default()
	cfg.APIType, cfg.APIBase, cfg.APIKeyEnv = d.APIType, d.APIBase, d.APIKeyEnv
	return cfg
}

func runTUI(a *agent.Agent, current func() *setup.Result, cfg config.Config, store *auth.Store, h tuiHooks) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	built := current()
	configOpt := configOptions(config.Home(), cfg.Workdir)
	configOpt.Sources = h.configSources
	configOpt.OnClose = h.configRefresh
	configOpt.Runtime = &a.Cfg
	configOpt.RuntimeSource = "Running values include catalog, CLI/resume, and session-switch overrides."
	configOpt.OnSave = func(saved config.Document) {
		if next, err := config.NextTaskConfig(a.Cfg, saved); err == nil {
			a.Cfg = next
		}
	}
	title := built.Target.ProviderID + "/" + built.Target.Model.ID
	return tui.Run(ctx, tui.Options{Agent: a, Title: title, APIType: string(built.Target.APIType),
		InitialPrompt: h.initialPrompt,
		Runtime:       built.Runtime(),
		Config:        &configOpt,
		Providers:     func() []tui.Choice { return providerChoices(&cfg) },
		NewProvider: func(spec string) (*setup.Result, string, error) {
			next, notice, err := h.newProvider(spec)
			if err == nil {
				cfg = providerConfig(cfg)
			}
			return next, notice, err
		},
		ModelChanged: func(next *setup.Result) { *current() = *next },
		NewSession:   h.newSession,
		OpenTrace:    openTraceInspector,
		Undo:         h.undo, Sessions: h.sessions, Resume: h.resume, ShowHistory: h.history,
		Cwd: cfg.Workdir, History: loadHistory(), SaveHistory: saveHistory, Startup: h.startup, Trust: h.trust, Fork: h.fork, Models: h.models, Skills: h.skills, Safety: h.safety, Untrusted: h.untrusted, Rename: h.rename, Delete: h.delete,
		Term: h.term,
		Build: func(spec string) (*setup.Result, error) {
			built := current()                                        // /provider may have changed it
			if p, ok := built.Provider.(provider.ModelSwitcher); ok { // the same agent, another of its models
				id := strings.TrimPrefix(spec, built.Target.ProviderID+"/")
				if err := p.UseModel(context.Background(), id); err != nil {
					return nil, err
				}
				t := built.Target
				t.Model.ID, t.Model.Name = id, id
				return &setup.Result{Provider: built.Provider, Target: t, Vision: built.Vision}, nil
			}
			c := cfg
			prov, model := built.Target.ProviderID, spec // a /provider switch may have moved us off the config's
			// "openrouter/anthropic/claude-x": the first segment names the provider only if the catalog knows it.
			if i := strings.Index(spec, "/"); i > 0 {
				for _, p := range catalog.Providers() {
					if string(p.ID) == spec[:i] {
						prov, model = spec[:i], spec[i+1:]
					}
				}
			}
			c.Provider, c.Model, c.ContextWindow = prov, model, nil
			nb, err := setup.Build(&c, store)
			if err != nil {
				return nil, err
			}
			// The same checks and environment as at start and on /provider: a delegated agent built here must not
			// skip the allow_agents gate or inherit the person's unfiltered environment.
			if a.Confine != nil {
				if err := setup.CheckAgents(&c, a.Confine.Active()); err != nil {
					return nil, err
				}
				applyAgentEnv(nb.Provider, &c, a.Confine)
			}
			return nb, nil
		}})
}

// undoCmd takes back the last turn of the newest session in this folder.
func undoCmd() error {
	home := config.Home()
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(wd); err == nil {
		wd = r
	}
	l, ok := session.Latest(home, wd)
	if !ok {
		return fmt.Errorf("no session in %s", wd)
	}
	res, err := snapshots.New(home, l.Dir, wd).Undo()
	if err != nil {
		return err
	}
	fmt.Printf("undid %q: %d restored, %d kept around your edits, %d left alone\n", res.Label,
		len(res.Restored), len(res.Kept), len(res.Conflicts))
	for _, c := range res.Conflicts {
		fmt.Println("  left as is:", c)
	}
	note := fmt.Sprintf("[harness] the person undid your last turn (%s) from the shell: %d files restored, %d kept "+
		"around their later edits, %d left as they are.", res.Label, len(res.Restored), len(res.Kept), len(res.Conflicts))
	return os.WriteFile(filepath.Join(l.Dir, "pending_note.txt"), []byte(note), 0o600)
}

func mcpNames(cfg config.Config) []string {
	var names []string
	for n, s := range cfg.MCPServers {
		if s.Usable() {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names
}

// commandName is how the model's bash reaches this program: its name when that resolves to this very file,
// otherwise its full path.
func commandName() string {
	exe, err := os.Executable()
	if err != nil {
		return "larik"
	}
	if p, err := exec.LookPath("larik"); err == nil {
		if a, _ := filepath.EvalSymlinks(p); a == exe {
			return "larik"
		}
	}
	if strings.ContainsAny(exe, " \t'\"") {
		return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
	}
	return exe
}

// mcpCmd: `mcp list`, `mcp tools <server> [tool]`, `mcp call <server> <tool> [JSON|-]`.
func mcpCmd(args []string) error {
	home := config.Home()
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" {
		for _, n := range mcpNames(cfg) {
			fmt.Printf("%-20s %s\n", n, cfg.MCPServers[n].Describe())
		}
		return nil
	}
	if len(args) < 2 || (args[0] == "call" && len(args) < 3) || (args[0] != "tools" && args[0] != "call") {
		return fmt.Errorf("usage: mcp list | mcp tools <server> [tool] | mcp call <server> <tool> [JSON|-]")
	}
	spec, ok := cfg.MCPServers[args[1]]
	if !ok || !spec.Usable() {
		return fmt.Errorf("no MCP server %q in %s (see `mcp list`)", args[1], filepath.Join(home, "config.json"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var traced func(out string, isError bool, err error)
	if args[0] == "call" {
		traced = mcpTrace(spec, args[1], args[2], args[3:])
	}
	c, err := mcp.Open(ctx, spec, mcp.Timeout)
	if err != nil {
		if traced != nil {
			traced("", false, err)
		}
		return fmt.Errorf("%s: %w", args[1], err)
	}
	defer c.Close()
	if args[0] == "tools" {
		tools, err := c.Tools(ctx)
		if err != nil {
			return err
		}
		for _, t := range tools {
			if len(args) == 3 {
				if t.Name == args[2] {
					fmt.Printf("%s\n\n%s\n\ninput schema:\n%s\n", t.Name, t.Description, t.InputSchema)
					return nil
				}
				continue
			}
			first, _, _ := strings.Cut(strings.TrimSpace(t.Description), "\n")
			fmt.Printf("%s  %s\n", t.Name, first)
		}
		if len(args) == 3 {
			return fmt.Errorf("%s has no tool %q", args[1], args[2])
		}
		return nil
	}
	var in map[string]any
	if len(args) > 3 {
		raw := []byte(args[3])
		if args[3] == "-" {
			if raw, err = io.ReadAll(os.Stdin); err != nil {
				return err
			}
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			traced("", false, err)
			return fmt.Errorf("the arguments are not a JSON object: %v", err)
		}
	}
	res, err := c.Call(ctx, args[2], in)
	if err != nil {
		traced("", false, err)
		return err
	}
	out := res.Format(filepath.Join(home, "mcp-out"))
	traced(out, res.IsError, nil)
	if res.IsError {
		fmt.Fprintln(os.Stderr, "the tool reported an error:")
		fmt.Println(out)
		os.Exit(1)
	}
	fmt.Println(out)
	return nil
}

// mcpTrace records an `mcp call` in the session trace of the larik task that ran it, when that task is traced
// (trace.FromEnv). It returns what to call with the outcome; it is a no-op otherwise.
func mcpTrace(spec mcp.Server, server, tool string, rest []string) func(out string, isError bool, err error) {
	var secrets []string
	for _, v := range spec.Env {
		secrets = append(secrets, mcp.Expand(v))
	}
	for _, v := range spec.Headers {
		secrets = append(secrets, mcp.Expand(v))
	}
	w, parent := trace.FromEnv(secrets)
	if w == nil {
		return func(string, bool, error) {}
	}
	args := ""
	if len(rest) > 0 {
		args = rest[0]
		if args == "-" {
			args = "(read from stdin)"
		}
	}
	span, started := w.NewSpan(), time.Now()
	w.Emit(trace.Event{Type: "mcp_start", Span: span, Parent: parent, Data: map[string]any{"server": server, "tool": tool,
		"arguments": args, "transport": spec.Describe()}})
	return func(out string, isError bool, err error) {
		data := map[string]any{"server": server, "tool": tool, "result": out, "result_chars": len(out), "is_error": isError}
		outcome := "ok"
		if err != nil {
			data["error"], outcome = err.Error(), "error"
		} else if isError {
			outcome = "error"
		}
		w.Emit(trace.Event{Type: "mcp_end", Span: span, DurMS: float64(time.Since(started)) / float64(time.Millisecond), Outcome: outcome, Data: data})
		_ = w.Close()
	}
}

const historyMax = 500

func historyPath() string { return filepath.Join(config.Home(), "history") }

// loadHistory reads earlier input, one JSON string per line (so a multi-line message stays one entry).
func loadHistory() []string {
	b, err := os.ReadFile(historyPath())
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		var s string
		if json.Unmarshal([]byte(line), &s) == nil && s != "" {
			out = append(out, s)
		}
	}
	return out[max(0, len(out)-historyMax):]
}

func saveHistory(s string) {
	if err := os.MkdirAll(config.Home(), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(historyPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(s)
	_, _ = f.Write(append(b, '\n'))
}

func pendingHint(agentsPath, skillsDir string) string {
	var what []string
	for _, p := range []string{agentsPath, skillsDir} {
		if p != "" {
			what = append(what, p)
		}
	}
	if len(what) == 0 {
		return ""
	}
	return strings.Join(what, " and ") + " found but not loaded: repository files are untrusted input. /trust loads them."
}

// trustFolders trusts (or stops trusting) what a project can bring: the folder of its nearest AGENTS.md, and the
// working folder itself when it has skills. It returns the folders it acted on.
func trustFolders(home, wd string, trust bool) ([]string, error) {
	var dirs []string
	if p := agentsmd.Find(wd); p != "" {
		dirs = append(dirs, filepath.Dir(p))
	}
	if st, err := os.Stat(skills.ProjectDir(wd)); err == nil && st.IsDir() && (len(dirs) == 0 || dirs[0] != wd) {
		dirs = append(dirs, wd)
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no AGENTS.md or .larik/skills found from %s upward", wd)
	}
	for _, d := range dirs {
		var err error
		if trust {
			err = agentsmd.Trust(home, d)
		} else {
			err = agentsmd.Untrust(home, d)
		}
		if err != nil {
			return nil, err
		}
	}
	return dirs, nil
}

// trustCmd trusts (or stops trusting) the folders trustFolders names.
func trustCmd(trust bool) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	dirs, err := trustFolders(config.Home(), wd, trust)
	if err == nil {
		fmt.Printf("%s: %s\n", map[bool]string{true: "trusted", false: "no longer trusted"}[trust], strings.Join(dirs, ", "))
	}
	return err
}

func tuiSkills(home, wd string) []tui.Skill {
	var out []tui.Skill
	for _, k := range skills.Load(home, wd).Skills {
		out = append(out, tui.Skill{Name: k.Name, Desc: k.Description, Path: k.Path})
	}
	return out
}

// skillsCmd lists the skills a session here would offer.
func skillsCmd() error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	r := skills.Load(config.Home(), wd)
	for _, k := range r.Skills {
		fmt.Printf("%-24s %-8s %s\n", k.Name, k.Owner, k.Description)
	}
	if len(r.Skills) == 0 {
		fmt.Println("no skills: add ~/.config/larik/skills/<name>/SKILL.md")
	}
	if r.Pending != "" {
		fmt.Println("not loaded (untrusted):", r.Pending, "- run `larik trust` here")
	}
	return nil
}

// providerChoices lists the providers /provider offers.
func providerChoices(cfg *config.Config) []tui.Choice {
	var out []tui.Choice
	for _, p := range setup.Providers(cfg) {
		d := p.Kind + " · " + p.Detail
		if p.Missing != "" {
			d = p.Kind + " · not found on PATH: " + p.Missing
		}
		out = append(out, tui.Choice{Spec: p.ID, Detail: d})
	}
	return out
}

// delegatedChoices lists the models a delegated agent offers.
func delegatedChoices(p provider.ModelSwitcher, id string) []tui.Choice {
	ms, _, err := p.ModelList(context.Background())
	if err != nil {
		return nil
	}
	var out []tui.Choice
	for _, m := range ms {
		out = append(out, tui.Choice{Spec: id + "/" + m.ID, Detail: m.Name})
	}
	return out
}

// modelChoices lists the models /model can switch to: those speaking the running session's API type, the
// current provider's first. Another type's transcript could not be carried over.
func modelChoices(cur catalog.Target) []tui.Choice {
	var own, others []tui.Choice
	for _, p := range catalog.Providers() {
		if p.Type != cur.APIType {
			continue
		}
		for _, m := range p.Models {
			if m.Type != "" && m.Type != cur.APIType {
				continue
			}
			c := tui.Choice{Spec: string(p.ID) + "/" + m.ID,
				Detail: fmt.Sprintf("%s ctx · $%.2f in / $%.2f out", shortTokens(m.ContextWindow), m.Pricing.Input, m.Pricing.Output)}
			if string(p.ID) == cur.ProviderID {
				own = append(own, c)
			} else {
				others = append(others, c)
			}
		}
	}
	return append(own, others...)
}

func shortTokens(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	}
	return fmt.Sprintf("%dk", n/1000)
}

// sessionsCmd: `sessions` lists this folder's sessions by id; `sessions rename ID TITLE` and `sessions delete ID` act
// on one. The id is the session's folder name, which does not shift as the list changes.
func sessionsCmd(args []string) error {
	home := config.Home()
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(wd); err == nil {
		wd = r
	}
	find := func(id string) (session.Listed, error) {
		for _, l := range session.List(home) {
			if filepath.Base(l.Dir) == id {
				return l, nil
			}
		}
		return session.Listed{}, fmt.Errorf("no session %q (see `larik sessions`)", id)
	}
	switch {
	case len(args) == 0:
		for _, l := range session.List(home) {
			if l.Info.Workdir == wd {
				fmt.Printf("%-24s %-9s %s\n", filepath.Base(l.Dir), ago(l.Info.Updated), l.Info.Title)
			}
		}
		return nil
	case args[0] == "rename" && len(args) >= 3:
		l, err := find(args[1])
		if err != nil {
			return err
		}
		return session.Rename(l.Dir, strings.Join(args[2:], " "))
	case args[0] == "delete" && len(args) == 2:
		l, err := find(args[1])
		if err != nil {
			return err
		}
		return session.Delete(home, l.Dir)
	}
	return fmt.Errorf("usage: larik sessions [rename ID TITLE | delete ID]")
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// osName is how the prompt names the operating system.
func osName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	}
	return runtime.GOOS
}
