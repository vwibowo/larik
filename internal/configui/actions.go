package configui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"larik-rook/internal/agentsmd"
	"larik-rook/internal/auth"
	"larik-rook/internal/catalog"
	"larik-rook/internal/config"
	"larik-rook/internal/mcp"
	"larik-rook/internal/skills"
)

// async starts work only in a command, not during rendering. All state changes
// come back as messages; the worker never mutates the UI model.
func (m *Model) async(work func(context.Context) (string, error)) {
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.busy = true
	m.problem = ""
	m.notice = "Working… (Esc cancels)"
	m.command = func() tea.Msg { defer cancel(); text, e := work(ctx); return actionMsg{err: e, text: text} }
}
func (m *Model) credentials() {
	store := &auth.Store{Root: m.opt.Home}
	state := m.credentialState()
	m.push(screen{title: "Sign-in & API keys", help: state + "\nDefault key name for saved provider: " + m.defaultKeyName() + "\nCredentials live in private auth.json, never in config.json. Credential actions are confirmed separately from the settings draft. Exported environment keys override stored keys. Connection changes require restart.", rows: []row{
		{label: "Sign in with ChatGPT", action: func() {
			if m.opt.Login == nil {
				m.problem = "Browser sign-in is unavailable in this embedding. Run larik-rook login."
				return
			}
			m.confirm("Start ChatGPT sign-in?", "Opens your browser and waits for sign-in. Esc cancels. This changes credentials independently of the settings draft.", func() {
				ctx, cancel := context.WithCancel(context.Background())
				m.cancel = cancel
				m.busy = true
				m.notice = "Opening sign-in… (Esc cancels)"
				m.loginMessages = make(chan tea.Msg, 32)
				ch := m.loginMessages
				login := m.opt.Login
				m.command = func() tea.Msg {
					go func() {
						e := login(ctx, func(text string) {
							select {
							case ch <- progressMsg(text):
							case <-ctx.Done():
							}
						})
						result := actionMsg{err: e, text: "Sign-in finished. Restart to use the new credentials."}
						if ctx.Err() != nil {
							result = actionMsg{text: "Sign-in cancelled."}
						}
						for {
							select {
							case ch <- result:
								cancel()
								return
							default:
								select {
								case <-ch:
								default:
								}
							}
						}

					}()
					return <-ch
				}
			})
		}},
		{label: "Sign out of ChatGPT", action: func() {
			m.confirm("Sign out of ChatGPT?", "Stored API keys are not removed. This is independent of unsaved settings.", func() {
				m.async(func(ctx context.Context) (string, error) {
					if m.opt.Logout != nil {
						e := m.opt.Logout(ctx)
						return "Signed out. Restart to stop using previously constructed API clients.", e
					}
					_, e := store.Logout(ctx)
					return "Signed out. Restart to stop using previously constructed API clients.", e
				})
			})
		}},
		{label: "Add / replace a saved API key…", action: func() {
			m.keyName(func(name string) {
				state := "No exported key found."
				if os.Getenv(name) != "" {
					state = "An exported key is present and overrides the saved key."
				}
				m.input(config.Field{Label: "API key for " + name, Help: state + "\nKey is masked and is not added to chat history.", Kind: "text", Example: "your API key", Sensitive: true}, nil, func(v any) {
					key := v.(string)
					m.confirm("Save this API key?", state+"\nStores a private credential separately from the settings draft.", func() {
						m.async(func(context.Context) (string, error) {
							return "API key saved. Restart to use it.", store.SetAPIKey(name, key)
						})
					})
				}, func() {})
			})
		}},
		{label: "Check credential source…", action: func() {
			m.keyName(func(name string) {
				msg := "No key found."
				if store.APIKey(name) != "" {
					msg = "Saved key available in auth.json."
				}
				if os.Getenv(name) != "" {
					msg = "Exported environment key takes precedence over any saved key."
				}
				m.notice = msg
			})
		}},
		{label: "Remove a saved API key…", action: func() {
			m.keyName(func(name string) {
				m.confirm("Remove saved API key?", "Removes the key named "+name+" from auth.json. Does not modify exported environment variables.", func() {
					m.async(func(context.Context) (string, error) {
						return "Saved key removed. Restart to clear clients already using it.", store.SetAPIKey(name, "")
					})
				})
			})
		}},
		{label: "Back", action: m.back},
	}})
}
func (m *Model) keyName(done func(string)) {
	m.input(config.Field{Label: "API key variable name", Kind: "envname", Example: "OPENAI_API_KEY"}, m.defaultKeyName(), func(v any) { done(v.(string)) }, func() {})
}

