package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/catwalk/v3/pkg/catwalk"

	"larik-rook/internal/agent"
	"larik-rook/internal/catalog"
	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
	"larik-rook/internal/setup"
)

// slow answers after a delay or when released, so tests can act while a turn is running.
type slow struct{ release chan struct{} }

func (s *slow) Send(ctx context.Context, _ provider.Request, onText func(string)) (*provider.Response, error) {
	onText("hello ")
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &provider.Response{Reply: "done"}, nil
}
func (s *slow) Text(it provider.Item) (string, string) {
	var m struct{ T, ID string }
	if json.Unmarshal(it, &m) == nil && m.T != "" && m.ID == "" && !strings.HasPrefix(m.T, "[harness]") {
		return "user", m.T
	}
	return "", ""
}
func (s *slow) Shape(provider.Item) provider.Shape { return provider.Shape{Kind: provider.KindOther} }
func (s *slow) User(t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"t": t})
	return b
}
func (s *slow) ToolResult(id, t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"id": id, "t": t})
	return b
}

func newTestModel(t *testing.T) (*model, chan tea.Msg, *slow) {
	t.Helper()
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pr := &slow{release: make(chan struct{})}
	cfg := config.Default()
	cfg.Workdir = t.TempDir()
	a := agent.New(cfg, pr, s, "p")
	m := newModel(context.Background(), Options{Agent: a, Title: "t/m", APIType: "responses"})
	ch := make(chan tea.Msg, 64)
	m.send = func(msg tea.Msg) { ch <- msg }
	m.hook()
	return m, ch, pr
}

func typeEnter(m *model, text string) tea.Cmd {
	m.ta.SetValue(text)
	_, c := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return c
}

