package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/sandbox"
	"larik-rook/internal/session"
	"larik-rook/internal/snapshots"
)

// fake scripts model replies: each Send pops the next response.
type fake struct {
	script []*provider.Response
	seen   [][]provider.Item
}

func (f *fake) Send(_ context.Context, r provider.Request, _ func(string)) (*provider.Response, error) {
	f.seen = append(f.seen, append([]provider.Item(nil), r.Items...))
	next := f.script[0]
	f.script = f.script[1:]
	return next, nil
}
func (f *fake) User(t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": "user", "text": t})
	return b
}
func (f *fake) ToolResult(id, t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": "tool", "id": id, "text": t})
	return b
}

func TestLoopRunsBashAndAppendsMeter(t *testing.T) {
	dir := t.TempDir()
	s, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{script: []*provider.Response{
		{Items: []provider.Item{json.RawMessage(`{"role":"assistant","call":"c1"}`)},
			Calls: []provider.Call{{ID: "c1", Name: "bash", Arguments: `{"command":"echo hi","description":"Print hi"}`}},
			Usage: provider.Usage{Input: 100, Output: 5}},
		{Reply: "done", Usage: provider.Usage{Input: 150, Output: 2}},
	}}
	cfg := config.Default()
	cfg.Workdir = dir
	a := New(cfg, f, s, "prompt")
	reply, err := a.Submit(context.Background(), "go")
	if err != nil || reply != "done" {
		t.Fatalf("reply=%q err=%v", reply, err)
	}
	var tool, meter bool
	for _, it := range s.Items {
		str := string(it)
		tool = tool || (strings.Contains(str, `"tool"`) && strings.Contains(str, "hi\\n[exit 0"))
		meter = meter || strings.Contains(str, "[harness] turn 1 | context 100 tokens")
	}
	if !tool || !meter {
		t.Fatalf("tool=%v meter=%v items=%q", tool, meter, s.Items)
	}
}

// flaky fails with the scripted errors first, then answers.
type flaky struct {
	fake
	errs []error
}

func (f *flaky) Send(ctx context.Context, r provider.Request, t func(string)) (*provider.Response, error) {
	if len(f.errs) > 0 {
		e := f.errs[0]
		f.errs = f.errs[1:]
		return nil, e
	}
	return f.fake.Send(ctx, r, t)
}

func newAgent(t *testing.T, p provider.Provider) (*Agent, *int) {
	t.Helper()
	s, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Workdir = t.TempDir()
	a := New(cfg, p, s, "p")
	sleeps := 0
	a.Sleep = func(context.Context, time.Duration) error { sleeps++; return nil }
	return a, &sleeps
}

func TestRetriesTransientStatusThenSucceeds(t *testing.T) {
	f := &flaky{errs: []error{&provider.Error{Status: 503, Body: `{}`}, &provider.Error{Status: 429, Body: `{}`}},
		fake: fake{script: []*provider.Response{{Reply: "ok"}}}}
	a, sleeps := newAgent(t, f)
	var notices int
	a.Ev.Retry = func(int, time.Duration, string) { notices++ }
	reply, err := a.Submit(context.Background(), "x")
	if err != nil || reply != "ok" || *sleeps != 2 || notices != 2 {
		t.Fatalf("%q %v sleeps=%d notices=%d", reply, err, *sleeps, notices)
	}
}

func TestDoesNotRetryQuotaOrAuth(t *testing.T) {
	for _, e := range []*provider.Error{
		{Status: 429, Body: `{"error":{"code":"insufficient_quota"}}`},
		{Status: 400, Body: `{"error":{"message":"bad"}}`},
	} {
		a, sleeps := newAgent(t, &flaky{errs: []error{e}})
		if _, err := a.Submit(context.Background(), "x"); err == nil || *sleeps != 0 {
			t.Fatalf("%v sleeps=%d", err, *sleeps)
		}
	}
}

