package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/team"
)

func TestFindMention(t *testing.T) {
	cfg := team.DefaultConfig()
	for draft, want := range map[string]string{
		"@engineer bump it":           "engineer",
		"bump it @techlead":           "techlead",
		"bump it, @Engineer.":         "engineer",
		"ask @planner then @techlead": "planner",
		"bump @types/node":            "",
		"mail a@engineer.com":         "",
		"bump it":                     "",
		"thanks @nobody, bump it":     "",
	} {
		got, _, _, err := findMention(draft, cfg)
		if err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", draft, got, err, want)
		}
	}
	if _, _, _, err := findMention("@ghost haunt", cfg); err == nil {
		t.Error("a first word naming no role is no error")
	}
}

func TestParseDraftTakesAMentionAnywhere(t *testing.T) {
	cfg := team.DefaultConfig()
	role, title, instructions, err := parseDraft("upgrade the deps @engineer, then run the tests", cfg)
	if err != nil || role != "engineer" || title != "upgrade the deps, then run the tests" {
		t.Fatalf("%q %q %v", role, title, err)
	}
	if instructions != title {
		t.Fatalf("instructions %q", instructions)
	}
	if _, _, _, err := parseDraft("@engineer", cfg); err == nil {
		t.Fatal("a mention alone makes a task")
	}
}

func TestWithoutMention(t *testing.T) {
	for _, c := range [][2]string{
		{"@engineer, fix it", "fix it"},
		{"fix it @engineer", "fix it"},
		{"fix it @engineer, then test", "fix it, then test"},
		{"fix @engineer the build", "fix the build"},
	} {
		h, start, end, _ := findMention(c[0], team.DefaultConfig())
		if got := withoutMention(c[0], start, end); h == "" || got != c[1] {
			t.Errorf("%q = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestMentionAt(t *testing.T) {
	for _, c := range []struct {
		text  string
		caret int
		from  int
		query string
		ok    bool
	}{
		{"@", 1, 0, "", true},
		{"@eng", 4, 0, "eng", true},
		{"fix @Te", 7, 4, "te", true},
		{"fix @te later", 7, 4, "te", true},
		{"a@b", 3, 0, "", false},
		{"fix it", 6, 0, "", false},
		{"@eng x", 6, 0, "", false},
	} {
		from, query, ok := mentionAt([]rune(c.text), c.caret)
		if ok != c.ok || ok && (from != c.from || query != c.query) {
			t.Errorf("%q@%d = %d %q %v", c.text, c.caret, from, query, ok)
		}
	}
}

func TestMentionMatches(t *testing.T) {
	cfg := team.DefaultConfig()
	if m := mentionMatches(cfg, ""); len(m) != 3 {
		t.Fatalf("all roles for @: %d", len(m))
	}
	// "tech" starts the tech lead's handle; "lead" is inside it.
	if m := mentionMatches(cfg, "lead"); len(m) != 1 || m[0].Handle != "techlead" {
		t.Fatalf("lead: %+v", m)
	}
	if m := mentionMatches(cfg, "zz"); len(m) != 0 {
		t.Fatalf("zz: %+v", m)
	}
}

// composerTester renders the Task Board with its task line focused.
func composerTester(t *testing.T) (*App, *ui.Tester, func() string) {
	t.Helper()
	a := &App{team: testTeam(t)}
	tab := a.newTab(t.TempDir())
	p := tab.Focus
	a.startTasks(p, nil)
	tt := ui.NewTester(func(c *ui.Context) { a.tasksView(c, &lightColors, tab, p) }, 900, 600)
	tt.Frame()
	return a, tt, func() string { return p.tasksState().Draft }
}

func TestTypingAtOffersTheTeam(t *testing.T) {
	a, tt, draft := composerTester(t)
	tt.Type("upgrade it @")
	tt.Frame()
	for _, h := range []string{"Planner", "Engineer", "Tech Lead"} {
		if !tt.HasText(h) {
			t.Fatalf("the list lacks %s: %v", h, tt.Texts())
		}
	}
	tt.Type("en")
	tt.Frame()
	if tt.HasText("Tech Lead") {
		t.Fatal("the list still offers the tech lead for @en")
	}
	// Enter takes the role, and does not add the task.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := draft(); got != "upgrade it @engineer " {
		t.Fatalf("draft %q", got)
	}
	if n := len(a.team.Board().Snapshot()); n != 0 {
		t.Fatalf("Enter added %d tasks while choosing", n)
	}
	if tt.HasText("changes code on a branch") {
		t.Fatal("the list stays after choosing")
	}
	// With the role chosen, Enter adds the task.
	tt.Type("now")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tasks := a.team.Board().Snapshot()
	if len(tasks) != 1 || tasks[0].Role != "engineer" || tasks[0].Title != "upgrade it now" {
		t.Fatalf("tasks %+v", tasks)
	}
}

func TestArrowsAndTabChooseARole(t *testing.T) {
	_, tt, draft := composerTester(t)
	tt.Type("@")
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if got := draft(); got != "@techlead " {
		t.Fatalf("draft %q", got)
	}
	// Escape closes the list until the text changes.
	tt.Type("@p")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText("plans and adds tasks") {
		t.Fatal("Escape left the list open")
	}
}

func TestClickingARoleOrAChipAssignsIt(t *testing.T) {
	_, tt, draft := composerTester(t)
	tt.Type("fix the build @")
	tt.Frame()
	if err := tt.Click("Assign to @techlead"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := draft(); got != "fix the build @techlead " {
		t.Fatalf("draft %q", got)
	}
	// A chip puts its role in place of the one named.
	if err := tt.Click("Assign to @engineer"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := draft(); got != "fix the build @engineer " {
		t.Fatalf("draft %q", got)
	}
}