func waitFor[T any](t *testing.T, ch chan tea.Msg) T {
	t.Helper()
	for {
		select {
		case msg := <-ch:
			if v, ok := msg.(T); ok {
				return v
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out")
		}
	}
}

func TestInitialPromptStartsTurn(t *testing.T) {
	m, ch, pr := newTestModel(t)
	m.opt.InitialPrompt = "explain this project"
	m.Init()
	defer func() {
		close(pr.release)
		m.Update(waitFor[doneMsg](t, ch))
	}()
	if !m.running || m.ta.Value() != "" {
		t.Fatal("initial prompt should start a turn and leave the input ready for another message")
	}
	if len(m.hist) != 1 || m.hist[0] != "explain this project" {
		t.Fatalf("initial prompt missing from input history: %v", m.hist)
	}
	last := m.blocks[len(m.blocks)-1]
	if last.k != kUser || last.text != "explain this project" {
		t.Fatalf("initial prompt missing from conversation: %+v", last)
	}
	if m.opt.InitialPrompt != "" {
		t.Fatal("initial prompt should be consumed once")
	}
}

func TestSubmitStreamsAndFinishes(t *testing.T) {
	m, ch, pr := newTestModel(t)
	typeEnter(m, "hi")
	if !m.running {
		t.Fatal("should be running")
	}
	m.Update(waitFor[deltaMsg](t, ch))
	if !strings.Contains(m.View().Content, "hello") || !strings.Contains(m.View().Content, "ctrl+c to interrupt") {
		t.Fatal(m.View().Content)
	}
	close(pr.release)
	m.Update(waitFor[doneMsg](t, ch))
	if m.running || m.stream.Len() != 0 {
		t.Fatal("turn should be finished and flushed")
	}
}

func TestTypingWhileRunningIsDeliveredNotLost(t *testing.T) {
	m, ch, pr := newTestModel(t)
	typeEnter(m, "first")
	typeEnter(m, "also this")
	if m.ta.Value() != "" {
		t.Fatal("input should be cleared")
	}
	close(pr.release) // the first call ends with a reply; the queued message must trigger another call
	m.Update(waitFor[doneMsg](t, ch))
	var seen []string
	for _, it := range m.ag.Sess.Items {
		seen = append(seen, string(it))
	}
	if all := strings.Join(seen, "\n"); !strings.Contains(all, "also this") {
		t.Fatalf("queued message was never delivered: %s", all)
	}
}

func TestCtrlCInterrupts(t *testing.T) {
	m, ch, _ := newTestModel(t)
	typeEnter(m, "hi")
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	d := waitFor[doneMsg](t, ch)
	if d.err == nil || !strings.Contains(d.err.Error(), "canceled") {
		t.Fatalf("%v", d.err)
	}
	m.Update(d)
	if m.running {
		t.Fatal("still running")
	}
}

func TestModelSwitchRefusesOtherAPIType(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.opt.Build = func(string) (*setup.Result, error) {
		return &setup.Result{Target: catalog.Target{APIType: catwalk.TypeMessages}}, nil
	}
	m.command("/model anthropic/x")
	if last := m.blocks[len(m.blocks)-1]; last.k != kError || !strings.Contains(last.text, "cannot be carried over") {
		t.Fatalf("expected an error block, got %+v", last)
	}
	if m.opt.Title != "t/m" {
		t.Fatal("title must not change")
	}
}

func TestMeterShowsContext(t *testing.T) {
	m, _, _ := newTestModel(t)
	w := 1000
	m.ag.Cfg.ContextWindow = &w
	m.meta.LastContext = 500
	if got := m.meter(); !strings.Contains(got, "ctx ~50%") || !strings.Contains(got, "t/m") || strings.Contains(got, "\n") {
		t.Fatal(got)
	}
	// Exact counts stay available when the single-row footer uses a compact percentage.
	if got := m.statusDetails(); !strings.Contains(got, "500/1k") {
		t.Fatal(got)
	}
}

func TestLayoutFillsTheScreenExactly(t *testing.T) {
	m, _, _ := newTestModel(t)
	for _, size := range [][2]int{{80, 24}, {120, 40}, {40, 12}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View()
		if got := strings.Count(v.Content, "\n") + 1; got != size[1] {
			t.Fatalf("%v: view is %d lines tall", size, got)
		}
		if !v.AltScreen {
			t.Fatal("the full-screen layout needs the alternate screen")
		}
	}
}

func TestInputBoxGrowsAndMessagesShrink(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	one := m.vp.Height()
	m.ta.SetValue("a\nb\nc")
	m.Update(nil)
	if m.vp.Height() >= one {
		t.Fatalf("message view should shrink when the input grows: %d -> %d", one, m.vp.Height())
	}
	if strings.Count(m.View().Content, "\n")+1 != 24 {
		t.Fatal("still must fill the screen")
	}
}

func TestViewFollowsOutputUnlessScrolledUp(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for i := 0; i < 80; i++ {
		m.add(kInfo, fmt.Sprintf("line %d", i))
	}
	m.Update(nil)
	if !m.vp.AtBottom() || !strings.Contains(m.View().Content, "line 79") {
		t.Fatal("new output should be followed")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if m.vp.AtBottom() || !strings.Contains(m.View().Content, "scrolled up") {
		t.Fatal("pgup should scroll back and say so")
	}
	at := m.vp.YOffset()
	m.add(kInfo, "newer")
	m.Update(nil)
	if m.vp.YOffset() != at {
		t.Fatal("reading older output must not be pulled to the bottom by new output")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	if !m.vp.AtBottom() {
		t.Fatal("paging down should reach the end again")
	}
}

func TestHistoryBrowsingKeepsTheDraft(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.hist, m.hi = []string{"first", "second"}, 2
	m.ta.SetValue("draft")
	up, down := tea.KeyPressMsg{Code: tea.KeyUp}, tea.KeyPressMsg{Code: tea.KeyDown}
	steps := []struct {
		key  tea.KeyPressMsg
		want string
	}{{up, "second"}, {up, "first"}, {up, "first"}, {down, "second"}, {down, "draft"}}
	for i, s := range steps {
		m.Update(s.key)
		if got := m.ta.Value(); got != s.want {
			t.Fatalf("step %d: got %q want %q", i, got, s.want)
		}
	}
}

func TestEnterSendsAndShiftEnterAddsALine(t *testing.T) {
	m, ch, pr := newTestModel(t)
	defer func() { close(pr.release); waitFor[doneMsg](t, ch) }() // let the turn finish before the temp dir goes
	m.ta.SetValue("one")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	if m.ta.LineCount() != 2 || m.running {
		t.Fatalf("shift+enter should insert a newline: lines=%d running=%v", m.ta.LineCount(), m.running)
	}
	m.ta.InsertString("two")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.running || m.ta.Value() != "" {
		t.Fatal("enter should send the whole multi-line message")
	}
	if last := m.blocks[len(m.blocks)-1]; last.k != kUser || last.text != "one\ntwo" {
		t.Fatalf("%+v", last)
	}
}

func TestSentInputIsSavedToHistory(t *testing.T) {
	m, ch, pr := newTestModel(t)
	defer func() { close(pr.release); waitFor[doneMsg](t, ch) }()
	var saved []string
	m.opt.SaveHistory = func(s string) { saved = append(saved, s) }
	typeEnter(m, "remember me")
	if len(saved) != 1 || saved[0] != "remember me" || m.hist[len(m.hist)-1] != "remember me" {
		t.Fatalf("%v %v", saved, m.hist)
	}
}

func TestStartupHintAndTrustCommand(t *testing.T) {
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Workdir = t.TempDir()
	a := agent.New(cfg, &slow{release: make(chan struct{})}, s, "p")
	calls := 0
	m := newModel(context.Background(), Options{Agent: a, Title: "t/m", Startup: "/x/AGENTS.md was found but is not loaded",
		Trust: func() (string, error) {
			if calls++; calls == 2 {
				return "", errors.New("no AGENTS.md found")
			}
			return "trusted /x", nil
		}})
	if !strings.Contains(m.blocks[len(m.blocks)-1].text, "not loaded") {
		t.Fatal("the hint about an untrusted AGENTS.md should be on screen")
	}
	m.command("/trust")
	if last := m.blocks[len(m.blocks)-1]; last.k != kInfo || last.text != "trusted /x" {
		t.Fatalf("%+v", last)
	}
	m.command("/trust")
	if last := m.blocks[len(m.blocks)-1]; last.k != kError {
		t.Fatalf("%+v", last)
	}
}

func press(m *model, k tea.KeyPressMsg) { m.Update(k) }

func typeText(m *model, s string) {
	for _, r := range s {
		press(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestModelPickerFiltersAndSwitches(t *testing.T) {
	m, _, _ := newTestModel(t)
	var built []string
	m.opt.Models = func() []Choice {
		return []Choice{{"openai/gpt-a", "1M ctx"}, {"openai/gpt-b", "1M ctx"}, {"openrouter/x/y", "200k ctx"}}
	}
	m.opt.Build = func(spec string) (*setup.Result, error) {
		built = append(built, spec)
		return &setup.Result{Target: catalog.Target{APIType: catwalk.TypeResponses, ProviderID: "openai"}}, nil
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.command("/model")
	m.Update(nil) // commands run inside Update in the program, which re-lays-out the screen
	if m.pick == nil || len(m.pick.visible()) != 3 {
		t.Fatal("/model with no argument should open the list")
	}
	if strings.Count(m.View().Content, "\n")+1 != 24 || !strings.Contains(m.View().Content, "gpt-a") {
		t.Fatal("the picker must replace the input box and still fill the screen")
	}
	typeText(m, "gpt-b")
	if v := m.pick.visible(); len(v) != 1 || m.pick.all[v[0]].Spec != "openai/gpt-b" {
		t.Fatalf("filter: %v", v)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.pick != nil || len(built) != 1 || built[0] != "openai/gpt-b" {
		t.Fatalf("pick=%v built=%v", m.pick, built)
	}
	if !strings.Contains(m.opt.Title, "gpt-b") && m.opt.Title == "t/m" {
		t.Fatal("the title should follow the switch")
	}
}

func TestPickerMovesAndCancels(t *testing.T) {
	m, _, _ := newTestModel(t)
	var picked []string
	m.pick = &picker{title: "t", all: []Choice{{"a", ""}, {"b", ""}, {"c", ""}},
		onPick: func(c Choice) { picked = append(picked, c.Spec) }}
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyDown}) // past the end: stays on the last
	press(m, tea.KeyPressMsg{Code: tea.KeyUp})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(picked) != 1 || picked[0] != "b" {
		t.Fatalf("%v", picked)
	}
	m.pick = &picker{title: "t", all: []Choice{{"a", ""}}, onPick: func(Choice) { t.Fatal("must not pick") }}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.pick != nil {
		t.Fatal("esc should close the list")
	}
	if m.ta.Value() != "" {
		t.Fatal("keys typed in the picker must not leak into the input")
	}
}

func TestResumePickerResumesTheChosenSession(t *testing.T) {
	m, _, _ := newTestModel(t)
	var resumed []string
	m.opt.Sessions = func() []session.Listed {
		return []session.Listed{{Dir: "/a", Info: session.Info{Title: "first", Updated: time.Now()}},
			{Dir: "/b", Info: session.Info{Title: "second", Updated: time.Now()}}}
	}
	m.opt.Resume = func(l session.Listed) error { resumed = append(resumed, l.Dir); return nil }
	m.command("/resume")
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(resumed) != 1 || resumed[0] != "/b" {
		t.Fatalf("%v", resumed)
	}
}

func TestForkCommand(t *testing.T) {
	m, _, _ := newTestModel(t)
	called := false
	m.opt.Fork = func() error { called = true; return nil }
	m.command("/fork")
	if !called || !strings.Contains(m.blocks[len(m.blocks)-1].text, "forked") {
		t.Fatal("fork should run and say so")
	}
}

func TestSlashListFiltersAndEnterRunsNoArgCommand(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	typeText(m, "/")
	if m.sug == nil || len(m.sug.items) != len(commands) {
		t.Fatalf("a bare / should list every command: %+v", m.sug)
	}
	if v := m.View().Content; !strings.Contains(v, "/undo") || strings.Count(v, "\n")+1 != 24 {
		t.Fatalf("list must show and the screen must stay full height:\n%s", v)
	}
	typeText(m, "fo")
	if len(m.sug.items) != 1 || m.sug.items[0].insert != "/fork" {
		t.Fatalf("filter: %+v", m.sug.items)
	}
	m.opt.Fork = func() error { return nil }
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.ta.Value() != "" || m.sug != nil {
		t.Fatal("enter on a no-argument command should run it")
	}
	if !strings.Contains(m.blocks[len(m.blocks)-1].text, "forked") {
		t.Fatalf("fork did not run: %q", m.blocks[len(m.blocks)-1].text)
	}
}

func TestSlashWithArgumentFillsNameAndTabCompletes(t *testing.T) {
	m, _, _ := newTestModel(t)
	typeText(m, "/res")
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.ta.Value() != "/resume " {
		t.Fatalf("tab: %q", m.ta.Value())
	}
	m.ta.Reset()
	typeText(m, "/mod")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter}) // takes an argument: only fills the name in
	if m.ta.Value() != "/model " || len(m.blocks) != 1 {
		t.Fatalf("enter should wait for the argument: %q", m.ta.Value())
	}
}

func TestEscClosesSuggestionsUntilTheTextChanges(t *testing.T) {
	m, _, _ := newTestModel(t)
	typeText(m, "/he")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.sug != nil {
		t.Fatal("esc should close the list")
	}
	typeText(m, "l")
	if m.sug == nil {
		t.Fatal("typing again should bring it back")
	}
}

func TestModelArgumentSuggestsModels(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.opt.Models = func() []Choice { return []Choice{{"openai/gpt-a", "x"}, {"openai/gpt-b", "y"}} }
	typeText(m, "/model gpt-b")
	if m.sug == nil || len(m.sug.items) != 1 {
		t.Fatalf("%+v", m.sug)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.ta.Value() != "/model openai/gpt-b" {
		t.Fatalf("%q", m.ta.Value())
	}
}

func TestAtCompletesFilesAndFolders(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "src", "deep"), 0o755))
	must(os.MkdirAll(filepath.Join(dir, "node_modules", "x"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "src", "deep", "main.go"), []byte("x"), 0o644))
	must(os.WriteFile(filepath.Join(dir, ".secret"), []byte("x"), 0o644))
	m, _, _ := newTestModel(t)
	m.opt.Cwd = dir
	typeText(m, "look at @")
	var labels []string
	for _, it := range m.sug.items {
		labels = append(labels, it.label)
	}
	if strings.Join(labels, " ") != "src/ README.md" {
		t.Fatalf("top level: folders first, no dotfiles, no node_modules: %v", labels)
	}
	typeText(m, "sr")
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.ta.Value() != "look at @src/" || m.sug == nil || m.sug.items[0].label != "src/deep/" {
		t.Fatalf("a folder keeps completing inside: %q %+v", m.ta.Value(), m.sug)
	}
	m.ta.SetValue("look at @main")
	m.Update(nil)
	if m.sug == nil || m.sug.items[0].insert != "src/deep/main.go" {
		t.Fatalf("a name with no slash searches below: %+v", m.sug)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.ta.Value() != "look at @src/deep/main.go " {
		t.Fatalf("%q", m.ta.Value())
	}
}

func TestBangRunsAShellCommandAndTellsTheModel(t *testing.T) {
	m, ch, _ := newTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	typeText(m, "!")
	if m.sug == nil || !strings.Contains(m.View().Content, "shell command yourself") {
		t.Fatal("! should explain itself")
	}
	typeText(m, "echo hello-from-bang")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.running || !m.bang {
		t.Fatal("the command should be running")
	}
	msg := waitFor[bangMsg](t, ch)
	m.Update(msg)
	if m.running || !strings.Contains(msg.out, "hello-from-bang") || !strings.Contains(msg.out, "[exit 0") {
		t.Fatalf("%+v", msg)
	}
	if !strings.Contains(m.blocks[len(m.blocks)-1].text, "hello-from-bang") {
		t.Fatal("the output should be shown")
	}
}

func TestSkillIsListedAndRunsAsASlashCommand(t *testing.T) {
	m, ch, pr := newTestModel(t)
	m.opt.Skills = func() []Skill {
		return []Skill{{"review", "Review a diff", "/s/review/SKILL.md"}, {"undo", "clashes with a built-in", "/s/undo/SKILL.md"}}
	}
	typeText(m, "/rev")
	if m.sug == nil || len(m.sug.items) != 1 || !strings.Contains(m.sug.items[0].detail, "Review a diff") {
		t.Fatalf("%+v", m.sug)
	}
	typeText(m, "")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter}) // fills "/review " and waits for the task
	if m.ta.Value() != "/review " || m.running {
		t.Fatalf("%q running=%v", m.ta.Value(), m.running)
	}
	typeText(m, "the last commit")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.running {
		t.Fatal("the skill should start a turn")
	}
	close(pr.release)
	waitFor[doneMsg](t, ch) // read the transcript only once the turn is over
	items := m.ag.Sess.Items
	last := string(items[len(items)-2])
	if !strings.Contains(last, "/s/review/SKILL.md") || !strings.Contains(last, "the last commit") {
		t.Fatalf("the model should be told which file to read: %s", last)
	}
	if got := len(m.skills()); got != 1 {
		t.Fatalf("a skill named like a built-in must be dropped, got %d", got)
	}
}

func TestDroppedImagePathBecomesAReference(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "my shot.png")
	os.WriteFile(img, []byte("x"), 0o644)
	m, _, _ := newTestModel(t)
	m.opt.Cwd = dir
	for _, drop := range []string{strings.ReplaceAll(img, " ", `\ `), "'" + img + "'", "file://" + img} {
		m.ta.Reset()
		m.Update(tea.PasteMsg{Content: drop + "\n"})
		if want := `@"` + img + `" `; m.ta.Value() != want {
			t.Fatalf("drop %q gave %q, want %q", drop, m.ta.Value(), want)
		}
	}
	m.ta.Reset()
	m.Update(tea.PasteMsg{Content: "just some text"})
	if m.ta.Value() != "just some text" {
		t.Fatalf("ordinary paste must go through: %q", m.ta.Value())
	}
}

