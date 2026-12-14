package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"larik/internal/hooks"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/session"
	"larik/internal/tools"
)

type inputReadOnly interface {
	ReadOnlyFor(json.RawMessage) bool
}

func toolReadOnly(tool tools.Tool, input json.RawMessage) bool {
	if conditional, ok := tool.(inputReadOnly); ok {
		return conditional.ReadOnlyFor(input)
	}
	return tool.ReadOnly()
}

type approved struct {
	idx  int
	use  llm.Block
	tool tools.Tool
	// name is the tool the model called, for the result block: it differs
	// from use.Name when the call went through call_tool.
	name string
	// granted is set when the user or a hook approved the call itself.
	granted bool
}

// runTools checks permissions for every call (in order, since asking is
// interactive), then executes approved calls. Consecutive read-only calls
// run in parallel; anything that writes runs alone. Results come back in
// the original order, one per call, as a single user message.
func (a *Agent) runTools(ctx context.Context, uses []llm.Block, emit func(Event)) []llm.Block {
	results := make([]llm.Block, len(uses))
	var queue []approved
	registry := a.activeTools()
	auto := a.prefetchAuto(ctx, uses, registry)

	for i, use := range uses {
		job, res, ok := a.prepare(ctx, use, registry, auto, emit)
		if ok {
			job.idx = i
			queue = append(queue, job)
			continue
		}
		results[i] = res
	}

	inGroups(queue, 0, func(job approved) {
		res := a.execute(ctx, job, emit)
		res.Name = job.name
		results[job.idx] = res
	})
	return results
}

// inGroups runs run for each job in order: consecutive jobs that may run
// in parallel do, at most limit at a time (0 for no limit), and the
// others run alone.
func inGroups(queue []approved, limit int, run func(approved)) {
	for start := 0; start < len(queue); {
		end := start + 1
		if tools.Parallel(queue[start].tool) {
			for end < len(queue) && tools.Parallel(queue[end].tool) {
				end++
			}
		}
		n := limit
		if n <= 0 {
			n = end - start
		}
		slots := make(chan struct{}, n)
		var wg sync.WaitGroup
		for _, job := range queue[start:end] {
			wg.Add(1)
			slots <- struct{}{}
			go func(job approved) {
				defer func() { <-slots; wg.Done() }()
				run(job)
			}(job)
		}
		wg.Wait()
		start = end
	}
}

// scriptTool finds a tool the model called directly that it was offered
// only inside run_code scripts, as under code execution. Such a call runs
// as a script's would, with the same checks: weaker models reach for read
// or edit directly anyway, and turning the call away cost a model round
// trip each time, often several in a run.
func (a *Agent) scriptTool(name string) (tools.Tool, bool) {
	a.mu.Lock()
	base := a.opts.Tools
	a.mu.Unlock()
	if base == nil {
		return nil, false
	}
	if _, ok := base.ScriptName(name); !ok {
		return nil, false
	}
	return base.Get(name)
}

