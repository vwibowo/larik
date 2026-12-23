package team

import (
	"fmt"
	"maps"
)

// QueueReason describes the first admission check keeping an open task queued.
// It is derived, not persisted: reasons change with worker and repository state.
// Code is stable for callers; Message is for people. Ready and pending are not
// blockers: they mean the task awaits a dispatch round.
type QueueReason struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	BlockingTask int    `json:"blockingTask,omitempty"`
	Used         int    `json:"used,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}

type queueSnapshot struct {
	runner  *runnerBox
	version uint64
	reasons map[int]QueueReason
}

type admission struct {
	cfg         Config
	role        Role
	scope, repo string
	reason      QueueReason
}

// admission uses the same checks for starting, claiming and explaining tasks.
// Only the dispatch goroutine (or a Claim holding tickMu) may call it: resolving
// repositories can run git. UI/API readers consume the published snapshot.
func (d *Dispatcher) admission(t Task, counts *workerCounts, global Config, roots map[string]string, automatic bool) admission {
	p := admission{}
	switch {
	case global.Paused:
		p.reason = QueueReason{Code: "paused", Message: "Team paused"}
		return p
	case automatic && d.getRunner() == nil:
		p.reason = QueueReason{Code: "session-server", Message: "Waiting for session server"}
		return p
	case counts.total >= global.Workers:
		p.reason = slotReason("worker-limit", "Worker limit reached", counts.total, global.Workers)
		return p
	}
	p.cfg = d.opts.Config(t.Dir).Normalized()
	p.scope = d.opts.ConfigScope(t.Dir)
	var ok bool
	p.role, ok = p.cfg.Role(t.Role)
	if !ok {
		p.reason = QueueReason{Code: "missing-role", Message: "the team has no role @" + t.Role}
		return p
	}
	if reason := counts.scopeReason(p.cfg, p.role, p.scope); reason.Code != "" {
		p.reason = reason
		return p
	}
	p.repo = t.Repo
	if p.repo == "" {
		root, seen := roots[t.Dir]
		if !seen {
			root = RepoRoot(t.Dir)
			roots[t.Dir] = root
		}
		p.repo = root
	}
	if p.repo != "" {
		b := d.opts.Board
		b.mu.Lock()
		blocker := 0
		if held := b.holder(p.repo, t.ID); held != nil {
			blocker = held.ID
		}
		b.mu.Unlock()
		if blocker != 0 {
			p.reason = QueueReason{Code: "repository-busy", Message: fmt.Sprintf("Repository busy — task #%d still holds it", blocker), BlockingTask: blocker}
			return p
		}
	}
	p.reason = QueueReason{Code: "ready", Message: "Ready to start"}
	return p
}

func slotReason(code, label string, used, limit int) QueueReason {
	return QueueReason{Code: code, Message: fmt.Sprintf("%s — %d of %d slots occupied", label, used, limit), Used: used, Limit: limit}
}

func (c *workerCounts) scopeReason(cfg Config, role Role, scope string) QueueReason {
	if cfg.Paused {
		return QueueReason{Code: "project-paused", Message: "Project team paused"}
	}
	if c.projects[scope] >= cfg.Workers {
		return slotReason("project-limit", "Project worker limit reached", c.projects[scope], cfg.Workers)
	}
	if role.Max > 0 && c.roles[roleScope{scope, role.Handle}] >= role.Max {
		return slotReason("role-limit", "Role limit reached for @"+role.Handle, c.roles[roleScope{scope, role.Handle}], role.Max)
	}
	return QueueReason{}
}

// refreshQueue publishes derived reasons after scheduling, so they reflect the
// workers just started. A reason-only change must redraw even without a save.
func (d *Dispatcher) refreshQueue(roots map[string]string) bool {
	tasks, version := d.opts.Board.snapshot()
	runner := d.runner.Load()
	counts := d.workerCounts(tasks)
	global := d.Config()
	reasons := make(map[int]QueueReason)
	for _, t := range tasks {
		if t.State == Open {
			reasons[t.ID] = d.admission(t, counts, global, roots, true).reason
		}
	}
	old := d.queue.Load()
	changed := (old == nil && len(reasons) > 0) || (old != nil &&
		(!maps.Equal(old.reasons, reasons) || (len(reasons) > 0 && (old.version != version || old.runner != runner))))
	d.queue.Store(&queueSnapshot{version: version, runner: runner, reasons: reasons})
	return changed
}

// Snapshot is the board with queue explanations from the latest dispatch round.
// It performs no git/config I/O and never waits for a worker to start. If the
// board changed since publication, it reports pending rather than stale blockers.
func (d *Dispatcher) Snapshot() []Task {
	tasks, version := d.opts.Board.snapshot()
	published := d.queue.Load()
	runner := d.runner.Load()
	for i := range tasks {
		if tasks[i].State != Open {
			continue
		}
		reason := QueueReason{Code: "pending", Message: "Queued for dispatch"}
		if published != nil && published.version == version && published.runner == runner {
			if r, ok := published.reasons[tasks[i].ID]; ok {
				reason = r
			}
		}
		tasks[i].Queue = &reason
	}
	return tasks
}
