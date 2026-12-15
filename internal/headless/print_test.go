package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"iter"
	"strings"
	"testing"

	"larik/internal/agent"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/tools"
)

type canceledProvider struct{}

func (canceledProvider) Name() string { return "test" }
func (canceledProvider) Stream(ctx context.Context, _ llm.Request) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) { yield(llm.StreamEvent{}, ctx.Err()) }
}

func TestCanceledRunReturnsError(t *testing.T) {
	dir := t.TempDir()
	a := agent.New(agent.Options{
		Provider: canceledProvider{}, Model: "test", Cwd: dir,
		Tools: tools.NewRegistry(), Perms: permission.NewChecker(permission.ModeBuild, permission.Rules{}, dir),
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errOut bytes.Buffer
	if err := Run(ctx, a, "hello", Options{Format: FormatText}, &out, &errOut); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled run returned %v", err)
	}
}

func TestTodoListPrintsAsChecklist(t *testing.T) {
	var out, errOut bytes.Buffer
	p := &printer{format: FormatText, stdout: &out, stderr: &errOut, atLineStart: true}
	p.handle(agent.Event{Kind: agent.EvToolStart, ToolName: tools.TodoToolName, Input: []byte(`{"todos":[{"content":"Fix the bug","status":"in_progress"},{"content":"Run the tests","status":"pending"}]}`)})
	if got := errOut.String(); got != "→ tasks\n  [>] Fix the bug\n  [ ] Run the tests\n" {
		t.Fatalf("stderr %q", got)
	}
}

func TestCompactionPrintsSavings(t *testing.T) {
	var out, errOut bytes.Buffer
	p := &printer{format: FormatText, stdout: &out, stderr: &errOut, atLineStart: true}
	info := agent.CompactionInfo{BeforeTokens: 26_000, AfterTokens: 10_000, SavedTokens: 16_000, Estimated: true, Available: true}
	p.handle(agent.Event{Kind: agent.EvCompacted, Compaction: &info})
	for _, want := range []string{"26k prompt", "~10k summary", "~16k saved"} {
		if !strings.Contains(errOut.String(), want) {
			t.Fatalf("stderr lacks %q: %q", want, errOut.String())
		}
	}
}

func TestHeadlessKeepsPlanMode(t *testing.T) {
	r := deny(agent.Event{ToolName: permission.ExitPlanTool})
	if r.Allow || !strings.Contains(r.Reason, "final answer") {
		t.Fatalf("got %+v", r)
	}
}

func TestDenyQuestion(t *testing.T) {
	r := deny(agent.Event{ToolName: permission.AskUserTool})
	if r.Allow || !strings.Contains(r.Reason, "no one can answer") {
		t.Fatalf("got %+v", r)
	}
}

type approvalProvider struct{ calls int }

func (*approvalProvider) Name() string { return "test" }
func (p *approvalProvider) Stream(_ context.Context, _ llm.Request) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.calls++
		m := llm.Message{Role: llm.RoleAssistant, Model: "test"}
		stop := llm.StopEnd
		if p.calls == 1 {
			m.Blocks = []llm.Block{{Type: llm.BlockToolUse, ID: "permission", Name: "bash", Input: json.RawMessage(`{"command":"sh -c true","approval_reason":"needs approval"}`)}}
			stop = llm.StopToolUse
		} else {
			m.Blocks = []llm.Block{llm.TextBlock(`{"count":1}`)}
		}
		yield(llm.StreamEvent{Type: llm.EventDone, Message: m, StopReason: stop}, nil)
	}
}
func TestStructuredAnswerCannotHideMissingApproval(t *testing.T) {
	dir := t.TempDir()
	a := agent.New(agent.Options{Provider: &approvalProvider{}, Model: "test", Cwd: dir, Tools: tools.NewRegistry(tools.Bash{}), Perms: permission.NewChecker(permission.ModeBuild, permission.Rules{}, dir)})
	var out, errOut bytes.Buffer
	err := Run(context.Background(), a, "execute", Options{Format: FormatText, Schema: json.RawMessage(answerSchema)}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "permission required") || out.Len() != 0 {
		t.Fatalf("missing approval appeared successful: out=%q err=%v", out.String(), err)
	}
}