// prepare resolves a call to its tool and authorizes it. When the call
// may not run, ok is false and res is the error result to return. auto
// holds auto-mode verdicts started ahead for the batch; it may be nil.
func (a *Agent) prepare(ctx context.Context, use llm.Block, registry *tools.Registry, auto autoVerdicts, emit func(Event)) (job approved, res llm.Block, ok bool) {
	// The result must carry the name the model called, which providers
	// match it by, even when call_tool stands for another tool.
	called := use.Name
	res = llm.Block{Type: llm.BlockToolResult, ID: use.ID, Name: called}
	tool, found := registry.Get(use.Name)
	if !found {
		tool, found = a.scriptTool(use.Name)
	}
	// call_tool runs a deferred tool. From here on the call is that
	// tool's: permission rules, hooks, auto mode and the events all
	// see its name and arguments, not the wrapper's.
	var unwrapErr error
	if found && use.Name == tools.CallToolName && use.Input != nil && ctx.Err() == nil {
		var inner tools.Tool
		var args json.RawMessage
		if inner, args, unwrapErr = registry.ResolveCall(use.Input); unwrapErr == nil {
			tool, use.Name, use.Input = inner, inner.Spec().Name, args
		}
	}
	var inputErr error
	if found && unwrapErr == nil && use.Input != nil {
		inputErr = validateInput(tool, use.Input)
	}
	// fault records the calls the model formed badly, which never reach a
	// tool. An interruption or a refusal is not the model's doing and
	// stays unmarked.
	var fault ToolFault
	switch {
	case ctx.Err() != nil:
		res.Content, res.IsError = "interrupted by user", true
	case !found:
		res.Content, res.IsError = "unknown tool: "+use.Name, true
		fault = FaultUnknownTool
	case use.Input == nil:
		res.Content, res.IsError = "INVALID_JSON: the tool input was truncated or malformed; retry the call with complete, valid JSON", true
		fault = FaultInvalidJSON
	case unwrapErr != nil:
		res.Content, res.IsError = unwrapErr.Error(), true
		fault = FaultBadCallTool
	case inputErr != nil:
		res.Content, res.IsError = "INVALID_ARGUMENTS: "+inputErr.Error()+"; "+schemaHint(ctx, called, use.Name)+" and retry", true
		fault = FaultInvalidArguments
	case use.Name == tools.CodeToolName || use.Name == tools.WriteFilesToolName:
		// Wrappers delegate their actions through the same authorization
		// path as direct tool calls (see toolCaller).
		return approved{use: use, tool: tool, name: called}, res, true
	default:
		allow, reason, input, granted := a.authorize(ctx, use, tool, auto, emit)
		if allow {
			use.Input = input
			return approved{use: use, tool: tool, name: called, granted: granted}, res, true
		}
		res.Content, res.IsError = reason, true
	}
	emit(Event{Kind: EvToolEnd, ToolID: use.ID, ToolName: use.Name, Input: use.Input, Output: res.Content, IsError: true, Fault: fault})
	return approved{}, res, false
}

// schemaHint says where the caller finds the schema of tool name: a
// script asks tools.describe, a deferred tool's schema is behind
// tool_search, and a declared tool's is in the request already.
func schemaHint(ctx context.Context, called, name string) string {
	switch {
	case tools.InScript(ctx):
		return fmt.Sprintf("read the tool's schema with tools.describe(%q)", name)
	case called == tools.CallToolName:
		return "read the tool's schema (" + tools.ToolSearchName + " with select:" + name + ")"
	}
	return "check the arguments against the tool's schema"
}

// toolCaller runs delegated calls from run_code and write_files, with the
// same permissions, hooks, checkpoints and events as direct calls. Their
// ids extend the parent tool call's id.
type toolCaller struct {
	a      *Agent
	emit   func(Event)
	parent string
	tools  *tools.Registry
	n      atomic.Int64
}

// scriptParallel bounds the calls of one script batch that run at once.
const scriptParallel = 8

func (c *toolCaller) use(name string, input json.RawMessage) llm.Block {
	return llm.Block{Type: llm.BlockToolUse, ID: fmt.Sprintf("%s.%d", c.parent, c.n.Add(1)), Name: name, Input: input}
}

func cloneCodeState(in map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(in))
	for key, value := range in {
		out[key] = append(json.RawMessage(nil), value...)
	}
	return out
}

// CodeState returns a snapshot for one run_code script.
func (c *toolCaller) CodeState() map[string]json.RawMessage {
	c.a.mu.Lock()
	defer c.a.mu.Unlock()
	return cloneCodeState(c.a.codeState)
}

// CommitCodeState persists a successful script's changes, then updates the
// in-memory snapshot.
func (c *toolCaller) CommitCodeState(change tools.CodeStateChange) error {
	return c.a.changeCodeState(session.CodeStateChange{Set: change.Set, Delete: change.Delete})
}

// ClearCodeState deletes every run_code store/load value, as /clear does,
// and records that in the session so a resume doesn't bring them back.
// Clear alone keeps them: it also starts the fresh context a reload or a
// setting change needs, which shouldn't cost scripts their state.
func (a *Agent) ClearCodeState() error {
	a.mu.Lock()
	keys := slices.Sorted(maps.Keys(a.codeState))
	a.mu.Unlock()
	return a.changeCodeState(session.CodeStateChange{Delete: keys})
}