func TestEscEscOpensRewindAndPutsTheMessageBack(t *testing.T) {
	m, ch, pr := newTestModel(t)
	close(pr.release)
	for _, msg := range []string{"first task", "second task"} {
		typeEnter(m, msg)
		waitFor[doneMsg](t, ch)
		m.Update(doneMsg{})
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.pick != nil {
		t.Fatal("one esc only hints")
	}
	if !strings.Contains(m.View().Content, "esc again") {
		t.Fatal("the hint should show")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.pick == nil || len(m.pick.all) != 2 || !strings.Contains(m.pick.all[0].Spec, "second task") {
		t.Fatalf("the list should offer both messages, newest first: %+v", m.pick)
	}
	typeText(m, "first")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.pick != nil || m.ta.Value() != "first task" {
		t.Fatalf("the message should be back in the input: pick=%v value=%q", m.pick, m.ta.Value())
	}
	if n := len(m.ag.Turns()); n != 0 {
		t.Fatalf("both turns are after the cut: %d", n)
	}
}

func TestEscDoesNothingWhileTyping(t *testing.T) {
	m, _, _ := newTestModel(t)
	typeText(m, "abc")
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.pick != nil {
		t.Fatal("esc must not rewind with text in the input")
	}
}

func TestRenameCommand(t *testing.T) {
	m, _, _ := newTestModel(t)
	var got string
	m.opt.Rename = func(s string) error { got = s; m.ag.Sess.Info.Title = s; return nil }
	m.ag.Sess.Info.Title = "old title"
	typeEnter(m, "/rename")
	if m.ta.Value() != "/rename old title" {
		t.Fatalf("a bare /rename should start from the current title: %q", m.ta.Value())
	}
	m.ta.SetValue("/rename better one")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got != "better one" || !strings.Contains(m.blocks[len(m.blocks)-1].text, "better one") {
		t.Fatalf("got %q", got)
	}
}

func TestDeleteAsksFirstAndKeepIsTheDefault(t *testing.T) {
	m, _, _ := newTestModel(t)
	list := []session.Listed{{Dir: "/x/a", Info: session.Info{Title: "alpha", Updated: time.Now()}},
		{Dir: "/x/b", Info: session.Info{Title: "beta", Updated: time.Now()}}}
	var deleted []string
	m.opt.Sessions = func() []session.Listed { return list }
	m.opt.Delete = func(l session.Listed) error { deleted = append(deleted, l.Dir); return nil }
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	typeEnter(m, "/delete")
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter}) // picks the second session
	if m.pick == nil || !strings.Contains(m.pick.title, "beta") || m.pick.all[0].Spec != "keep it" {
		t.Fatalf("a confirmation with keep first: %+v", m.pick)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter}) // enter on the default
	if len(deleted) != 0 {
		t.Fatal("the default must not delete")
	}
	typeEnter(m, "/delete")
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(deleted) != 1 || deleted[0] != "/x/a" {
		t.Fatalf("deleted %v", deleted)
	}
}

