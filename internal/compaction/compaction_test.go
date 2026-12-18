package compaction

import (
	"fmt"
	"strings"
	"testing"

	"larik-rook/internal/provider"
)

var rp = provider.NewResponses("http://x", "k", "m")

func call(id string) provider.Item {
	return provider.Item(fmt.Sprintf(`{"type":"function_call","call_id":%q,"name":"bash","arguments":"{}"}`, id))
}
func reasoning() provider.Item {
	return provider.Item(`{"type":"reasoning","encrypted_content":"zzz"}`)
}
func assistant(t string) provider.Item {
	return provider.Item(fmt.Sprintf(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}`, t))
}

// task builds: user, then n × (reasoning, call, result, meter line), then a final answer.
func task(n int, pad string) []provider.Item {
	items := []provider.Item{rp.User("fix the bug")}
	for i := 0; i < n; i++ {
		id := fmt.Sprint("c", i)
		items = append(items, reasoning(), call(id), rp.ToolResult(id, strings.Repeat(pad, 100)),
			rp.User(fmt.Sprintf("[harness] turn %d", i)))
	}
	return append(items, assistant("done"))
}

func TestCutIsInsideTheTurnAndNeverSplitsACallFromItsResult(t *testing.T) {
	items := task(30, "x") // one user message: a boundary-at-user-messages rule could not cut this
	plan := Prepare(rp, items, 500)
	if plan == nil {
		t.Fatal("a long single task must be compactable")
	}
	if len(plan.History)+len(plan.Kept) != len(items) {
		t.Fatal("history and kept must cover everything")
	}
	if len(plan.History) == 0 || len(plan.Kept) == 0 {
		t.Fatalf("history=%d kept=%d", len(plan.History), len(plan.Kept))
	}
	// The kept part must be well formed: every result has its call, and it starts at a group boundary.
	seen := map[string]bool{}
	for _, it := range plan.Kept {
		sh := rp.Shape(it)
		for _, c := range sh.Calls {
			seen[c] = true
		}
		for _, r := range sh.Results {
			if !seen[r] {
				t.Fatalf("result %s kept without its call", r)
			}
		}
	}
	if k := rp.Shape(plan.Kept[0]).Kind; k == provider.KindResult {
		t.Fatal("kept must not start with a result")
	}
	if Estimate(plan.Kept) < 500 {
		t.Fatalf("kept %d tokens, wanted at least the 500 asked for", Estimate(plan.Kept))
	}
}

func TestPrepareRefusesWhenCallIsPending(t *testing.T) {
	items := append(task(5, "x"), call("open"))
	if Prepare(rp, items, 10) != nil {
		t.Fatal("must not cut a transcript with an unanswered call")
	}
}

func TestPrepareNeedsSomethingToSummarize(t *testing.T) {
	if Prepare(rp, []provider.Item{rp.User("hi"), assistant("hello")}, 100000) != nil {
		t.Fatal("everything fits in the kept budget: nothing to do")
	}
}

func TestSecondCompactionUpdatesThePreviousSummary(t *testing.T) {
	plan := Prepare(rp, task(30, "x"), 500)
	first := Replacement(rp, plan, "FIRST SUMMARY", "/a/b.json")
	more := append(first, task(30, "y")[1:]...) // the summary message starts the transcript
	plan2 := Prepare(rp, more, 500)
	if plan2 == nil || !strings.HasPrefix(plan2.Previous, "FIRST SUMMARY") || strings.Contains(plan2.Previous, "/a/b.json") {
		t.Fatalf("%+v", plan2)
	}
	if len(plan2.History) == 0 || rp.Shape(plan2.History[0]).Kind != provider.KindAssistant && string(plan2.History[0]) == string(first[0]) {
		t.Fatal("the old summary message must not be summarized as history")
	}
	req := Request(rp, plan2, 1_000_000)
	_, body := rp.Text(req.Items[0])
	if !strings.Contains(body, "<previous-checkpoint>") || strings.Contains(body, "encrypted_content") {
		t.Fatalf("reasoning must be left out and the previous checkpoint included: %.300s", body)
	}
}

func TestRenderKeepsNewestWhenOverBudget(t *testing.T) {
	out := render(rp, task(50, "z"), 3000)
	if !strings.Contains(out, "earlier entries left out") || !strings.Contains(out, "[harness] turn 49") ||
		strings.Contains(out, "[harness] turn 0\n") {
		t.Fatal(out[:300])
	}
}

func TestThreshold(t *testing.T) {
	w := 100_000
	s := Settings{}
	if n, ok := s.Threshold(&w); !ok || n != 100_000-16384 {
		t.Fatal(n, ok)
	}
	fixed := 50_000
	s.ThresholdTokens = &fixed
	if n, _ := s.Threshold(&w); n != 50_000 {
		t.Fatal(n)
	}
	if _, ok := (Settings{}).Threshold(nil); ok {
		t.Fatal("unknown window and no fixed threshold: no limit")
	}
}