// changeCodeState persists change, then updates the in-memory snapshot.
// Never hold Agent.mu across the session write; codeStateMu keeps changes
// whole against each other meanwhile.
func (a *Agent) changeCodeState(change session.CodeStateChange) error {
	if len(change.Set) == 0 && len(change.Delete) == 0 {
		return nil
	}
	a.codeStateMu.Lock()
	defer a.codeStateMu.Unlock()
	a.mu.Lock()
	next := cloneCodeState(a.codeState)
	a.mu.Unlock()
	for key, value := range change.Set {
		next[key] = append(json.RawMessage(nil), value...)
	}
	for _, key := range change.Delete {
		delete(next, key)
	}
	if a.opts.Session != nil {
		if err := a.opts.Session.SaveCodeState(next, change); err != nil {
			a.saveFailed(err)
			return err
		}
	}
	a.mu.Lock()
	a.codeState = next
	a.mu.Unlock()
	return nil
}

func (c *toolCaller) CallTool(ctx context.Context, name string, input json.RawMessage) tools.Result {
	job, res, ok := c.a.prepare(ctx, c.use(name, input), c.tools, nil, c.emit)
	var data any
	if ok {
		res, data = c.a.executeData(ctx, job, c.emit)
	}
	return tools.Result{Content: res.Content, IsError: res.IsError, Images: res.Images, Data: data}
}

// CallTools runs a script's batch like the model's: every call is
// authorized in order (asking is interactive), then they run, those that
// may run in parallel side by side.
func (c *toolCaller) CallTools(ctx context.Context, calls []tools.Call) []tools.Result {
	results := make([]tools.Result, len(calls))
	var queue []approved
	for i, call := range calls {
		job, res, ok := c.a.prepare(ctx, c.use(call.Name, call.Input), c.tools, nil, c.emit)
		if ok {
			job.idx = i
			queue = append(queue, job)
			continue
		}
		results[i] = tools.Result{Content: res.Content, IsError: res.IsError}
	}
	inGroups(queue, scriptParallel, func(job approved) {
		res, data := c.a.executeData(ctx, job, c.emit)
		results[job.idx] = tools.Result{Content: res.Content, IsError: res.IsError, Images: res.Images, Data: data}
	})
	return results
}

func (a *Agent) execute(ctx context.Context, job approved, emit func(Event)) llm.Block {
	res, _ := a.executeData(ctx, job, emit)
	return res
}

// executeData is execute that also returns the tool's Data, for scripts.
// A hook's note added to the result goes in Data too (see withHookNotes).
func (a *Agent) executeData(ctx context.Context, job approved, emit func(Event)) (llm.Block, any) {
	use := job.use
	res := llm.Block{Type: llm.BlockToolResult, ID: use.ID, Name: use.Name}
	if ctx.Err() != nil {
		res.Content, res.IsError = "interrupted by user", true
		return res, nil
	}
	emit(Event{Kind: EvToolStart, ToolID: use.ID, ToolName: use.Name, Input: use.Input})
	runCtx := tools.WithOwner(tools.WithCallID(withRun(ctx, a, emit), use.ID), a.owner)
	if a.parent == nil {
		runCtx = tools.WithBackground(runCtx, a.startToolBackground)
	}
	runCtx = tools.WithProgress(runCtx, func(tail string) {
		emit(Event{Kind: EvToolProgress, ToolID: use.ID, ToolName: use.Name, Output: tail})
	})
	if use.Name == tools.CodeToolName || use.Name == tools.WriteFilesToolName {
		runCtx = tools.WithCaller(runCtx, &toolCaller{a: a, emit: emit, parent: use.ID, tools: a.Tools()})
	}
	runCtx = tools.WithWriteCheck(runCtx, func(path string) error {
		return a.checkWriteDestination(use, path, job.granted)
	})
	out := job.tool.Run(runCtx, a.env, use.Input)
	res.Content, res.IsError, res.Images = out.Content, out.IsError, out.Images
	if note := pathNote(a.opts.Cwd, use.Input, out.Content); note != "" {
		res.Content += "\n\n" + note
	}
	data := out.Data
	emit(Event{Kind: EvToolEnd, ToolID: use.ID, ToolName: use.Name, Input: use.Input, Output: out.Content, Display: out.Display, IsError: out.IsError, Images: out.Images})

	post := a.runHook(ctx, emit, hooks.Input{
		HookEventName: hooks.PostToolUse, ToolName: use.Name, ToolInput: use.Input, ToolUseID: use.ID,
		ToolResponse: &hooks.ToolResponse{Output: out.Content, IsError: out.IsError},
	}, use.Name)
	var notes []string
	if post.Block && post.Reason != "" {
		notes = append(notes, hookFeedback("PostToolUse", post.Reason))
	}
	if len(post.Context) > 0 {
		notes = append(notes, hookContext("PostToolUse", post.Context))
	}
	for _, note := range notes {
		res.Content += "\n\n" + note
	}
	if post.Halt {
		a.requestHalt(post.HaltReason)
	}
	return res, withHookNotes(data, notes)
}