func TestAltEscFromTwoMergedEscapesOpensRewind(t *testing.T) {
	m, ch, pr := newTestModel(t)
	close(pr.release)
	typeEnter(m, "only task")
	waitFor[doneMsg](t, ch)
	m.Update(doneMsg{})
	press(m, tea.KeyPressMsg{Code: tea.KeyEscape, Mod: tea.ModAlt})
	if m.pick == nil {
		t.Fatal("alt+esc is two escapes that arrived together")
	}
}

func TestBlurHidesTheCursorAndInputStillWorks(t *testing.T) {
	m, _, _ := newTestModel(t)
	if !m.View().ReportFocus {
		t.Fatal("the program must ask the terminal to report focus")
	}
	m.Update(tea.BlurMsg{})
	if m.ta.Focused() {
		t.Fatal("a blurred window must not keep a blinking cursor")
	}
	typeText(m, "hi") // keys can still arrive in a window reported as unfocused
	if m.ta.Value() != "hi" || !m.ta.Focused() {
		t.Fatalf("input must keep working: %q focused=%v", m.ta.Value(), m.ta.Focused())
	}
	m.Update(tea.BlurMsg{})
	m.Update(tea.FocusMsg{})
	if !m.ta.Focused() {
		t.Fatal("focus should restore the cursor")
	}
}