func TestGivesUpAfterMaxRetries(t *testing.T) {
	errs := make([]error, 10)
	for i := range errs {
		errs[i] = &provider.Error{Status: 500, Body: `{}`}
	}
	a, sleeps := newAgent(t, &flaky{errs: errs})
	if _, err := a.Submit(context.Background(), "x"); err == nil || *sleeps != a.Cfg.RequestMaxRetries {
		t.Fatalf("%v sleeps=%d", err, *sleeps)
	}
}

func TestContextFull(t *testing.T) {
	a, _ := newAgent(t, &flaky{errs: []error{&provider.Error{Status: 400,
		Body: `{"error":{"code":"context_length_exceeded","message":"too long"}}`}}})
	if _, err := a.Submit(context.Background(), "x"); !errors.Is(err, ErrContextFull) {
		t.Fatal(err)
	}
}

func TestEmptyRepliesGiveUpAfterThree(t *testing.T) {
	f := &fake{script: []*provider.Response{{}, {}, {}}}
	a, _ := newAgent(t, f)
	if _, err := a.Submit(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "3 consecutive") {
		t.Fatal(err)
	}
}

func TestRevertsRejectedTranscriptEdit(t *testing.T) {
	f := &flaky{fake: fake{script: []*provider.Response{{Reply: "ok"}}}}
	a, _ := newAgent(t, f)
	if _, err := a.Submit(context.Background(), "first"); err != nil { // writes transcript + last_good
		t.Fatal(err)
	}
	good := len(a.Sess.Items)
	// The model "edits" the file into garbage-but-valid JSON, then the API rejects it with 400.
	path := a.Sess.Dir + "/transcript.json"
	if err := os.WriteFile(path, []byte(`{"items":[{"role":"user","text":"edited"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.errs = []error{&provider.Error{Status: 400, Body: `{"error":{"message":"invalid input"}}`}}
	f.script = []*provider.Response{{Reply: "recovered"}}
	reply, err := a.Submit(context.Background(), "second")
	if err != nil || reply != "recovered" {
		t.Fatalf("%q %v", reply, err)
	}
	var sawNote bool
	for _, it := range a.Sess.Items {
		sawNote = sawNote || strings.Contains(string(it), "last accepted one was restored")
	}
	if !sawNote || len(a.Sess.Items) < good {
		t.Fatalf("note=%v items=%d good=%d", sawNote, len(a.Sess.Items), good)
	}
}

func TestInterruptLeavesPairedToolResults(t *testing.T) {
	f := &fake{script: []*provider.Response{{
		Items: []provider.Item{json.RawMessage(`{"role":"assistant"}`)},
		Calls: []provider.Call{{ID: "a", Name: "bash", Arguments: `{"command":"sleep 30","description":"wait"}`},
			{ID: "b", Name: "bash", Arguments: `{"command":"echo never","description":"x"}`}}}}}
	a, _ := newAgent(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	a.Ev.ToolStart = func(string, string) { go func() { time.Sleep(100 * time.Millisecond); cancel() }() }
	if _, err := a.Submit(ctx, "go"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var results int
	for _, it := range a.Sess.Items {
		if strings.Contains(string(it), `"role":"tool"`) {
			results++
		}
	}
	if results != 2 {
		t.Fatalf("want a result for both calls, got %d", results)
	}
}

func (f *fake) Text(provider.Item) (string, string) { return "", "" }

// snap records the order of events; Checkpoint is slow, so a command that did not wait would run first.
type snap struct {
	mu     sync.Mutex
	events []string
}

func (s *snap) add(e string) { s.mu.Lock(); s.events = append(s.events, e); s.mu.Unlock() }
func (s *snap) CheckpointContext(_ context.Context, label string) (string, error) {
	time.Sleep(300 * time.Millisecond)
	s.add("checkpoint:" + label)
	return "c1", nil
}
func (s *snap) FinishContext(_ context.Context, c string) error { s.add("finish:" + c); return nil }

func TestCommandWaitsForCheckpointAndTurnIsFinished(t *testing.T) {
	f := &fake{script: []*provider.Response{
		{Calls: []provider.Call{{ID: "a", Name: "bash", Arguments: `{"command":"true","description":"x"}`}}},
		{Reply: "ok"}}}
	a, _ := newAgent(t, f)
	sn := &snap{}
	a.Snap = sn
	a.Ev.ToolStart = func(string, string) { sn.add("command") }
	if _, err := a.Submit(context.Background(), "do it"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sn.events, ","); got != "checkpoint:do it,command,finish:c1" {
		t.Fatal(got)
	}
	if a.Sess.Info.Title != "do it" {
		t.Fatalf("title %q", a.Sess.Info.Title)
	}
}

func TestFinishRunsAfterInterrupt(t *testing.T) {
	f := &flaky{errs: []error{context.Canceled}}
	a, _ := newAgent(t, f)
	sn := &snap{}
	a.Snap = sn
	_, _ = a.Submit(context.Background(), "x")
	if got := strings.Join(sn.events, ","); !strings.HasSuffix(got, "finish:c1") {
		t.Fatal(got)
	}
}
func TestAlreadyCancelledSubmitDoesNotStartSnapshot(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	sn := &snap{}
	a.Snap = sn
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := a.Submit(ctx, "x"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if len(sn.events) != 0 {
		t.Fatal("started snapshot after cancellation")
	}
}

func TestNoteIsDeliveredBeforeNextCall(t *testing.T) {
	f := &fake{script: []*provider.Response{{Reply: "ok"}}}
	a, _ := newAgent(t, f)
	a.Note("[harness] files were restored")
	if _, err := a.Submit(context.Background(), "next"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(f.seen[0][len(f.seen[0])-1]), "files were restored") {
		t.Fatalf("%q", f.seen[0])
	}
}

func (f *fake) Shape(it provider.Item) provider.Shape {
	var m struct{ Role, ID, Call string }
	_ = json.Unmarshal(it, &m)
	switch m.Role {
	case "user":
		return provider.Shape{Kind: provider.KindUser}
	case "tool":
		return provider.Shape{Kind: provider.KindResult, Results: []string{m.ID}}
	case "assistant":
		sh := provider.Shape{Kind: provider.KindAssistant}
		if m.Call != "" {
			sh.Calls = []string{m.Call}
		}
		return sh
	}
	return provider.Shape{Kind: provider.KindOther}
}

// summarizer answers a request without tools as the summary, and the others from the script.
type summarizer struct {
	fake
	mainErrs   []error
	summary    *provider.Response
	summaryErr error
	summaries  int
}

func (s *summarizer) Send(ctx context.Context, r provider.Request, t func(string)) (*provider.Response, error) {
	if len(r.Tools) == 0 {
		s.summaries++
		return s.summary, s.summaryErr
	}
	if len(s.mainErrs) > 0 {
		e := s.mainErrs[0]
		s.mainErrs = s.mainErrs[1:]
		return nil, e
	}
	return s.fake.Send(ctx, r, t)
}

// longHistory is a task with many finished tool calls and no later user message.
func longHistory(a *Agent, n int) {
	a.Sess.Items = []provider.Item{a.Prov.User("fix the bug")}
	for i := 0; i < n; i++ {
		id := fmt.Sprint("c", i)
		a.Sess.Items = append(a.Sess.Items,
			provider.Item(fmt.Sprintf(`{"role":"assistant","call":%q}`, id)),
			a.Prov.ToolResult(id, strings.Repeat("log line\n", 400)))
	}
}

var ctxFull = &provider.Error{Status: 400, Body: `{"error":{"code":"context_length_exceeded","message":"too long"}}`}

func TestOverflowCompactsOnceAndRetries(t *testing.T) {
	s := &summarizer{mainErrs: []error{ctxFull}, summary: &provider.Response{Reply: "Goal: fix the bug. Done: read logs."},
		fake: fake{script: []*provider.Response{{Reply: "fixed"}}}}
	a, _ := newAgent(t, s)
	longHistory(a, 40)
	before := len(a.Sess.Items)
	var notices []string
	a.Ev.Notice = func(n string) { notices = append(notices, n) }
	reply, err := a.Submit(context.Background(), "continue")
	if err != nil || reply != "fixed" || s.summaries != 1 {
		t.Fatalf("%q %v summaries=%d", reply, err, s.summaries)
	}
	if len(a.Sess.Items) >= before {
		t.Fatalf("transcript did not shrink: %d -> %d", before, len(a.Sess.Items))
	}
	first := string(a.Sess.Items[0])
	if !strings.Contains(first, "compacted into the following summary") || !strings.Contains(first, "Goal: fix the bug") ||
		!strings.Contains(first, "outputs/compaction-") {
		t.Fatal(first)
	}
	if ents, _ := os.ReadDir(a.Sess.Dir + "/outputs"); len(ents) == 0 {
		t.Fatal("the full earlier conversation should be archived")
	}
	if len(notices) != 2 || !strings.Contains(notices[1], "compacted") {
		t.Fatalf("%q", notices)
	}
}

func TestOverflowWithFailingSummaryLeavesContextAndReportsFullError(t *testing.T) {
	s := &summarizer{mainErrs: []error{ctxFull}, summaryErr: &provider.Error{Status: 400, Body: `{}`}}
	a, _ := newAgent(t, s)
	longHistory(a, 40)
	before := len(a.Sess.Items)
	_, err := a.Submit(context.Background(), "continue")
	if !errors.Is(err, ErrContextFull) {
		t.Fatal(err)
	}
	if len(a.Sess.Items) < before {
		t.Fatal("a failed compaction must not change the transcript")
	}
}

func TestCompactsOnlyOnceThenGivesUp(t *testing.T) {
	s := &summarizer{mainErrs: []error{ctxFull, ctxFull}, summary: &provider.Response{Reply: "S"}}
	a, _ := newAgent(t, s)
	longHistory(a, 40)
	if _, err := a.Submit(context.Background(), "go"); !errors.Is(err, ErrContextFull) || s.summaries != 1 {
		t.Fatalf("err=%v summaries=%d", err, s.summaries)
	}
}

func TestOptInThresholdCompactsBeforeTheCall(t *testing.T) {
	s := &summarizer{summary: &provider.Response{Reply: "S"}, fake: fake{script: []*provider.Response{{Reply: "ok"}}}}
	a, _ := newAgent(t, s)
	a.Cfg.Compaction.Enabled = true
	win := 30_000
	a.Cfg.ContextWindow = &win
	longHistory(a, 60) // far more than the window minus the reserve
	if _, err := a.Submit(context.Background(), "go"); err != nil || s.summaries != 1 {
		t.Fatalf("%v summaries=%d", err, s.summaries)
	}
}

func TestNoCompactionByDefaultBelowOverflow(t *testing.T) {
	s := &summarizer{summary: &provider.Response{Reply: "S"}, fake: fake{script: []*provider.Response{{Reply: "ok"}}}}
	a, _ := newAgent(t, s)
	longHistory(a, 60)
	if _, err := a.Submit(context.Background(), "go"); err != nil || s.summaries != 0 {
		t.Fatalf("%v summaries=%d: nothing may compact behind the model's back", err, s.summaries)
	}
}

func TestFirstContextComesOnceBeforeTheFirstMessage(t *testing.T) {
	f := &fake{script: []*provider.Response{{Reply: "a"}, {Reply: "b"}}}
	a, _ := newAgent(t, f)
	a.FirstContext = "<agents_md>be kind</agents_md>"
	for _, msg := range []string{"one", "two"} {
		if _, err := a.Submit(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
	}
	var texts []string
	for _, it := range a.Sess.Items {
		if strings.Contains(string(it), `"role":"user"`) {
			texts = append(texts, string(it))
		}
	}
	if !strings.Contains(texts[0], "be kind") || !strings.Contains(texts[1], "one") {
		t.Fatalf("context must precede the first message: %q", texts)
	}
	n := 0
	for _, s := range texts {
		if strings.Contains(s, "be kind") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the context was added %d times", n)
	}
}

// pics is a fake provider that takes images.
type pics struct{ fake }

func (p *pics) UserImages(t string, imgs []provider.Image) provider.Item {
	b, _ := json.Marshal(map[string]any{"role": "user", "text": t, "images": len(imgs)})
	return b
}

func TestImagesAreAttachedOnlyWhenTheModelTakesThem(t *testing.T) {
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")
	a, _ := newAgent(t, &pics{})
	if err := os.WriteFile(filepath.Join(a.Cfg.Workdir, "a.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	var notes []string
	a.Ev.Notice = func(s string) { notes = append(notes, s) }
	a.Vision = true
	if it := string(a.userItem("look @a.png")); !strings.Contains(it, `"images":1`) || len(notes) != 1 ||
		!strings.Contains(notes[0], "attached a.png") {
		t.Fatalf("%s %v", it, notes)
	}
	a.Vision, notes = false, nil
	if it := string(a.userItem("look @a.png")); strings.Contains(it, "images") || len(notes) != 1 ||
		!strings.Contains(notes[0], "does not take images") {
		t.Fatalf("a model without vision gets text: %s %v", it, notes)
	}
	notes = nil
	if it := string(a.userItem("no pictures here")); strings.Contains(it, "images") || len(notes) != 0 {
		t.Fatalf("%s %v", it, notes)
	}
}

// talky reads user items back, which rewinding needs.
type talky struct{ fake }

func (f *talky) Text(it provider.Item) (string, string) {
	var m struct{ Role, Text string }
	_ = json.Unmarshal(it, &m)
	if m.Role == "user" && !strings.HasPrefix(m.Text, "[harness]") {
		return "user", m.Text
	}
	return "", ""
}

func bashCall(id, cmd string) *provider.Response {
	return &provider.Response{Items: []provider.Item{json.RawMessage(`{"role":"assistant","call":"` + id + `"}`)},
		Calls: []provider.Call{{ID: id, Name: "bash", Arguments: `{"command":"` + cmd + `","description":"d"}`}}}
}

func TestRewindCutsTheConversationAndRestoresFiles(t *testing.T) {
	f := &talky{fake{script: []*provider.Response{
		bashCall("c1", "echo 1 > a.txt"), {Reply: "ok"}, bashCall("c2", "echo 2 > b.txt"), {Reply: "ok"},
		bashCall("c3", "echo 3 > c.txt"), {Reply: "ok"},
	}}}
	a, _ := newAgent(t, f)
	a.FirstContext = "<agents_md>rules</agents_md>"
	a.Snap = snapshots.New(t.TempDir(), a.Sess.Dir, a.Cfg.Workdir)
	for _, msg := range []string{"make a", "make b", "make c"} {
		if _, err := a.Submit(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
	}
	turns := a.Turns()
	if len(turns) != 3 || turns[0].Text != "make a" || turns[2].Commit == "" {
		t.Fatalf("the context item must not be a turn, and each turn needs its checkpoint: %+v", turns)
	}
	exists := func(n string) bool { _, err := os.Stat(filepath.Join(a.Cfg.Workdir, n)); return err == nil }
	// conversation only: files stay, the model is told
	if _, err := a.Rewind(turns[2], false); err != nil {
		t.Fatal(err)
	}
	if !exists("c.txt") || len(a.Turns()) != 2 || len(a.pendingNotes) != 1 || !strings.Contains(a.pendingNotes[0], "make c") {
		t.Fatalf("conversation only: c=%v turns=%d notes=%v", exists("c.txt"), len(a.Turns()), a.pendingNotes)
	}
	// with files: this turn and every later one are taken back
	turns = a.Turns()
	if turns[1].Commit == "" {
		t.Fatalf("make b should still have its checkpoint: %+v", turns)
	}
	if _, err := a.Rewind(turns[1], true); err != nil {
		t.Fatal(err)
	}
	if exists("b.txt") || exists("c.txt") || !exists("a.txt") || len(a.Turns()) != 1 {
		t.Fatalf("files: a=%v b=%v c=%v turns=%d", exists("a.txt"), exists("b.txt"), exists("c.txt"), len(a.Turns()))
	}
	if first := string(a.Sess.Items[0]); !strings.Contains(first, "agents_md") {
		t.Fatalf("the first-message context must survive a rewind: %s", first)
	}
}

func TestOverflowWithNowhereToCutShortensTheOversizedText(t *testing.T) {
	s := &summarizer{mainErrs: []error{ctxFull}, fake: fake{script: []*provider.Response{{Reply: "read it"}}}}
	a, _ := newAgent(t, s)
	win := 100_000
	a.Cfg.ContextWindow = &win
	huge := "START" + strings.Repeat("0123456789", 130_000) + "END" // far more than the window
	a.Sess.Items = []provider.Item{a.Prov.User(huge)}
	var notices []string
	a.Ev.Notice = func(n string) { notices = append(notices, n) }
	reply, err := a.Submit(context.Background(), "summarize it")
	if err != nil || reply != "read it" || s.summaries != 0 {
		t.Fatalf("%q %v summaries=%d", reply, err, s.summaries)
	}
	first := string(a.Sess.Items[0])
	if len(first) > 2*win || !strings.Contains(first, "START") || !strings.Contains(first, "END") ||
		!strings.Contains(first, "characters cut") || !strings.Contains(first, "outputs/cut-") {
		t.Fatalf("head and tail stay, the middle goes, the file is named: %d bytes", len(first))
	}
	full, err := os.ReadFile(strings.TrimSuffix(strings.SplitAfter(first, "the full text is in ")[1][:strings.Index(strings.SplitAfter(first, "the full text is in ")[1], " …")], ""))
	if err != nil || len(full) != len(huge) {
		t.Fatalf("the full text must be kept whole: %v %d", err, len(full))
	}
	if len(notices) < 1 || !strings.Contains(notices[len(notices)-1], "shortened") {
		t.Fatalf("%q", notices)
	}
}

func TestModelCommandsRunConfinedButPersonsDoNot(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Seatbelt is macOS only")
	}
	home, err := os.MkdirTemp(mustHome(t), ".larik-agent-test-") // under home, where the sandbox allows no writes
	if err != nil {
		t.Skip("cannot create a folder under home")
	}
	defer os.RemoveAll(home)
	conf, err := sandbox.New(sandbox.Settings{Mode: "project"}, sandbox.Env{}, filepath.Join(home, ".larik-rook"))
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(home, "work")
	sess := filepath.Join(home, ".larik-rook", "sessions", "s")
	os.MkdirAll(work, 0o755)
	os.MkdirAll(sess, 0o755)
	stray := filepath.Join(home, "stray.txt")
	out, err := runBash(context.Background(), conf, sess, "echo x > "+stray+"; echo done > ok.txt", work,
		filepath.Join(sess, "o.txt"), 5*time.Second, 1000)
	if err != nil || !strings.Contains(out, "not permitted") {
		t.Fatalf("the model's write outside the work folder must fail: %v %q", err, out)
	}
	if _, err := os.Stat(stray); err == nil {
		t.Fatal("the stray file was written")
	}
	if _, err := os.Stat(filepath.Join(work, "ok.txt")); err != nil {
		t.Fatal("a write in the work folder must work")
	}
	// the person's own "!" command is not confined
	if _, err := RunBash(context.Background(), "echo mine > "+stray, work, filepath.Join(sess, "o2.txt"), 5*time.Second, 1000); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(stray); !strings.Contains(string(b), "mine") {
		t.Fatal("the person's command should run with their own permissions")
	}
}

func mustHome(t *testing.T) string {
	h, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home")
	}
	return h
}
