package subagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"larik/internal/agent"
	"larik/internal/llm"
	"larik/internal/pathpolicy"
	"larik/internal/permission"
	"larik/internal/session"
	"larik/internal/textutil"
	"larik/internal/tools"
	"larik/internal/worktree"
)

type taskChange struct {
	Worktree *worktree.Worktree `json:"worktree"`
	Base     string             `json:"base"`
	Patch    string             `json:"patch"`
	Review   string             `json:"review"`
}

// Control is per session. Its state, model execution and filesystem work never
// run under Agent.mu. Children do not receive this tool, bounding depth to one.
type Control struct {
	Concurrent, MaxTurns int
	ConfigDir            string
	// Trusted reports whether project instruction files may reach the
	// children's prompts; nil means no.
	Trusted                       func() bool
	Resolve                       Resolver
	Root, WorktreeRoot, StatePath string
	mu                            sync.Mutex
	changes                       map[string]*taskChange
	slots                         chan struct{}
	integrate                     sync.Mutex
}

func (t *Control) ReadOnly() bool     { return true }
func (t *Control) Spec() llm.ToolSpec { return (agent.TaskTool{}).Spec() }
func (t *Control) load() error {
	if t.changes != nil {
		return nil
	}
	loaded := map[string]*taskChange{}
	if t.StatePath != "" {
		data, e := os.ReadFile(t.StatePath)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil {
			if e = json.Unmarshal(data, &loaded); e != nil {
				return e
			}
			if loaded == nil {
				return fmt.Errorf("task state must be an object")
			}
		}
	}
	limit := t.Concurrent
	if limit <= 0 {
		limit = 4
	}
	t.changes = loaded
	t.slots = make(chan struct{}, limit)
	return nil
}
func (t *Control) save() error {
	if t.StatePath == "" {
		return nil
	}
	b, e := json.Marshal(t.changes)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(t.StatePath), ".tasks-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(name, t.StatePath)
}
func (t *Control) Run(ctx context.Context, env *tools.Env, input json.RawMessage) tools.Result {
	fail := func(e error) tools.Result { return tools.Result{Content: e.Error(), IsError: true} }
	var in struct{ Action, Prompt, Kind, Model, ID, Review string }
	if e := json.Unmarshal(input, &in); e != nil {
		return fail(e)
	}
	parent, _, ok := agent.FromContext(ctx)
	if !ok {
		return fail(fmt.Errorf("task requires an agent"))
	}
	t.mu.Lock()
	if t.StatePath == "" && parent.SessionPath() != "" {
		t.StatePath = parent.SessionPath() + ".tasks.json"
	}
	e := t.load()
	var retained []string
	for id := range t.changes {
		retained = append(retained, id)
	}
	t.mu.Unlock()
	parent.ReserveTaskIDs(retained)
	if e != nil {
		return fail(e)
	}
	switch in.Action {
	case "list":
		b, _ := json.Marshal(map[string]any{"jobs": parent.BackgroundTasks(), "retained_writers": retained})
		return tools.Result{Content: string(b)}
	case "wait":
		t.mu.Lock()
		saved := t.changes[in.ID]
		t.mu.Unlock()
		if saved != nil {
			return tools.Result{Content: "Completed writer retained; inspect its diff before integration."}
		}
		var ids []string
		if in.ID != "" {
			ids = []string{in.ID}
		}
		return waitTasks(ctx, parent, ids)
	case "cancel":
		if e := parent.StopBackground(in.ID); e != nil {
			return fail(e)
		}
		return tools.Result{Content: "Cancelled " + in.ID}
	case "diff", "integrate":
		t.integrate.Lock()
		defer t.integrate.Unlock()
		unlock := worktree.Lock(t.Root)
		defer unlock()
		t.mu.Lock()
		change := t.changes[in.ID]
		t.mu.Unlock()
		if change == nil || change.Worktree == nil {
			return fail(fmt.Errorf("no completed writer changes for %s", in.ID))
		}
		patch, e := change.Worktree.Patch(ctx, change.Base)
		if e != nil {
			return fail(e)
		}
		sum := sha256.Sum256([]byte(patch))
		review := hex.EncodeToString(sum[:])
		if in.Action == "diff" {
			t.mu.Lock()
			change.Patch, change.Review = patch, review
			e = t.save()
			t.mu.Unlock()
			if e != nil {
				return fail(e)
			}
			return tools.Result{Content: "Review: " + review + "\n" + patch}
		}
		if parent.Perms().Mode() != permission.ModeBuild && parent.Perms().Mode() != permission.ModeYolo {
			return fail(fmt.Errorf("integration requires Build or Yolo"))
		}
		if in.Review == "" || in.Review != change.Review || review != in.Review {
			return fail(fmt.Errorf("inspect the current diff before integration"))
		}
		if patch == "" {
			return tools.Result{Content: "No changes to integrate."}
		}
		changed, e := change.Worktree.ChangedPaths(ctx, change.Base)
		if e != nil {
			return fail(e)
		}
		for _, name := range changed {
			if name == "" {
				continue
			}
			if _, e := pathpolicy.WritePath(t.Root, name); e != nil {
				return fail(e)
			}
			args, _ := json.Marshal(map[string]string{"path": filepath.Join(t.Root, name)})
			if d, why := parent.Perms().Decide(permission.Call{Tool: "edit", Input: args}); d != permission.Allow {
				return fail(fmt.Errorf("integration denied: %s", why))
			}
			if env.BeforeWrite != nil {
				if e := env.BeforeWrite(filepath.Join(t.Root, name)); e != nil {
					return fail(e)
				}
			}
		}
		if env.WillWrite != nil {
			env.WillWrite()
		}
		if e := worktree.ApplyPatch(ctx, t.Root, patch); e != nil {
			return fail(fmt.Errorf("integration failed; retained worktree: %w", e))
		}

		t.mu.Lock()
		delete(t.changes, in.ID)
		e = t.save()
		t.mu.Unlock()
		if e != nil {
			return fail(e)
		}
		return tools.Result{Content: "Integrated reviewed changes; no commit created."}
	case "spawn":
		if strings.TrimSpace(in.Prompt) == "" {
			return fail(fmt.Errorf("spawn requires prompt"))
		}
		if in.Kind == "" {
			in.Kind = "research"
		}
		if in.Kind != "research" && in.Kind != "build" {
			return fail(fmt.Errorf("invalid task kind"))
		}
		if in.Kind == "build" && (parent.Perms().Mode() == permission.ModePlan || parent.Perms().Mode() == permission.ModeChat) {
			return fail(fmt.Errorf("read-only mode cannot spawn writers"))
		}
		var w *worktree.Worktree
		var base string
		if in.Kind == "build" {
			if t.Root == "" {
				return fail(fmt.Errorf("writer tasks require Git"))
			}
			w, e = worktree.Create(ctx, t.WorktreeRoot, t.Root)
			if e != nil {
				return fail(e)
			}
			base, e = w.Snapshot(ctx, t.Root)
			if e != nil {
				_ = w.Remove(ctx)
				return fail(e)
			}
		}
		p, model := parent.Provider(), parent.Model()
		if in.Model != "" && in.Model != "inherit" {
			if t.Resolve == nil {
				if w != nil {
					_ = w.Remove(ctx)
				}
				return fail(fmt.Errorf("model resolver unavailable"))
			}
			p, model, e = t.Resolve(in.Model)
			if e != nil {
				if w != nil {
					_ = w.Remove(ctx)
				}
				return fail(e)
			}
		}
		// StartBackground starts a goroutine; use a gate to publish the ID before
		// that goroutine records its result.
		ready := make(chan struct{})
		var id string
		label := TaskLabel(in.Kind, in.Prompt)
		id, e = parent.StartBackground(label, func(childCtx context.Context, notify func(agent.Event)) (string, bool) {
			<-ready
			select {
			case t.slots <- struct{}{}:
				defer func() { <-t.slots }()
			case <-childCtx.Done():
				if w != nil {
					cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
					_ = w.Remove(cleanup)
					stop()
				}
				return "cancelled", true
			}
			registry := tools.NewRegistry(tools.Bash{}, agent.ContextTool{})
			cwd := parent.Cwd()
			if w != nil {
				cwd = w.Path
			}
			maxTurns := t.MaxTurns
			if maxTurns <= 0 {
				maxTurns = 100
			}
			var transcript *session.Session
			if path := parent.SessionPath(); path != "" {
				var err error
				transcript, err = session.Create(path+".agents", session.Meta{Cwd: cwd, Provider: p.Name(), Model: model})
				if err != nil {
					return err.Error(), true
				}
				defer transcript.Close()
			}
			child := parent.Spawn(agent.SpawnOptions{Session: transcript, Type: in.Kind, Label: label, Provider: p, Model: model, System: agent.BuildPrompt(cwd, agent.GitRoot(cwd), t.ConfigDir, t.Trusted != nil && t.Trusted()) + "\nReturn a concise final report to the parent. Do not create commits.", Cwd: cwd, Tools: registry, MaxTurns: maxTurns, ReadOnly: in.Kind == "research"})
			var final string
			failed := false
			for event := range child.Run(childCtx, in.Prompt) {
				switch event.Kind {
				case agent.EvAssistant:
					if event.Message != nil {
						final = event.Message.Text()
					}
				case agent.EvUsage:
					parent.AddSubagentUsage(model, event.Usage.Turn)
				case agent.EvDone:
					if event.StopReason != "end_turn" && event.StopReason != "stop" {
						failed = true
					}
				case agent.EvError:
					failed = true
					final = event.Text
				case agent.EvPermission, agent.EvNotice, agent.EvToolStart, agent.EvToolEnd:
					// Name the task and its model, so the user sees whose
					// call or question this is.
					event.TaskID = id
					if event.Agent == "" {
						event.Agent = label
					}
					if event.Model == "" {
						event.Model = model
					}
					notify(event)
				}
			}
			if w != nil {
				t.mu.Lock()
				t.changes[id] = &taskChange{Worktree: w, Base: base}
				err := t.save()
				t.mu.Unlock()
				if err != nil {
					return final + "\nCould not persist task: " + err.Error(), true
				}
				final += "\nWriter changes retained. Inspect task diff before integration."
			}
			return final, failed
		})
		close(ready)
		if e != nil {
			if w != nil {
				_ = w.Remove(ctx)
			}
			return fail(e)
		}
		parent.RecordDelegation()
		return tools.Result{Content: "Started " + id}
	default:
		return fail(fmt.Errorf("unknown task action"))
	}
}

