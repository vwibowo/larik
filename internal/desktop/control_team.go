package desktop

import (
	"errors"
	"fmt"
	"path/filepath"

	"larik/internal/desktop/team"
)

// controlledTask is a task as control commands show it.
type controlledTask struct {
	ID           int               `json:"id"`
	Title        string            `json:"title"`
	Role         string            `json:"role"`
	State        string            `json:"state"`
	Workspace    int               `json:"workspace,omitempty"`
	Dir          string            `json:"dir"`
	Instructions string            `json:"instructions,omitempty"`
	Branch       string            `json:"branch,omitempty"`
	Base         string            `json:"base,omitempty"`
	ReviewOf     int               `json:"reviewOf,omitempty"`
	Attempts     int               `json:"attempts,omitempty"`
	Rounds       int               `json:"rounds,omitempty"`
	Note         string            `json:"note,omitempty"`
	Summary      string            `json:"summary,omitempty"`
	Log          []string          `json:"log,omitempty"`
	Queue        *team.QueueReason `json:"queue,omitempty"`
}

func taskInfo(t team.Task, full bool) controlledTask {
	out := controlledTask{ID: t.ID, Title: t.Title, Role: t.Role, State: string(t.State), Workspace: t.Workspace, Dir: t.Dir, Branch: t.Branch, Base: t.Base,
		ReviewOf: t.ReviewOf, Attempts: t.Attempts, Rounds: t.Rounds, Note: t.Note, Summary: t.Summary, Queue: t.Queue}
	if full {
		out.Instructions, out.Log = t.Instructions, t.Log
	}
	return out
}

type controlledWorkspace struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Dir   string `json:"dir"`
	Tasks int    `json:"tasks"`
}

type controlledRole struct {
	Handle  string `json:"handle"`
	Name    string `json:"name"`
	Agent   string `json:"agent"`
	Model   string `json:"model,omitempty"`
	Command string `json:"command"`
	Branch  bool   `json:"branch,omitempty"`
	Reviews bool   `json:"reviews,omitempty"`
}

// controlTask answers the task.* requests of the AI team's board. The team
// works on this computer, whichever machine the window shows.
func (a *App) controlTask(request controlRequest) controlResponse {
	if a.team == nil {
		return controlResponse{Error: a.teamUnavailable()}
	}
	switch request.Op {
	case "task.list":
		tasks := a.team.Snapshot()
		out := make([]controlledTask, 0, len(tasks))
		for _, t := range tasks {
			if request.Task != 0 && t.ID != request.Task {
				continue
			}
			if request.Role != "" && t.Role != request.Role {
				continue
			}
			if request.Workspace != 0 && t.Workspace != request.Workspace {
				continue
			}
			out = append(out, taskInfo(t, request.Task != 0))
		}
		return controlResponse{Data: out}
	case "task.workspaces":
		tasks := a.team.Snapshot()
		ws := a.team.Board().Workspaces()
		out := make([]controlledWorkspace, 0, len(ws))
		for _, w := range ws {
			n := 0
			for _, t := range tasks {
				if t.Workspace == w.ID {
					n++
				}
			}
			out = append(out, controlledWorkspace{ID: w.ID, Name: w.Name, Dir: w.Dir, Tasks: n})
		}
		return controlResponse{Data: out}
	case "task.roles":
		cfg := teamFor(request.Base).Normalized()
		out := make([]controlledRole, 0, len(cfg.Roles))
		for _, r := range cfg.Roles {
			run, _ := r.Launch()
			out = append(out, controlledRole{Handle: r.Handle, Name: r.Name, Agent: r.AgentID(), Model: r.Model, Command: run, Branch: r.Branch, Reviews: r.Reviews})
		}
		return controlResponse{Data: out}
	case "task.add":
		dir := request.Dir
		if dir == "" {
			dir = request.Base
		} else if !filepath.IsAbs(dir) && request.Base != "" {
			dir = filepath.Join(request.Base, dir)
		}
		dir, err := existingDirectory(dir)
		if err != nil {
			return controlError(err)
		}
		ws, err := a.taskWorkspace(request.Workspace, dir)
		if err != nil {
			return controlError(err)
		}
		t, err := a.team.Add(team.NewTask{Title: request.Title, Instructions: request.Text, Role: request.Role, Dir: dir, Workspace: ws})
		if err != nil {
			return controlError(err)
		}
		return controlResponse{Data: taskInfo(t, false)}
	case "task.claim":
		if request.Role == "" {
			return controlError(errors.New("--role is required"))
		}
		t, ok := a.team.Claim(request.Role, request.Agent)
		if !ok {
			return controlResponse{Data: map[string]any{"claimed": false}}
		}
		a.team.Poke()
		return controlResponse{Data: taskInfo(t, true)}
	case "task.remove":
		removed := a.team.Remove(request.Task)
		if len(removed) == 0 {
			return controlError(fmt.Errorf("task %d is not finished, or there is none", request.Task))
		}
		return controlResponse{Data: map[string]any{"removed": request.Task}}
	case "task.do":
		t, err := a.team.Do(request.Task, request.Action, request.Text)
		if err != nil {
			return controlError(err)
		}
		return controlResponse{Data: taskInfo(t, false)}
	}
	return controlResponse{Error: "unknown Desktop control operation"}
}

// taskWorkspace is the workspace a task an agent adds goes to: the one it
// names, else the one of the task's folder, else a new one for the folder,
// which the sidebar then shows.
func (a *App) taskWorkspace(id int, dir string) (int, error) {
	if id != 0 {
		if _, ok := a.team.Board().Workspace(id); !ok {
			return 0, fmt.Errorf("there is no workspace %d; task workspaces lists them", id)
		}
		return id, nil
	}
	if w, ok := a.workspaceFor(dir); ok {
		return w.ID, nil
	}
	w, err := a.team.Board().AddWorkspace("", dir)
	if err == nil {
		a.changed()
	}
	return w.ID, err
}