// withHookNotes adds a hook's notes to a tool's Data, so a script sees
// them without the Data's shape changing: an object gets a hook_notes
// field, and any other value is wrapped as {value, hook_notes}.
func withHookNotes(data any, notes []string) any {
	if data == nil || len(notes) == 0 {
		return data
	}
	if m, ok := data.(map[string]any); ok {
		out := maps.Clone(m)
		out["hook_notes"] = notes
		return out
	}
	return map[string]any{"value": data, "hook_notes": notes}
}

// authorize runs PreToolUse hooks and permission rules, asking the front
// end when needed. It returns the (possibly hook-rewritten) input to run,
// and whether the user or a hook granted the call itself rather than a
// rule or mode (see checkWriteDestination).
// Order: hook deny > rule deny > hook allow/ask > rules/mode > prompt.
func (a *Agent) authorize(ctx context.Context, use llm.Block, tool tools.Tool, auto autoVerdicts, emit func(Event)) (bool, string, json.RawMessage, bool) {
	input := use.Input
	pre := a.runHook(ctx, emit, hooks.Input{HookEventName: hooks.PreToolUse, ToolName: use.Name, ToolInput: input, ToolUseID: use.ID}, use.Name)
	if pre.Halt {
		a.requestHalt(pre.HaltReason)
		a.logDecision(use, "halt (hook)", pre.HaltReason, "")
		return false, "Stopped by a PreToolUse hook: " + pre.HaltReason, input, false
	}
	if pre.Block || pre.Permission == "deny" {
		a.logDecision(use, "deny (hook)", pre.Reason, "")
		return false, "Blocked by PreToolUse hook: " + pre.Reason, input, false
	}
	if pre.UpdatedInput != nil {
		input = pre.UpdatedInput
	}

	perms := a.opts.Perms
	if perms == nil {
		return true, "", input, true
	}
	readOnly := toolReadOnly(tool, input)
	decision, reason := perms.Decide(permission.Call{Tool: use.Name, ReadOnly: readOnly, Input: input})
	tr := a.tracer()
	record := func(answer, why string, asked time.Time) {
		rule := permission.SuggestRule(use.Name, input)
		tr.Permission(use.ID, use.Name, rule, answer, why, asked)
		// Reads allowed by rules or mode are the bulk of a session and
		// carry no decision worth auditing.
		if readOnly && answer == "allow (rules or mode)" {
			return
		}
		a.logDecision(use, answer, why, rule)
	}
	switch {
	case decision == permission.Deny:
		if reason == permission.PlanModeDenied {
			reason += a.planDenyHint()
		}
		record("deny (rule)", reason, time.Now())
		return false, "Permission denied: " + reason, input, false
	case pre.Permission == "allow":
		record("allow (hook)", pre.Reason, time.Now())
		return true, "", input, true
	case pre.Permission == "ask":
		decision = permission.Ask
	}
	if decision == permission.Allow {
		record("allow (rules or mode)", reason, time.Now())
		return true, "", input, false
	}

	exitPlan := use.Name == permission.ExitPlanTool
	if exitPlan && PlanOf(input) == "" {
		return false, "exit_plan_mode needs the plan: pass it as plan, in Markdown.", input, false
	}
	question := use.Name == permission.AskUserTool
	if question && QuestionOf(input) == "" {
		return false, "ask_user needs the question: pass it as question.", input, false
	}
	// Auto mode: a model judges the call first, and only what it doesn't
	// approve reaches the user. A hook that said "ask" wants the user, and
	// a plan is always the user's to approve.
	autoReason := ""
	if perms.Mode() == permission.ModeAuto && pre.Permission != "ask" && !exitPlan && !question && !permission.UserMemoryMutation(use.Name, input) {
		started := time.Now()
		// A script must not spend its execution budget waiting for the
		// classifier, including a verdict prefetched for this call. Resume
		// before handling the verdict or running the approved tool.
		resume := tools.WaitingForUser(ctx)
		verdict, err := auto.get(ctx, a, use.Name, input)
		resume()
		switch {
		case ctx.Err() != nil:
			return false, "interrupted by user", input, false
		case err != nil:
			autoReason = "the automatic check failed (" + err.Error() + ")"
		case verdict.Allow:
			record("allow (auto)", verdict.Reason, started)
			return true, "", input, false
		default:
			autoReason = verdict.Reason
		}
	}
	// A script's time limit stops while the user decides.
	defer tools.WaitingForUser(ctx)()
	reply := make(chan PermissionReply, 1)
	rule := permission.SuggestRule(use.Name, input)
	if question {
		a.notify("Larik has a question")
	} else {
		a.notify("Larik needs your permission to use " + use.Name)
	}
	asked := time.Now()
	emit(Event{Kind: EvPermission, ToolID: use.ID, ToolName: use.Name, Input: input, SuggestedRule: rule, Cwd: a.opts.Cwd, AutoReason: autoReason, RequestedAt: asked, Reply: reply})
	select {
	case <-ctx.Done():
		record("interrupted", "", asked)
		return false, "interrupted by user", input, false
	case r := <-reply:
		switch {
		case question && r.Allow:
			record("answered", r.Answer, asked)
		case question:
			record("dismissed", r.Reason, asked)
		case exitPlan && r.Allow:
			record("plan approved", "continue in "+string(r.Mode), asked)
		case exitPlan:
			record("plan not approved", r.Reason, asked)
		case !r.Allow:
			record("deny", r.Reason, asked)
		case r.Always && rule != "":
			record("always allow", "", asked)
		default:
			record("allow", "", asked)
		}
		if question {
			if !r.Allow {
				msg := "The user dismissed the question. Proceed with your best judgment and say what you assumed."
				if r.Reason != "" {
					msg += " Their note: " + r.Reason
				}
				return false, msg, input, false
			}
			return true, "", withAnswer(input, r.Answer), true
		}
		if exitPlan {
			if !r.Allow {
				msg := "The user didn't approve the plan, so plan mode stays on. Revise the plan"
				if r.Reason != "" {
					return false, msg + " with their feedback: " + r.Reason, input, false
				}
				return false, msg + ", or ask them what to change.", input, false
			}
			a.approvePlan(r.Mode)
			return true, "", input, true
		}
		if !r.Allow {
			msg := "The user denied this tool call."
			if r.Reason != "" {
				msg += " Their feedback: " + r.Reason
			}
			return false, msg, input, false
		}
		if r.Always && rule != "" {
			perms.AddAllow(rule)
			var err error
			if a.opts.OnAllowRule != nil {
				err = a.opts.OnAllowRule(rule)
			} else {
				err = errors.New("approval persistence is unavailable")
			}
			if err != nil {
				emit(Event{Kind: EvNotice, Text: "Could not save always-allow rule " + rule + ": " + err.Error() + ". It applies only to this session."})
			}
			if r.Persisted != nil {
				select {
				case r.Persisted <- err:
				default:
				}
			}
		}
		return true, "", input, true
	}
}

// validateInput runs a tool's own argument check, when it has one.
// validateInput checks a call's arguments before the tool runs. A tool that
// validates for itself is trusted to; every other tool is held to the schema
// it declares, which is the same contract the model was given.
func validateInput(tool tools.Tool, input json.RawMessage) error {
	if v, ok := tool.(tools.InputValidator); ok {
		return v.ValidateInput(input)
	}
	return tools.ValidateAgainstSchema(tool.Spec(), input)
}

// logDecision appends how a tool call was authorized to the session file.
func (a *Agent) logDecision(use llm.Block, answer, why, rule string) {
	if a.opts.Session == nil {
		return
	}
	d := session.Decision{ToolID: use.ID, Tool: use.Name, Answer: answer, Reason: why, Rule: rule}
	if a.opts.Perms != nil {
		d.Mode = string(a.opts.Perms.Mode())
	}
	a.saveFailed(a.opts.Session.AppendDecision(d))
}
