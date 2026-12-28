package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"larik/internal/config"
	"larik/internal/provider"
	"larik/internal/session"
	"larik/internal/subagents"
)

func (a *Agent) tools() []provider.Tool {
	if a.planning() {
		return subagents.FileTools()
	}
	tools := []provider.Tool{a.tool}
	if a.Cfg.Subagents.Enabled && !a.delegating() {
		remaining := a.Cfg.Subagents.MaxTasks - a.subagentStarted
		if remaining > 0 {
			tools = append(tools, subagents.Spec(remaining, a.Cfg.Subagents.MaxTurns))
		}
	}
	return tools
}
func (a *Agent) runSubagents(ctx context.Context, k int, call provider.Call) string {
	if !a.Cfg.Subagents.Enabled {
		return "subagents are Off; enable Read-only subagents in /config first"
	}
	if a.delegating() {
		return "native read-only subagents are not available with delegated agents"
	}
	remaining := a.Cfg.Subagents.MaxTasks - a.subagentStarted
	if remaining <= 0 {
		return "subagent allowance exhausted for this user task"
	}
	tasks, e := subagents.Parse(call.Arguments, remaining)
	if e != nil {
		return "subagents: " + e.Error()
	}
	if e = a.Cfg.Subagents.Validate(); e != nil {
		return "subagents: invalid configuration"
	}
	// Check capability/options before spending allowance or contacting a provider.
	if _, e = provider.ForkReadOnly(a.Prov, a.Cfg.Subagents.MaxOutputTokens); e != nil && a.forkWorker == nil {
		return "subagents: " + e.Error()
	}
	deny := append([]string(nil), a.Cfg.Sandbox.DenyRead...)
	for _, p := range append(config.StateDirs(), a.Sess.Dir) {
		abs, err := filepath.Abs(p)
		if err != nil {
			return "subagents: application state paths could not be resolved"
		}
		deny = append(deny, abs)
	}
	workspace, e := subagents.NewWorkspace(a.Cfg.Workdir, deny)
	if e != nil {
		return "subagents: " + e.Error()
	}
	defer workspace.Close()
	var remainingCost *float64
	if a.Cfg.MaxCostUSD != nil {
		if a.Prices == nil {
			return "subagents: known model prices are required when max_cost_usd is set"
		}
		n := max(0, *a.Cfg.MaxCostUSD-a.Sess.Meta.CostUSD)
		if n <= 0 {
			return "subagents: session reported-cost limit has been reached"
		}
		remainingCost = &n
	}
	firstID := a.subagentStarted + 1
	a.subagentStarted += len(tasks)
	toolID := call.ID
	if toolID == "" {
		toolID = fmt.Sprintf("subagents-%d-%d", a.Sess.Meta.Turn, k)
	}
	a.toolEvent(provider.ToolEvent{ID: toolID, Name: "subagents", Command: "subagents", Description: fmt.Sprintf("Run %d read-only analysis worker(s)", len(tasks)), State: "running"})
	if a.Ev.ToolStart != nil {
		a.Ev.ToolStart("subagents", fmt.Sprintf("Run %d read-only analysis worker(s)", len(tasks)))
	}
	a.stage("running_subagents", 0)
	prices := a.Prices
	cost := func(u provider.Usage) float64 {
		if u.CostUSD > 0 {
			return u.CostUSD
		}
		if prices == nil {
			return 0
		}
		return (float64(max(0, u.Input-u.Cached))*prices.In + float64(u.Cached)*prices.Cached + float64(u.Output)*prices.Out) / 1e6
	}
	batch, e := subagents.Run(ctx, tasks, subagents.Options{Settings: a.Cfg.Subagents, Workspace: workspace, ApprovedContext: a.FirstContext, CachePrefix: fmt.Sprintf("%s/step-%d-call-%d", a.Sess.Meta.SessionID, a.Sess.Meta.Turn, k), FirstID: firstID, RemainingCost: remainingCost, Cost: cost,
		WorkerStart: func(ctx context.Context, id int, t subagents.Task) context.Context {
			return a.traceWorkerStart(ctx, id, t.Name, t.Prompt)
		},
		WorkerEnd: a.traceWorkerEnd, FileCall: a.traceWorkerFile, NewSender: func(id int) (provider.Provider, subagents.Sender, error) {
			fork := a.forkWorker
			if fork == nil {
				fork = func() (provider.Provider, error) {
					return provider.ForkReadOnly(a.Prov, a.Cfg.Subagents.MaxOutputTokens)
				}
			}
			p, e := fork()
			if e != nil {
				return nil, nil, e
			}
			child := &Agent{Cfg: a.Cfg, Prov: p, Sess: &session.Session{}} // in-memory only: no child snapshots, shell or transcript editing
			child.traceW.Store(a.tr())                                     // its model calls go into the same trace
			send := func(ctx context.Context, req provider.Request) (*provider.Response, error) {
				child.Sess.Meta.Turn++
				return child.call(ctx, req, nil)
			}
			return p, send, nil
		}})
	out := ""
	if e != nil {
		out = "subagents: " + e.Error()
	} else {
		parentContext := a.Sess.Meta.LastContext
		parentSource, parentTurn := a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn
		a.account(batch.Usage)
		a.Sess.Meta.LastContext = parentContext
		a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = parentSource, parentTurn
		a.Sess.Meta.SubagentCalls += len(tasks)
		a.Sess.Meta.SubagentRequests += batch.Requests
		out = batch.JSON()
		if dir := filepath.Dir(a.Sess.OutPath(k)); dir != "" {
			if e := os.WriteFile(a.Sess.OutPath(k), []byte(out), 0o600); e != nil {
				a.notice("could not save the bounded subagent result artifact")
			}
		}
	}
	a.stage("waiting_provider", 0)
	state := "finished" // individual worker outcomes are retained in the batch result
	if e != nil {
		state = "failed"
	}
	if ctx.Err() != nil {
		state = "interrupted"
	}
	a.toolEvent(provider.ToolEvent{ID: toolID, State: state, Result: out})
	if a.Ev.ToolEnd != nil {
		a.Ev.ToolEnd(out)
	}
	return out
}