func (m *Model) mcpList() {
	s := screen{title: "MCP servers", help: "Servers are read only from your own configuration. Changes apply next invocation; discovery notes refresh in new sessions. Editing never starts a server."}
	servers := toMap(m.draft["mcp_servers"])
	names := []string{}
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		name := name
		s.rows = append(s.rows, row{label: name, detail: "edit / rename / remove / test", action: func() { m.mcpWizard(name, servers[name]) }})
	}
	s.rows = append(s.rows, row{label: "Add MCP server…", action: func() {
		m.input(config.Field{Label: "Server name", Kind: "text", Example: "docs"}, nil, func(v any) {
			name := v.(string)
			if _, ok := servers[name]; ok {
				m.problem = "That server name already exists."
				return
			}
			m.mcpWizard(name, nil)
		}, func() {})
	}}, row{label: "Back", action: m.back})
	m.push(s)
}
func (m *Model) mcpWizard(original string, value any) {
	entry := config.Document(toMap(value))
	name := original
	transport := ""
	if u, _ := entry["url"].(string); u != "" {
		transport = "http"
	}
	if c, _ := entry["command"].(string); c != "" {
		transport = "stdio"
	}
	var draw func()
	draw = func() {
		s := screen{title: "MCP setup · " + name, help: "1 Name → 2 Transport → 3 Details → 4 Review. Changes are local until Add/update draft. Esc cancels this server wizard. Tests explicitly start programs/contact servers."}
		s.rows = append(s.rows, row{label: "1. Server name", detail: name, action: func() {
			m.input(config.Field{Label: "Server name", Kind: "text", Example: "docs"}, name, func(v any) {
				n := v.(string)
				servers := toMap(m.draft["mcp_servers"])
				if _, ok := servers[n]; ok && n != original {
					m.problem = "That server name already exists."
					return
				}
				name = n
				draw()
			}, func() {})
		}})
		choose := func(t string) {
			if t == transport {
				return
			}
			m.confirm("Change MCP transport?", "Incompatible transport fields will be cleared from this wizard only.", func() {
				transport = t
				if t == "http" {
					for _, p := range []string{"command", "args", "env", "cwd"} {
						delete(entry, p)
					}
				} else {
					delete(entry, "url")
					delete(entry, "headers")
				}
				draw()
			})
		}
		s.rows = append(s.rows, row{label: "2. Local process (stdio)", detail: func() string {
			if transport == "stdio" {
				return "Selected"
			}
			return ""
		}(), action: func() { choose("stdio") }}, row{label: "2. HTTP endpoint", detail: func() string {
			if transport == "http" {
				return "Selected"
			}
			return ""
		}(), action: func() { choose("http") }})
		for _, f := range config.MCPFields {
			f := f
			local := f.Path == "command" || f.Path == "args" || f.Path == "env" || f.Path == "cwd"
			if (transport == "stdio" && local) || (transport == "http" && !local) {
				v, _ := entry.Get(f.Path)
				s.rows = append(s.rows, row{label: "3. " + f.Label, detail: config.Summary(f, v), action: func() { m.fieldMenu(entry, f, draw) }})
			}
		}
		valid := func() (config.Document, error) {
			servers := toMap(m.draft["mcp_servers"])
			delete(servers, original)
			servers[name] = map[string]any(entry)
			draft := m.draft.Clone()
			draft["mcp_servers"] = servers
			return draft, config.Validate(draft, m.opt.Home)
		}
		s.rows = append(s.rows, row{label: "4. Review server details", action: func() {
			help := "Server: " + name + "\nTransport: " + transport
			for _, f := range config.MCPFields {
				if v, ok := entry.Get(f.Path); ok {
					help += "\n" + f.Label + ": " + config.Summary(f, v)
				}
			}
			m.details(help)
		}}, row{label: "Test connection (optional)…", action: func() {
			if _, e := valid(); e != nil {
				m.problem = e.Error()
				return
			}
			m.confirm("Test MCP connection?", "Starts the configured process or contacts the server. Lists tools only; no tool is called. Timeout: 15 seconds. Secrets and server error bodies will not be displayed.", func() {
				b, _ := json.Marshal(entry)
				var server mcp.Server
				_ = json.Unmarshal(b, &server)
				if server.Cwd != "" {
					server.Cwd = config.ExpandPath(server.Cwd)
				}
				m.async(func(ctx context.Context) (string, error) {
					ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
					defer cancel()
					client, e := mcp.Open(ctx, server, 15*time.Second)
					if e != nil {
						return "", e
					}
					defer client.Close()
					tools, e := client.Tools(ctx)
					if e != nil {
						return "", e
					}
					return fmt.Sprintf("Connected successfully; %d tools available. No tool was called.", len(tools)), nil
				})
			})
		}}, row{label: "Add / update draft", action: func() {
			draft, e := valid()
			if e != nil {
				m.problem = e.Error()
				return
			}
			m.draft = draft
			m.back()
			m.back()
			m.mcpList()
		}}, row{label: "Remove server from draft…", action: func() {
			m.confirm("Remove server?", "The removal is staged until Review & save.", func() {
				servers := toMap(m.draft["mcp_servers"])
				delete(servers, original)
				m.draft["mcp_servers"] = servers
				m.back()
				m.back()
				m.mcpList()
			})
		}}, row{label: "Cancel server wizard", action: m.back})
		m.page = s
	}
	m.push(screen{})
	draw()
}

