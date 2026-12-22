package team

import (
	"strings"
	"testing"
)

func TestLaunchBuildsEachAgentsCommand(t *testing.T) {
	for _, c := range []struct {
		role Role
		want string
		env  []string
	}{
		{Role{Agent: "claude"}, `claude "$LARIK_TASK_PROMPT"`, nil},
		{Role{Agent: "larik", Model: "gpt-5.5"}, `larik --model "$LARIK_TASK_MODEL" --prompt "$LARIK_TASK_PROMPT"`, []string{"LARIK_TASK_MODEL=gpt-5.5"}},
		{Role{Agent: "claude", Model: "opus", Args: "--permission-mode acceptEdits"},
			`claude --model "$LARIK_TASK_MODEL" --permission-mode acceptEdits "$LARIK_TASK_PROMPT"`, []string{"LARIK_TASK_MODEL=opus"}},
		{Role{Agent: "codex", Model: "gpt-6-sol"}, `codex --model "$LARIK_TASK_MODEL" "$LARIK_TASK_PROMPT"`, []string{"LARIK_TASK_MODEL=gpt-6-sol"}},
		{Role{Agent: "gemini"}, `gemini --prompt-interactive "$LARIK_TASK_PROMPT"`, nil},
		{Role{Agent: "opencode", Model: "anthropic/claude-opus-5-5"}, `opencode --prompt "$LARIK_TASK_PROMPT"`,
			[]string{"LARIK_TASK_MODEL=anthropic/claude-opus-5-5", `OPENCODE_CONFIG_CONTENT={"model":"anthropic/claude-opus-5-5"}`}},
		{Role{Agent: CustomAgent, Command: `aider --message "$LARIK_TASK_PROMPT"`, Model: "x"}, `aider --message "$LARIK_TASK_PROMPT"`, []string{"LARIK_TASK_MODEL=x"}},
		// A role saved with only a command plays it.
		{Role{Command: "my-agent"}, "my-agent", nil},
	} {
		got, env := c.role.Launch()
		if got != c.want || strings.Join(env, "|") != strings.Join(c.env, "|") {
			t.Errorf("%+v:\n got %s %v\nwant %s %v", c.role, got, env, c.want, c.env)
		}
	}
}

func TestOldCommandsBecomeAgents(t *testing.T) {
	cfg := Config{Roles: []Role{
		{Name: "A", Handle: "a", Command: `claude "$LARIK_TASK_PROMPT"`},
		{Name: "B", Handle: "b", Command: `aider "$LARIK_TASK_PROMPT"`},
		{Name: "C", Handle: "c", Agent: "codex", Command: "stale"},
	}}.Normalized()
	if r := cfg.Roles[0]; r.Agent != "claude" || r.Command != "" {
		t.Errorf("legacy claude: %+v", r)
	}
	if r := cfg.Roles[1]; r.AgentID() != CustomAgent || r.Command == "" {
		t.Errorf("other command: %+v", r)
	}
	if r := cfg.Roles[2]; r.Command != "" {
		t.Errorf("a named agent kept a command: %+v", r)
	}
}

func TestRoleAgentValidation(t *testing.T) {
	ok := Role{Name: "E", Handle: "e", Agent: "claude", Model: "claude-opus-5-5[1m]"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Role{
		{Name: "E", Handle: "e", Agent: "cursor"},
		{Name: "E", Handle: "e", Agent: "claude", Model: "opus; rm -rf ~"},
		{Name: "E", Handle: "e", Agent: "claude", Args: "a\nb"},
		{Name: "E", Handle: "e", Agent: CustomAgent},
	} {
		if r.Validate() == nil {
			t.Errorf("%+v is valid", r)
		}
	}
}

func TestATaskRunsItsRolesAgentAndModel(t *testing.T) {
	rg := newRig(t, func(c *Config) {
		r, _ := c.Role("planner")
		for i := range c.Roles {
			if c.Roles[i].Handle == r.Handle {
				c.Roles[i].Agent, c.Roles[i].Model = "codex", "gpt-6-sol"
			}
		}
	})
	rg.add(t, "planner", t.TempDir(), "plan it")
	rg.d.Tick()
	spec := rg.r.specs["s1"]
	if spec.Run != `codex --model "$LARIK_TASK_MODEL" "$LARIK_TASK_PROMPT"` {
		t.Fatalf("run %q", spec.Run)
	}
	if !strings.Contains(strings.Join(spec.Env, "\n"), "LARIK_TASK_MODEL=gpt-6-sol") {
		t.Fatalf("env %v", spec.Env)
	}
}
