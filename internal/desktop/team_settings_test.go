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
