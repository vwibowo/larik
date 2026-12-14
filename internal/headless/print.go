// Package headless runs a single prompt without a TUI, for scripts and CI.
package headless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"larik/internal/agent"
	"larik/internal/permission"
	"larik/internal/status"
	"larik/internal/textutil"
	"larik/internal/tools"
)

type Format string

const (
	FormatText Format = "text"
	FormatJSON Format = "json" // one event per line
)

const denyReason = "running non-interactively; permission prompts are auto-denied"

// Run executes prompt and writes results. Permission prompts cannot be
// answered interactively, so anything that would ask is denied; use
// --mode accept-edits/yolo or allow rules to grant access up front.
//
// If the model starts background tasks, Run keeps going until they have
// all finished and their results have been delivered to the model.
// It returns a non-nil error when the run ended in an error.
//
// With opts.Schema, the final answer must be a JSON value matching it: the
// model is told the schema, gets up to two retries with the validation
// error, and stdout carries only the validated value (in JSON format, a
// closing structured_output event).
func Run(ctx context.Context, a *agent.Agent, prompt string, opts Options, stdout, stderr io.Writer) error {
	p := &printer{format: opts.Format, stdout: stdout, stderr: stderr, enc: json.NewEncoder(stdout), atLineStart: true, structured: len(opts.Schema) > 0}
	p.st = status.NewTracker(status.NewWriter(a.SessionPath(), "headless"))
	p.st.Busy(true)
	defer func() {
		p.st.Busy(false)
		p.st.Release()
	}()
	if p.structured {
		prompt += schemaNote(opts.Schema)
	}

	// Background-task events arrive on their own channel for the agent's
	// whole lifetime; drain it concurrently.
	taskDone := make(chan struct{}, agent.MaxBackground*4)
	bgCtx, stopBg := context.WithCancel(ctx)
	defer stopBg()
	go func() {
		for {
			select {
			case e := <-a.Background():
				if e.Kind == agent.EvPermission {
					p.mu.Lock()
					p.blocked = true
					p.mu.Unlock()
					e.Reply <- deny(e)
				}
				p.handle(e)
				if e.Kind == agent.EvTaskDone {
					select {
					case taskDone <- struct{}{}:
					default:
					}
				}
			case <-bgCtx.Done():
				return
			}
		}
	}()

	failure := p.run(ctx, a, prompt, taskDone)
	p.mu.Lock()
	blocked := p.blocked
	p.mu.Unlock()
	if failure == "" && blocked {
		failure = "permission required in non-interactive mode"
		fmt.Fprintln(stderr, failure)
	}
	if failure == "" && ctx.Err() == nil && p.structured {
		return p.finishStructured(ctx, a, opts.Schema, taskDone)
	}
	if failure != "" {
		return ErrReported{failure}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// run sends prompt, then hands the model background results until the
// tasks are done, and returns the last error text.
func (p *printer) run(ctx context.Context, a *agent.Agent, prompt string, taskDone <-chan struct{}) string {
	failure := p.consume(a.Run(ctx, prompt))
	for ctx.Err() == nil {
		if ch, ok := a.RunNotifications(ctx); ok {
			if f := p.consume(ch); f != "" {
				failure = f
			}
			continue
		}
		// A task that finished just after RunNotifications looked has a
		// result waiting; go round again to deliver it.
		if a.PendingNotifications() == 0 && onlyCommandsRunning(a) {
			// The model is done, and what's left are commands it started,
			// such as a server, which may never exit; nobody is left to
			// use them.
			for _, t := range a.BackgroundTasks() {
				if t.Status == agent.BgRunning {
					_ = a.StopBackground(t.ID)
				}
			}
			break
		}
		select {
		case <-taskDone:
		case <-ctx.Done():
		}
	}
	return failure
}

// ErrReported is returned when a run failed and the error was already
// printed, so callers can exit non-zero without printing it again.
type ErrReported struct{ Msg string }

func (e ErrReported) Error() string { return e.Msg }

type printer struct {
	format         Format
	stdout, stderr io.Writer
	enc            *json.Encoder

	mu          sync.Mutex // foreground and background events interleave
	atLineStart bool
	// structured: the answer must match a schema, so text format keeps
	// the model's prose off stdout, which gets only the final value.
	blocked    bool
	structured bool
	last       string          // the main agent's latest assistant text
	st         *status.Tracker // the session's status file
}

// consume handles a turn's events and returns the last error text.
func (p *printer) consume(ch <-chan agent.Event) string {
	var failure string
	for e := range ch {
		if e.Kind == agent.EvPermission {
			p.mu.Lock()
			p.blocked = true
			p.mu.Unlock()
			e.Reply <- deny(e)
		}
		if e.Kind == agent.EvError && e.Agent == "" {
			failure = e.Text
			p.st.Failed()
		}
		if e.Kind == agent.EvDone && e.Agent == "" {
			p.st.Stopped(e.StopReason)
		}
		p.handle(e)
	}
	return failure
}

func (p *printer) handle(e agent.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e.Kind == agent.EvAssistant && e.Agent == "" && e.Message != nil {
		p.last = e.Message.Text()
	}
	if p.structured && p.format != FormatJSON && (e.Kind == agent.EvTextDelta || e.Kind == agent.EvAssistant) {
		return
	}
	if p.format == FormatJSON {
		if e.Kind == agent.EvTextDelta || e.Kind == agent.EvThinkingDelta || e.Kind == agent.EvToolProgress {
			return // the assistant_message and tool_end events carry the full text
		}
		_ = p.enc.Encode(e)
		return
	}
	// Keep stderr lines from gluing onto a partial stdout line.
	if e.Kind != agent.EvTextDelta && e.Kind != agent.EvAssistant && !p.atLineStart {
		switch e.Kind {
		case agent.EvToolStart, agent.EvToolEnd, agent.EvPermission, agent.EvTaskDone, agent.EvCompacted, agent.EvNotice, agent.EvError:
			fmt.Fprintln(p.stdout)
			p.atLineStart = true
		}
	}
	switch e.Kind {
	case agent.EvTextDelta:
		fmt.Fprint(p.stdout, e.Text)
		p.atLineStart = strings.HasSuffix(e.Text, "\n")
	case agent.EvAssistant:
		if !p.atLineStart {
			fmt.Fprintln(p.stdout)
			p.atLineStart = true
		}
	case agent.EvToolStart:
		if todos, err := tools.ParseTodos(e.Input); e.ToolName == tools.TodoToolName && err == nil {
			// The task list reads better as a checklist than as JSON.
			fmt.Fprintf(p.stderr, "%s→ tasks\n%s\n", nest(e), indent(tools.FormatTodos(todos), nest(e)+"  "))
			break
		}
		fmt.Fprintf(p.stderr, "%s→ %s %s\n", nest(e), e.ToolName, compact(e.Input))
	case agent.EvToolEnd:
		if e.IsError {
			fmt.Fprintf(p.stderr, "%s✗ %s: %s\n", nest(e), e.ToolName, textutil.FirstLine(strings.TrimSpace(e.Output)))
		}
	case agent.EvPermission:
		if e.ToolName == permission.AskUserTool {
			fmt.Fprintf(p.stderr, "%s? %s (no one to answer in non-interactive mode; the model decides)\n", nest(e), agent.QuestionOf(e.Input))
			break
		}
		fmt.Fprintf(p.stderr, "%s✗ %s needs approval (denied in non-interactive mode; add an allow rule or use --mode)\n", nest(e), e.ToolName)
	case agent.EvTaskDone:
		fmt.Fprintf(p.stderr, "◆ background %s (%s) %s\n", e.ToolID, e.Agent, e.StopReason)
	case agent.EvCompacted:
		if e.Compaction == nil || !e.Compaction.Available {
			fmt.Fprintf(p.stderr, "%s✓ context compacted\n", nest(e))
			break
		}
		c := e.Compaction
		fmt.Fprintf(p.stderr, "%s✓ context compacted: %s prompt → ~%s summary", nest(e), tokenCount(c.BeforeTokens), tokenCount(c.AfterTokens))
		switch {
		case c.SavedTokens > 0:
			fmt.Fprintf(p.stderr, " · ~%s saved", tokenCount(c.SavedTokens))
		case c.SavedTokens < 0:
			fmt.Fprintf(p.stderr, " · ~%s larger", tokenCount(-c.SavedTokens))
		}
		fmt.Fprintln(p.stderr)
	case agent.EvNotice:
		fmt.Fprintf(p.stderr, "%s! %s\n", nest(e), e.Text)
	case agent.EvError:
		fmt.Fprintf(p.stderr, "%serror: %s\n", nest(e), e.Text)
	}
}

func tokenCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%gM", float64(n/100_000)/10)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func compact(raw json.RawMessage) string {
	s := strings.Join(strings.Fields(string(raw)), " ")
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}

// nest prefixes subagent activity so it reads as part of its task.
func nest(e agent.Event) string {
	if e.Agent == "" {
		return ""
	}
	return "  ↳ [" + e.Agent + "] "
}

func indent(s, prefix string) string {
	return prefix + strings.ReplaceAll(s, "\n", "\n"+prefix)
}

// deny answers a permission request, which a non-interactive run can't
// put to anyone.
func deny(e agent.Event) agent.PermissionReply {
	if e.ToolName == permission.ExitPlanTool {
		return agent.PermissionReply{Reason: "this is a non-interactive run, so plan mode can't end here; give the plan as your final answer"}
	}
	if e.ToolName == permission.AskUserTool {
		return agent.PermissionReply{Reason: "this is a non-interactive run, so no one can answer"}
	}
	return agent.PermissionReply{Reason: denyReason}
}

// onlyCommandsRunning reports whether every running background task is a
// shell command, including when none is running.
func onlyCommandsRunning(a *agent.Agent) bool {
	for _, t := range a.BackgroundTasks() {
		if t.Status == agent.BgRunning && !t.Command {
			return false
		}
	}
	return true
}