// TaskLabel names a spawned task in the task list, on its children's events
// and in its notification: its kind and the first line of its prompt,
// shortened, so parallel tasks of one kind can be told apart.
func TaskLabel(kind, prompt string) string {
	if kind == "" {
		kind = "research"
	}
	line := strings.TrimSpace(textutil.FirstLine(prompt))
	if r := []rune(line); len(r) > 60 {
		line = strings.TrimSpace(string(r[:59])) + "…"
	}
	if line == "" {
		return kind
	}
	return kind + ": " + line
}

// defaultWait bounds a task wait; results that come later still arrive as
// notifications.
const defaultWait = 10 * time.Minute

// waitTasks blocks until the given background jobs (all unfinished ones
// when ids is empty) finish or defaultWait passes, and reports each one.
func waitTasks(ctx context.Context, parent *agent.Agent, ids []string) tools.Result {
	wctx, cancel := context.WithTimeout(ctx, defaultWait)
	defer cancel()
	tasks, err := parent.WaitBackground(wctx, ids)
	if err != nil && len(tasks) == 0 {
		return tools.Result{Content: err.Error(), IsError: true}
	}
	if len(tasks) == 0 {
		return tools.Result{Content: "No background tasks to wait for."}
	}
	var b strings.Builder
	for i, t := range tasks {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if t.Status == agent.BgRunning {
			fmt.Fprintf(&b, "<task id=%q agent=%q status=\"still running\" elapsed=%q/>", t.ID, t.Label, time.Since(t.Started).Round(time.Second))
			continue
		}
		fmt.Fprintf(&b, "<task id=%q agent=%q status=%q>\n%s\n</task>", t.ID, t.Label, t.Status, t.Result)
	}
	if ctx.Err() != nil {
		b.WriteString("\n\n(wait interrupted by user)")
	}
	return tools.Result{Content: tools.Truncate(b.String(), tools.MaxOutputBytes*2)}
}
