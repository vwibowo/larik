package tui

import (
	"fmt"
	"strings"

	"larik/internal/config"
)

// quick is a slash command that changes one saved setting without opening /config: /sandbox, /env, /approvals.
// It writes config.json the way /config does (validation, lock, conflict check) and says what needs a restart.
type quick struct {
	// words maps what the person types to the stored value; the first spelling of each value is the one shown.
	words map[string]any
	order []string
}

func (q quick) value(word string) (any, bool) { v, ok := q.words[strings.ToLower(word)]; return v, ok }

var (
	sandboxWords = quick{order: []string{"on", "off"}, words: map[string]any{"on": "project", "off": "off", "project": "project"}}
	networkWords = quick{order: []string{"all", "local", "none"}, words: map[string]any{"all": "all", "local": "local", "none": "none"}}
	envWords     = quick{order: []string{"inherit", "filter", "clean"}, words: map[string]any{"inherit": "inherit", "filter": "filter", "clean": "clean"}}
	claudeWords  = quick{order: []string{"match", "ask", "allow", "deny"}, words: map[string]any{"match": "rook", "rook": "rook", "ask": "ask", "allow": "allow", "deny": "deny"}}
	acpWords     = quick{order: []string{"ask", "allow", "deny"}, words: map[string]any{"ask": "ask", "allow": "allow", "deny": "deny"}}
)

// savedDocument is config.json as it is now, for reading what is saved and as the baseline of the next save.
func (m *model) savedDocument() (config.Snapshot, string, error) {
	if m.opt.Config == nil {
		return config.Snapshot{}, "", fmt.Errorf("configuration is not available in this embedding")
	}
	home := m.opt.Config.Home
	if home == "" {
		home = config.Home()
	}
	snap, err := config.Read(home)
	return snap, home, err
}

// savedValue is the saved (or default) value of one setting, as the word the person would type.
func (m *model) savedWord(path string, q quick) string {
	snap, _, err := m.savedDocument()
	if err != nil {
		return "?"
	}
	f, ok := config.Find(path)
	if !ok {
		return "?"
	}
	v := config.Canonical(path, snap.Document.Value(f))
	for _, w := range q.order {
		if config.Equal(q.words[w], v) {
			return w
		}
	}
	return fmt.Sprint(v)
}

// saveSetting stores one setting. A value equal to the default removes the override, as /config does, so
// config.json keeps only what was chosen.
func (m *model) saveSetting(path string, value any) error {
	snap, home, err := m.savedDocument()
	if err != nil {
		return err
	}
	doc := snap.Document.Clone()
	if f, ok := config.Find(path); ok && config.Equal(config.DefaultsDocument().Value(f), value) {
		doc.Remove(path)
	} else {
		doc.Set(path, value)
	}
	// An agent that runs its own tools cannot be confined by larik's sandbox; starting with it would be
	// refused. Say so now rather than leave a config that stops the next launch.
	if cfg, e := doc.Config(); e == nil {
		cfg.APIType = m.opt.APIType
		agent := cfg.APIType == "claude-code" || cfg.APIType == "acp"
		if agent && cfg.Sandbox.Mode == "project" && !cfg.Sandbox.AllowAgents && !cfg.ClaudeSandboxed() {
			return fmt.Errorf("not saved: %s runs its own tools, so larik cannot start it with the sandbox on under that setting. "+
				"For Claude Code use /approvals match; otherwise set sandbox.allow_agents in /config", m.opt.Title)
		}
	}
	if _, err := config.Save(home, snap, doc); err != nil {
		return err
	}
	m.updateConfigRestart(doc)
	return nil
}

