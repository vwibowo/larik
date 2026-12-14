package agent

import (
	"strings"
	"time"

	"larik/internal/llm"
)

// Progress reminders, after FreeHand: a model working through tool calls
// without a word leaves the user watching commands scroll by. After a run
// of silent responses, or a minute without an update, the next tool
// result asks for a one-line status. The reminder rides on a tool result,
// like the runtime meter, so it starts no model call, interrupts nothing
// and leaves the prompt prefix alone.
const (
	progressSilentResponses = 5
	progressInterval        = time.Minute
	progressMaxReminders    = 3
	progressReminder        = "\n<progress-reminder>Give the user a one-line status update.</progress-reminder>"
)

// progressNudge counts the silence within one turn.
type progressNudge struct {
	silent int       // responses without text since the last text or reminder
	since  time.Time // the last text, reminder or the turn's start
	sent   int       // reminders since the model last wrote text
}

func newProgressNudge(now time.Time) *progressNudge { return &progressNudge{since: now} }

// observe records a model response.
func (p *progressNudge) observe(msg llm.Message, now time.Time) {
	if strings.TrimSpace(msg.Text()) != "" {
		*p = progressNudge{since: now}
		return
	}
	p.silent++
}

// due reports whether the coming tool results should carry a reminder,
// and counts it if so.
func (p *progressNudge) due(now time.Time) bool {
	if p.silent == 0 || p.sent >= progressMaxReminders {
		return false
	}
	if p.silent < progressSilentResponses && now.Sub(p.since) < progressInterval {
		return false
	}
	p.sent++
	p.silent, p.since = 0, now
	return true
}
