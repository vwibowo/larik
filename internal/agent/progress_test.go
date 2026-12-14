package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"larik/internal/llm"
	"larik/internal/permission"
)

// progressRun runs rounds of tool calls; textAt lists rounds whose
// response also has text. step is how far the clock moves per request.
func progressRun(t *testing.T, rounds int, textAt map[int]bool, step time.Duration, unattended bool) []int {
	t.Helper()
	var script []llm.Message
	for i := range rounds {
		blocks := []llm.Block{toolUse(fmt.Sprintf("t%d", i), "glob", fmt.Sprintf(`{"pattern":"*.none%d"}`, i))}
		if textAt[i] {
			blocks = append([]llm.Block{llm.TextBlock("working on it")}, blocks...)
		}
		script = append(script, assistant(blocks...))
	}
	script = append(script, assistant(llm.TextBlock("done")))
	a, _, _ := setup(t, permission.ModeBuild, script...)
	a.opts.ProgressUpdates = true
	a.opts.Unattended = unattended
	now := time.Unix(1_000_000, 0)
	a.opts.Clock = func() time.Time { now = now.Add(step); return now }
	drain(a.Run(context.Background(), "go"), PermissionReply{Allow: true})

	var reminded []int
	round := 0
	for _, m := range a.messages {
		if m.Role != llm.RoleUser {
			continue
		}
		for _, b := range m.Blocks {
			if b.Type == llm.BlockToolResult {
				if strings.Contains(b.Content, "<progress-reminder>") {
					reminded = append(reminded, round)
				}
				round++
			}
		}
	}
	return reminded
}

func TestProgressReminderAfterSilentResponses(t *testing.T) {
	got := progressRun(t, 12, nil, 0, false)
	// The 5th and 10th silent responses each earn one.
	if fmt.Sprint(got) != "[4 9]" {
		t.Fatalf("reminders after rounds %v", got)
	}
}

func TestProgressReminderAfterAMinuteCapsAtThree(t *testing.T) {
	got := progressRun(t, 8, nil, 61*time.Second, false)
	if fmt.Sprint(got) != "[0 1 2]" {
		t.Fatalf("reminders after rounds %v", got)
	}
}

func TestProgressReminderResetsWhenTheModelWrites(t *testing.T) {
	got := progressRun(t, 8, map[int]bool{4: true}, 61*time.Second, false)
	// Three, then text at round 4 resets the count; rounds 5-7 earn three more.
	if fmt.Sprint(got) != "[0 1 2 5 6 7]" {
		t.Fatalf("reminders after rounds %v", got)
	}
}

func TestNoProgressReminderUnattended(t *testing.T) {
	if got := progressRun(t, 8, nil, 61*time.Second, true); len(got) != 0 {
		t.Fatalf("unattended run got reminders after rounds %v", got)
	}
}
