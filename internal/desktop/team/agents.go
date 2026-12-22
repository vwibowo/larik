package team

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Agent is a CLI coding agent a role can be played by: how Desktop starts
// it with a task and, if one is chosen, a model.
type Agent struct {
	// ID is how a role names it, as "claude"; Name how it shows.
	ID, Name string
	// Models are suggested in Settings; any other the agent takes works
	// too. ModelHint shows in an empty model field.
	Models    []string
	ModelHint string
}

// CustomAgent is a role's own command line, for an agent Desktop doesn't
// know.
const CustomAgent = "custom"

// Agents are the CLI agents Desktop knows how to start.
var Agents = []Agent{
	{ID: "larik", Name: "Larik", ModelHint: "a model of its saved provider"},
	{ID: "claude", Name: "Claude Code", ModelHint: "its default",
		Models: []string{"opus", "sonnet", "haiku", "fable", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-2"}},
	{ID: "codex", Name: "Codex", ModelHint: "its default",
		Models: []string{"gpt-6-astra", "gpt-6-sol", "gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5"}},
	{ID: "gemini", Name: "Gemini CLI", ModelHint: "its default",
		Models: []string{"gemini-3.8-flash", "gemini-3.1-pro-preview"}},
	{ID: "opencode", Name: "OpenCode", ModelHint: "provider/model, as in opencode models"},
	{ID: CustomAgent, Name: "Custom command"},
}

// AgentFor is the agent of id.
func AgentFor(id string) (Agent, bool) {
	for _, a := range Agents {
		if a.ID == id {
			return a, true
		}
	}
	return Agent{}, false
}

// A model and extra arguments as roles may give them. A model reaches the
// agent through $LARIK_TASK_MODEL, never as shell text.
var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@#\[\]+-]{0,127}$`)

const maxArgs = 1 << 10

// AgentID is the agent that plays the role. A role saved before roles
// named agents, with only a command, plays its command.
func (r Role) AgentID() string {
	if r.Agent != "" {
		return r.Agent
	}
	if strings.TrimSpace(r.Command) != "" {
		return CustomAgent
	}
	return "claude"
}

// Launch is the command line that starts the role's agent with its task,
// which it finds in $LARIK_TASK_PROMPT, and the environment it adds.
func (r Role) Launch() (command string, env []string) {
	agent := r.AgentID()
	if r.Model != "" {
		env = append(env, "LARIK_TASK_MODEL="+r.Model)
	}
	if agent == CustomAgent {
		return r.Command, env
	}
	model := ""
	if r.Model != "" {
		model = ` --model "$LARIK_TASK_MODEL"`
	}
	args := ""
	if a := strings.TrimSpace(r.Args); a != "" {
		args = " " + a
	}
	switch agent {
	case "larik":
		command = "larik" + model + args + ` --prompt "$LARIK_TASK_PROMPT"`
	case "codex":
		command = "codex" + model + args + ` "$LARIK_TASK_PROMPT"`
	case "gemini":
		command = "gemini" + model + args + ` --prompt-interactive "$LARIK_TASK_PROMPT"`
	case "opencode":
		// OpenCode's interface takes its model from configuration.
		if r.Model != "" {
			conf, _ := json.Marshal(map[string]string{"model": r.Model})
			env = append(env, "OPENCODE_CONFIG_CONTENT="+string(conf))
		}
		command = "opencode" + args + ` --prompt "$LARIK_TASK_PROMPT"`
	default:
		command = "claude" + model + args + ` "$LARIK_TASK_PROMPT"`
	}
	return command, env
}

// legacyCommands are the commands roles had before they named agents,
// which name an agent now.
var legacyCommands = map[string]string{
	`claude "$LARIK_TASK_PROMPT"`: "claude",
	`codex "$LARIK_TASK_PROMPT"`:  "codex",
}

// normalized names the agent of a role saved with one of the commands the
// team started with.
func (r Role) normalized() Role {
	if r.Agent == "" {
		if id, ok := legacyCommands[strings.TrimSpace(r.Command)]; ok {
			r.Agent, r.Command = id, ""
		}
	}
	if r.Agent != CustomAgent && r.Agent != "" {
		r.Command = ""
	}
	return r
}

// UpgradeRoles names the agent of the roles saved with one of the
// commands the team started with, as Settings shows them.
func (c *Config) UpgradeRoles() {
	for i := range c.Roles {
		c.Roles[i] = c.Roles[i].normalized()
	}
}

// validateAgent tells what is wrong with how a role names its agent.
func (r Role) validateAgent() error {
	agent := r.AgentID()
	if _, ok := AgentFor(agent); !ok {
		return fmt.Errorf("role %s: unknown agent %q; use claude, codex, gemini, opencode or custom", r.Handle, agent)
	}
	switch {
	case r.Model != "" && !modelRe.MatchString(r.Model):
		return fmt.Errorf("role %s: model %q: use letters, digits and . _ : / @ # [ ] + -", r.Handle, r.Model)
	case len(r.Args) > maxArgs:
		return fmt.Errorf("role %s: extra arguments exceed 1 KiB", r.Handle)
	case strings.ContainsAny(r.Args, "\x00\n\r"):
		return fmt.Errorf("role %s: extra arguments must be one line", r.Handle)
	case agent == CustomAgent && strings.TrimSpace(r.Command) == "":
		return fmt.Errorf("role %s needs a command", r.Handle)
	}
	return nil
}