func (m *Model) content() {
	trusted := agentsmd.Trusted(m.opt.Home, m.opt.Workdir)
	state := "Off"
	if trusted {
		state = "On"
	}
	m.push(screen{title: "Instructions, skills & trust", help: "Folder: " + m.opt.Workdir + "\nTrust: " + state + " (exact folder only, not parents/subfolders). Instruction files can affect model behavior. File/trust actions are separate from the settings draft; new context normally applies in new sessions.", rows: []row{
		{label: "Trust this exact folder…", action: func() { m.trust(m.opt.Workdir, true) }},
		{label: "Untrust this exact folder…", action: func() { m.trust(m.opt.Workdir, false) }},
		{label: "Trusted folders", action: func() { m.trustedFolders() }},
		{label: "Personal AGENTS.md", detail: "always loaded", action: func() {
			m.editFile(filepath.Join(m.opt.Home, "AGENTS.md"), "# Personal instructions\n\nDescribe your preferences here.\n", 32<<10)
		}},
		{label: "Project AGENTS.md", detail: "requires exact folder trust", action: func() {
			path := agentsmd.Find(m.opt.Workdir)
			if path == "" {
				path = filepath.Join(m.opt.Workdir, "AGENTS.md")
			}
			m.editFile(path, "# Project instructions\n\nDescribe project conventions here.\n", 32<<10)
		}},
		{label: "Manage skills", action: m.skillList},
		{label: "Back", action: m.back},
	}})
}
func (m *Model) trust(dir string, yes bool) {
	label := "Trust"
	if !yes {
		label = "Untrust"
	}
	m.confirm(label+" exact folder?", dir+"\nTrust permits its project instructions and skills to load. It does not trust parents or subfolders. Existing transcript context is not erased or silently rewritten.", func() {
		var e error
		if yes {
			e = agentsmd.Trust(m.opt.Home, dir)
		} else {
			e = agentsmd.Untrust(m.opt.Home, dir)
		}
		if e != nil {
			m.problem = "Could not update trusted folders."
		} else {
			m.notice = "Folder trust updated. Start a new session for instruction-context changes."
			if m.page.title == "Instructions, skills & trust" {
				m.back()
				m.content()
			} else if m.page.title == "Trusted folders" {
				m.back()
				m.trustedFolders()
			}
		}
	})
}
func (m *Model) trustedFolders() {
	var dirs []string
	b, e := os.ReadFile(filepath.Join(m.opt.Home, "trusted.json"))
	if e != nil && !os.IsNotExist(e) {
		m.problem = "Could not read trusted folders."
		return
	}
	if len(b) > 0 && json.Unmarshal(b, &dirs) != nil {
		m.problem = "trusted.json is invalid; repair it before changing trust."
		return
	}
	s := screen{title: "Trusted folders", help: "Exact folders only. Choose one to revoke trust."}
	sort.Strings(dirs)
	for _, dir := range dirs {
		dir := dir
		s.rows = append(s.rows, row{label: dir, action: func() { m.trust(dir, false) }})
	}
	s.rows = append(s.rows, row{label: "Back", action: m.back})
	m.push(s)
}

