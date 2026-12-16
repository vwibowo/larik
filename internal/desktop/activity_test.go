package desktop

import (
	"testing"
	"time"

	terminalplugin "larik/internal/desktop/plugins/terminal"
	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

func activityPane(id int, program string) *Pane {
	return &Pane{ID: id, SID: "s", instance: &terminalplugin.State{}, info: rex.SessionInfo{Program: program, Shell: "zsh", Dir: "/work"}}
}

func TestActivityGroupsPanesByWhatTheyNeed(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	now := time.Unix(10_000, 0)

	waiting := activityPane(1, "claude")
	waiting.statuses = []rex.ProgramStatus{rec("w", ps.Blocked, "needs your permission to use bash", 9_000)}
	unread := activityPane(2, "codex")
	unread.attention, unread.attentionAt = true, time.Unix(9_990, 0)
	working := activityPane(3, "larik")
	working.statuses = []rex.ProgramStatus{rec("k", ps.Working, "", 9_500)}
	printing := activityPane(4, "make")
	printing.lastData.Store(now.Add(-time.Second).UnixNano())
	done := activityPane(5, "larik")
	done.statuses = []rex.ProgramStatus{rec("d", ps.Done, "tests pass", 8_000)}
	idle := activityPane(6, "zsh")
	idle.info.Idle = true
	quiet := activityPane(7, "vim") // running, but quiet for long
	quiet.lastData.Store(now.Add(-time.Hour).UnixNano())

	t1 := &Tab{ID: 1, Root: &Node{Vertical: false, Ratio: 0.5,
		A: &Node{Pane: waiting}, B: &Node{Pane: unread}}}
	t2 := &Tab{ID: 2, Root: &Node{Ratio: 0.5,
		A: &Node{Ratio: 0.5, A: &Node{Pane: working}, B: &Node{Pane: printing}},
		B: &Node{Ratio: 0.5, A: &Node{Pane: done}, B: &Node{Ratio: 0.5, A: &Node{Pane: idle}, B: &Node{Pane: quiet}}}}}
	for _, tab := range []*Tab{t1, t2} {
		for _, p := range tab.panes() {
			p.Tab = tab
		}
	}
	a := &App{tabs: []*Tab{t1, t2}}

	items := a.activityItems(now)
	var got []string
	var sections []string
	for _, it := range items {
		got = append(got, it.title)
		if it.section != "" {
			sections = append(sections, it.section)
		}
	}
	want := []string{"Claude Code", "Codex", "make", "Larik", "Larik"}
	if len(got) != len(want) {
		t.Fatalf("rows = %q, want %d rows", got, len(want))
	}
	wantSections := []string{"Waiting on you", "Needs a look", "Working", "Done"}
	if len(sections) != len(wantSections) {
		t.Fatalf("sections = %q, want %q", sections, wantSections)
	}
	for i := range wantSections {
		if sections[i] != wantSections[i] {
			t.Errorf("section %d = %q, want %q", i, sections[i], wantSections[i])
		}
	}
	// Working sorts newest first: the pane printing a second ago, then the
	// agent that said it works earlier.
	if items[2].keys != "Tab 2 · now" || items[3].keys != "Tab 2 · 8m" {
		t.Errorf("working rows = %q, %q", items[2].keys, items[3].keys)
	}
	if items[0].detail != "needs your permission to use bash" || items[4].detail != "tests pass" {
		t.Errorf("details = %q, %q", items[0].detail, items[4].detail)
	}

	// The query filters rows, and the first row left heads its group.
	a.paletteQuery = "tests"
	items = a.activityItems(now)
	if len(items) != 1 || items[0].section != "Done" {
		t.Fatalf("filtered = %+v", items)
	}

	// Running a row goes to the pane, unzooming its tab.
	t2.Zoom = working
	a.activityItems(now)[0].run()
	if a.active != 1 || t2.Focus != done || t2.Zoom != nil {
		t.Errorf("active=%d focus=%v zoom=%v", a.active, t2.Focus, t2.Zoom)
	}
}

func TestActivityAge(t *testing.T) {
	now := time.Unix(100_000, 0)
	for at, want := range map[time.Time]string{
		{}:                         "",
		now.Add(-10 * time.Second): "now",
		now.Add(-5 * time.Minute):  "5m",
		now.Add(-3 * time.Hour):    "3h",
		now.Add(-50 * time.Hour):   "2d",
	} {
		if got := activityAge(now, at); got != want {
			t.Errorf("activityAge(%v) = %q, want %q", now.Sub(at), got, want)
		}
	}
}
