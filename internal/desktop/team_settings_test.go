package desktop

import (
	"image/png"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTeamSettingsShowTheirNumbers(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old; publishTeam() })
	prefs = defaultSettings()
	a := &App{}
	tt := ui.NewTester(a.teamSettings, 900, 700)
	tt.SetDark(true)
	tt.Frame()
	if path := os.Getenv("TEAM_SETTINGS_PNG"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, tt.Image())
		f.Close()
	}
	for _, label := range []string{"Workers", "Attempts", "Review rounds", "Time limit (minutes)"} {
		if _, ok := tt.Find(label); !ok {
			t.Errorf("no %s field", label)
		}
	}
	// Drawing shows the defaults without writing them into the team.
	if c := prefs.Team; c != nil && (c.Workers != 0 || c.Attempts != 0 || c.Rounds != 0 || c.TimeoutMinutes != 0) {
		t.Fatalf("drawing Settings changed the team's bounds: %+v", c)
	}
}

func TestRoleSettingsPickAnAgentAndModel(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old; publishTeam() })
	prefs = defaultSettings()
	cfg := editTeam()
	cfg.Roles[1].Model = "opus"
	cfg.Roles[2].Agent, cfg.Roles[2].Model = "codex", "gpt-6-sol"
	a := &App{}
	tt := ui.NewTester(a.teamSettings, 900, 1100)
	tt.SetDark(true)
	tt.Frame()
	if path := os.Getenv("ROLE_SETTINGS_PNG"); path != "" {
		f, _ := os.Create(path)
		png.Encode(f, tt.Image())
		f.Close()
	}
	for _, want := range []string{
		`claude "$LARIK_TASK_PROMPT"`,
		`claude --model opus "$LARIK_TASK_PROMPT"`,
		`codex --model gpt-6-sol "$LARIK_TASK_PROMPT"`,
	} {
		if !tt.HasText(want) {
			t.Errorf("no %q", want)
		}
	}
	if _, ok := tt.Find("Agent that plays the role"); !ok {
		t.Error("no agent picker")
	}
}

func TestSavedRolesShowTheirAgent(t *testing.T) {
	p, err := decodeSettings([]byte(`{"team": {"roles": [{"name": "Planner", "handle": "planner", "command": "claude \"$LARIK_TASK_PROMPT\""}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if r := p.Team.Roles[0]; r.Agent != "claude" || r.Command != "" {
		t.Fatalf("the saved role came back as %+v", r)
	}
}