var skillName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (m *Model) skillList() {
	s := screen{title: "Skills", help: "Personal skills always load. Project skills need trust; same-named project skills override personal ones. Editing never runs skill instructions."}
	// Scan both sources, including untrusted project content, for management only.
	for _, root := range []string{filepath.Join(m.opt.Home, "skills"), skills.ProjectDir(m.opt.Workdir)} {
		entries, e := os.ReadDir(root)
		if e != nil && !os.IsNotExist(e) {
			m.problem = "Could not list a skills folder."
			return
		}
		for _, entry := range entries {
			path := filepath.Join(root, entry.Name(), "SKILL.md")
			if st, e := os.Stat(path); e == nil && !st.IsDir() {
				s.rows = append(s.rows, row{label: entry.Name(), detail: path, action: func() { m.editFile(path, "", 64<<10) }})
			}
		}
	}
	for _, source := range []struct{ label, root string }{{"personal", filepath.Join(m.opt.Home, "skills")}, {"project", skills.ProjectDir(m.opt.Workdir)}} {
		source := source
		s.rows = append(s.rows, row{label: "Create " + source.label + " skill…", action: func() {
			m.input(config.Field{Label: "Skill name", Kind: "text", Example: "go-testing"}, nil, func(v any) {
				name := v.(string)
				if !skillName.MatchString(name) {
					m.problem = "Use 1–64 lowercase letters, digits, hyphens or underscores, starting with a letter/digit."
					return
				}
				path := filepath.Join(source.root, name, "SKILL.md")
				if _, e := os.Stat(path); e == nil {
					m.problem = "That skill already exists; edit it instead."
					return
				}
				m.editFile(path, "---\nname: "+name+"\ndescription: Explain when this skill should be used.\n---\n\nDescribe the steps here.\n", 64<<10)
			}, func() {})
		}})
	}
	s.rows = append(s.rows, row{label: "Back", action: m.back})
	m.push(s)
}

// editFile displays the resolved target and uses compare-before-replace. It does
// not follow a changed symlink at commit time, nor edit arbitrary runtime files.
func (m *Model) editFile(path, template string, limit int) {
	target, e := resolveTarget(path)
	if e != nil {
		m.problem = "Cannot resolve instruction file."
		return
	}
	b, e := os.ReadFile(target)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		m.problem = "Cannot read instruction file."
		return
	}
	if len(b) > limit {
		m.problem = fmt.Sprintf("This file exceeds the %d-byte editor limit; edit it externally.", limit)
		return
	}
	help := "Selected: " + path + "\nTarget: " + target + "\nEdits change this file independently of config.json. Project files may be tracked by git; existing session context is not rewritten."
	m.push(screen{title: "Instruction file", help: help, rows: []row{
		{label: "Edit contents…", action: func() {
			text := string(b)
			if !exists {
				text = template
			}
			m.textEditor("Instruction file", help, text, limit, func(text string) {
				if filepath.Base(path) == "SKILL.md" {
					if e := skills.ValidateContent(filepath.Base(filepath.Dir(path)), []byte(text)); e != nil {
						m.problem = e.Error()
						return
					}
				}
				m.confirm("Write instruction file?", help, func() {
					now, err := os.ReadFile(target)
					if (err == nil) != exists || (err != nil && !os.IsNotExist(err)) || string(now) != string(b) {
						m.problem = "File changed elsewhere; reopen it to avoid overwriting changes."
						return
					}
					if current, err := resolveTarget(path); err != nil || current != target {
						m.problem = "File target changed; reopen it before writing."
						return
					}
					if err := writeContent(target, []byte(text)); err != nil {
						m.problem = "Could not write the file. Check its permissions."
						return
					}
					b = []byte(text)
					exists = true
					m.notice = "Instruction file saved; new context applies to new sessions."
				})
			})
		}},
		{label: "Delete file…", action: func() {
			m.confirm("Delete instruction file?", help+"\nDeletes the file, not the entire skill folder. This cannot be undone by discarding the settings draft.", func() {
				if current, e := resolveTarget(path); e != nil || current != target {
					m.problem = "File target changed; reopen before deleting."
					return
				}
				now, e := os.ReadFile(target)
				if e != nil || string(now) != string(b) {
					m.problem = "File changed or disappeared; reopen before deleting."
					return
				}
				if e := os.Remove(target); e != nil {
					m.problem = "Could not delete file."
					return
				}
				m.notice = "File deleted. Existing transcript context remains unchanged."
				m.back()
			})
		}},
		{label: "Back", action: m.back},
	}})
}
func writeContent(path string, b []byte) error {
	if e := os.MkdirAll(filepath.Dir(path), 0o700); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".rook-instructions-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	mode := os.FileMode(0o600)
	if st, e := os.Stat(path); e == nil {
		mode = st.Mode().Perm()
	}
	e = f.Chmod(mode)
	if e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(f.Name(), path)
	}
	return e
}
func (m *Model) textEditor(label, help, text string, limit int, done func(string)) {
	f := config.Field{Label: label, Help: help, Kind: "json", Example: "# Instructions\n\nDescribe your preferences."}
	m.input(f, nil, func(any) {}, func() {})
	m.editor.area.SetValue(text)
	m.editor.area.CharLimit = limit
	m.editor.rawText = true
	m.editor.rawLimit = limit
	m.editor.textDone = done
}