func TestSessionLineShowsTheModel(t *testing.T) {
	l := session.Listed{Info: session.Info{Title: "fix the bug", Model: "gpt-5", Updated: time.Now()}}
	if got := sessionDetail(l); got != "just now  gpt-5  fix the bug" {
		t.Fatalf("%q", got)
	}
	l.Info.Model = ""
	if got := sessionDetail(l); got != "just now  fix the bug" {
		t.Fatalf("an older session with no model recorded: %q", got)
	}
}

func TestSwitchingModelUpdatesTheSessionRecord(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.opt.Build = func(spec string) (*setup.Result, error) {
		return &setup.Result{Target: catalog.Target{APIType: catwalk.TypeResponses, ProviderID: "openai",
			Model: catwalk.Model{ID: "gpt-b"}}}, nil
	}
	m.ag.Sess.Info.Title, m.ag.Sess.Info.Model = "a task", "gpt-a"
	m.command("/model openai/gpt-b")
	if m.ag.Sess.Info.Model != "gpt-b" {
		t.Fatalf("in memory: %q", m.ag.Sess.Info.Model)
	}
	b, err := os.ReadFile(filepath.Join(m.ag.Sess.Dir, "info.json"))
	if err != nil || !strings.Contains(string(b), `"model":"gpt-b"`) {
		t.Fatalf("it should be saved at once: %v %s", err, b)
	}
}