// quickSet runs /sandbox, /env and /approvals. Without an argument it shows the current value and the choices.
func (m *model) quickSet(f []string) {
	say := func(s string) { m.add(kInfo, s) }
	fail := func(s string) { m.add(kError, s) }
	if m.opt.Config == nil {
		fail("Configuration is not available in this embedding.")
		return
	}
	name, args := f[0], f[1:]
	// apply saves one setting and reports it together with what it means and when it takes effect.
	apply := func(path string, q quick, word, label, note string) {
		v, ok := q.value(word)
		if !ok {
			fail(fmt.Sprintf("%s: use %s", name, strings.Join(q.order, " | ")))
			return
		}
		before := m.savedWord(path, q)
		if err := m.saveSetting(path, v); err != nil {
			fail(err.Error())
			return
		}
		after := m.savedWord(path, q)
		msg := label + ": " + after
		if before == after {
			msg += " (already saved)"
		} else {
			msg += " (was " + before + ")"
		}
		msg += " · saved to config.json · takes effect after restart"
		if note != "" {
			msg += "\n" + note
		}
		say(msg)
	}
	switch name {
	case "/sandbox":
		running := "off"
		if m.shellPolicy.Mode == "project" {
			running = "on"
		}
		network := m.shellPolicy.Network
		if network == "" {
			network = "all"
		}
		switch {
		case len(args) == 0:
			say(fmt.Sprintf("sandbox: %s (running) · saved %s · network %s (running) · saved %s\n"+
				"/sandbox on | off     limit model shell commands to the project (macOS)\n"+
				"/sandbox network all | local | none\n"+
				"Saved to config.json; takes effect after restart. Your !commands are never confined.",
				running, m.savedWord("sandbox.mode", sandboxWords), network, m.savedWord("sandbox.network", networkWords)))
		case strings.EqualFold(args[0], "network") && len(args) == 2:
			apply("sandbox.network", networkWords, args[1], "sandbox network", "Applies only while the sandbox is on.")
		case len(args) == 1:
			note := ""
			if strings.EqualFold(args[0], "off") {
				note = "Model shell commands will run with your full permissions."
			}
			apply("sandbox.mode", sandboxWords, args[0], "sandbox", note)
		default:
			fail("usage: /sandbox [on | off | network all | local | none]")
		}
	case "/env":
		if len(args) == 0 {
			say(fmt.Sprintf("command environment: %s (running) · saved %s\n"+
				"/env inherit | filter | clean\n"+
				"  inherit  commands see every exported variable, secrets included\n"+
				"  filter   drops variables that look like keys, tokens or passwords\n"+
				"  clean    only the basics (PATH, HOME, …)\n"+
				"Saved to config.json; takes effect after restart.",
				m.shellPolicy.Environment, m.savedWord("bash_env.mode", envWords)))
			return
		}
		if len(args) != 1 {
			fail("usage: /env [inherit | filter | clean]")
			return
		}
		note := ""
		if strings.EqualFold(args[0], "inherit") {
			note = "Commands will see every exported variable, including secrets."
		}
		apply("bash_env.mode", envWords, args[0], "command environment", note)
	case "/approvals":
		path, q, running := "claude.permission", claudeWords, m.runtime.Permission
		if m.runtime.Policy == "rook" {
			running = "match"
		}
		switch m.opt.APIType {
		case "claude-code":
		case "acp":
			path, q = "acp.permission", acpWords
		default:
			fail("/approvals is for agents that run their own tools (claude-code, agy). " + m.opt.Title +
				" runs commands itself under /sandbox.")
			return
		}
		if len(args) == 0 {
			choices := "/approvals ask | allow | deny"
			if path == "claude.permission" {
				choices = "/approvals match | ask | allow | deny\n  match  follow /sandbox: everything approved with it off; with it on, Bash is sandboxed and project edits accepted"
			}
			say(fmt.Sprintf("approvals for %s: %s (running) · saved %s\n%s\nask = you are asked · allow = everything approved · deny = nothing runs\n"+
				"Saved to config.json; takes effect after restart.", m.opt.Title, running, m.savedWord(path, q), choices))
			return
		}
		if len(args) != 1 {
			fail("usage: /approvals [" + strings.Join(q.order, " | ") + "]")
			return
		}
		note := ""
		if strings.EqualFold(args[0], "allow") {
			note = "Every request the agent makes will be approved."
		}
		apply(path, q, args[0], "approvals", note)
	}
}

// updateConfigRestart keeps the footer and status inspector in sync after a save.
func (m *model) updateConfigRestart(doc config.Document) {
	m.configRestart = config.NeedsRestart(m.configBase, doc)
	m.restartFields = nil
	for _, p := range config.Changed(m.configBase, doc) {
		if f, ok := config.Find(p); ok && f.Effect == config.Restart {
			m.restartFields = append(m.restartFields, p)
		}
	}
}