// wizard provides explicit step-by-step setup with a private working document.
// Cancel never leaves partially edited values in the surrounding draft.
func (m *Model) wizard(section string) {
	work := m.draft.Clone()
	fields := config.SectionFields(section)
	step := 0
	var draw func()
	draw = func() {
		f := fields[step]
		help := fmt.Sprintf("Step %d of %d · %s\n%s\nDraft value: %s · %s", step+1, len(fields), f.Label, f.Help, config.Summary(f, work.Value(f)), f.Effect)
		s := screen{title: section + " wizard", help: help, rows: []row{{label: "Edit this step…", action: func() { m.fieldMenu(work, f, draw) }}}}
		if step > 0 {
			s.rows = append(s.rows, row{label: "Previous step", action: func() { step--; draw() }})
		}
		if step+1 < len(fields) {
			s.rows = append(s.rows, row{label: "Next step", action: func() { step++; draw() }})
		} else {
			s.rows = append(s.rows, row{label: "Review wizard changes", action: func() {
				help := "Only this section is staged. Review & save is still required to write config.json."
				for _, f := range fields {
					help += "\n" + f.Label + ": " + config.Summary(f, work.Value(f))
				}
				m.details(help)
			}}, row{label: "Finish (update draft)", action: func() {
				m.draft = work.Clone()
				m.back()
				m.refreshRows()
			}})
		}
		s.rows = append(s.rows, row{label: "Cancel wizard (discard its edits)", action: m.back})
		m.page = s
	}
	m.push(screen{})
	draw()
}

// resolveTarget also resolves an existing symlinked parent when creating a file.
func resolveTarget(path string) (string, error) {
	path, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	if resolved, e := filepath.EvalSymlinks(path); e == nil {
		return resolved, nil
	} else if !os.IsNotExist(e) {
		return "", e
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path, nil
	}
	resolved, e := resolveTarget(parent)
	if e != nil {
		return "", e
	}
	return filepath.Join(resolved, filepath.Base(path)), nil
}

func (m *Model) credentialState() string {
	if (&auth.Store{Root: m.opt.Home}).HasLogin() {
		return "ChatGPT sign-in available"
	}
	return "Not signed in with ChatGPT"
}
func (m *Model) mcpDiff() string {
	before, after := toMap(m.baseline.Document["mcp_servers"]), toMap(m.draft["mcp_servers"])
	names := map[string]bool{}
	for k := range before {
		names[k] = true
	}
	for k := range after {
		names[k] = true
	}
	order := []string{}
	for k := range names {
		order = append(order, k)
	}
	sort.Strings(order)
	var lines []string
	for _, name := range order {
		old, was := before[name]
		next, now := after[name]
		if config.Equal(old, next) && was == now {
			continue
		}
		label := "Update"
		if !was {
			label = "Add"
		}
		if !now {
			label = "Remove"
		}
		lines = append(lines, label+" server: "+name)
		a, b := toMap(old), toMap(next)
		for _, f := range config.MCPFields {
			if !config.Equal(a[f.Path], b[f.Path]) {
				lines = append(lines, "  "+f.Label+": "+config.Summary(f, a[f.Path])+" → "+config.Summary(f, b[f.Path]))
			}
		}
	}
	return "\n" + strings.Join(lines, "\n")
}

func (m *Model) defaultKeyName() string {
	c, e := m.draft.Config()
	if e != nil {
		return "OPENAI_API_KEY"
	}
	if c.APIKeyEnv != "" && (c.HasOverride("api_key_env") || c.APIKeyEnv != config.Default().APIKeyEnv) {
		return c.APIKeyEnv
	}
	if target, e := catalog.Resolve(c.Provider, c.Model); e == nil && target.KeyEnv != "" {
		return target.KeyEnv
	}
	return "OPENAI_API_KEY"
}