func TestPermissionRequestIsAskedAndAnswered(t *testing.T) {
	for _, c := range []struct {
		keys []tea.KeyPressMsg
		want bool
	}{
		{[]tea.KeyPressMsg{{Code: tea.KeyEnter}}, true},                       // allow is first
		{[]tea.KeyPressMsg{{Code: tea.KeyDown}, {Code: tea.KeyEnter}}, false}, // deny
		{[]tea.KeyPressMsg{{Code: tea.KeyEscape}}, false},                     // closing denies
	} {
		m, ch, _ := newTestModel(t)
		got := make(chan bool, 1)
		go func() { got <- m.ag.Ev.Permission(context.Background(), "rm -rf\n  build") }()
		m.Update(waitFor[permissionMsg](t, ch))
		if m.pick == nil || !strings.Contains(m.pick.title, "rm -rf build") {
			t.Fatalf("the request must open a list showing the command: %+v", m.pick)
		}
		for _, k := range c.keys {
			press(m, k)
		}
		select {
		case v := <-got:
			if v != c.want {
				t.Fatalf("keys %v: got %v want %v", c.keys, v, c.want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("the agent was never answered")
		}
		if m.pick != nil {
			t.Fatal("the list must close")
		}
	}
}

func TestPermissionRequestsQueueBehindAnOpenListAndEndWithTheTurn(t *testing.T) {
	m, ch, _ := newTestModel(t)
	m.pick = &picker{title: "other", all: []Choice{{"a", ""}}, onPick: func(Choice) {}}
	first, second := make(chan bool, 1), make(chan bool, 1)
	m.Update(permissionMsg{"one", first})
	m.Update(permissionMsg{"two", second})
	if m.pick.title != "other" || len(m.perms) != 2 {
		t.Fatalf("an open list must not be replaced: %q %d", m.pick.title, len(m.perms))
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter}) // closes "other"; the first request opens
	if m.pick == nil || !strings.Contains(m.pick.title, "one") {
		t.Fatalf("%+v", m.pick)
	}
	m.Update(doneMsg{}) // the turn ends: both are denied, the list goes away
	for _, c := range []chan bool{first, second} {
		select {
		case v := <-c:
			if v {
				t.Fatal("a request left open when the turn ends is denied")
			}
		default:
			t.Fatal("no answer")
		}
	}
	if m.pick != nil || len(m.perms) != 0 {
		t.Fatalf("%+v %d", m.pick, len(m.perms))
	}
	_ = ch
}

func TestProviderCommandStartsANewSessionOnTheChosenProvider(t *testing.T) {
	m, _, _ := newTestModel(t)
	var asked []string
	m.opt.Providers = func() []Choice {
		return []Choice{{"agy", "agent (ACP)"}, {"claude-code", "agent (CLI)"}, {"openai", "responses"}}
	}
	m.opt.NewProvider = func(spec string) (*setup.Result, string, error) {
		asked = append(asked, spec)
		if spec == "broken" {
			return nil, "", errors.New("claude was not found on PATH")
		}
		return &setup.Result{Target: catalog.Target{ProviderID: spec, APIType: catwalk.Type("claude-code"),
			Model: catwalk.Model{ID: "default"}}}, "the agent runs its own tools", nil
	}
	m.ta.SetValue("/provider")
	m.command("/provider")
	if m.pick == nil || len(m.pick.all) != 3 || !strings.Contains(m.pick.title, "new session") {
		t.Fatalf("a list of the providers must open: %+v", m.pick)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter}) // claude-code
	if len(asked) != 1 || asked[0] != "claude-code" || m.opt.Title != "claude-code/default" || m.opt.APIType != "claude-code" {
		t.Fatalf("asked=%v title=%q type=%q", asked, m.opt.Title, m.opt.APIType)
	}
	var text []string
	for _, b := range m.blocks {
		text = append(text, b.text)
	}
	if all := strings.Join(text, "\n"); !strings.Contains(all, "new session on claude-code/default") || !strings.Contains(all, "runs its own tools") {
		t.Fatalf("the person must be told: %q", all)
	}
	// A failure leaves everything as it was and says why.
	m.command("/provider broken")
	if m.opt.Title != "claude-code/default" || m.blocks[len(m.blocks)-1].k != kError {
		t.Fatalf("%q %+v", m.opt.Title, m.blocks[len(m.blocks)-1])
	}
	// Not while a turn is running.
	m.running = true
	before := len(asked)
	m.command("/provider openai")
	if len(asked) != before {
		t.Fatal("a running turn must not be left for another provider")
	}
}

func TestMeterShowsACostTheProviderReported(t *testing.T) {
	m, _, _ := newTestModel(t) // no price table
	if strings.Contains(m.meter(), "$") {
		t.Fatalf("no cost to show yet: %s", m.meter())
	}
	m.meta.CostUSD = 0.13
	if got := m.meter(); !strings.Contains(got, "$0.13") {
		t.Fatal(got)
	}
}
