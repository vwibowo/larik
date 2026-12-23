// Package tasks is the Task Board pane: the tasks of one Workspace of the
// AI team, a line to add more, and what each one did. The board itself lives
// in package team; the pane only shows it.
package tasks

import (
	"encoding/json"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

func Plugin() pane.Plugin {
	return pane.Plugin{Kind: "tasks", Name: "Task Board", Detail: "Tasks for your AI team, each run by a CLI agent on its own branch",
		Glyph: "users", Shortcut: "K", Key: ui.KeyK,
		Settings: pane.SettingsSection{Order: 8, Group: "Agents", Keywords: "team workspace task board roles engineer tech lead planner architect reviewer workers attempts timeout branch claude codex gemini"}}
}

// State is a Task Board pane's own state: what the user is typing, and the
// task they opened.
type State struct {
	// Workspace is the workspace whose board the pane shows.
	Workspace int
	// Name is the workspace's, as the board last showed it, for the pane's
	// label.
	Name string
	// Draft is the line that adds a task: "@engineer upgrade the deps".
	Draft string
	// Dir is the folder new tasks work in.
	Dir string
	// Open is the task whose details show, or 0.
	Open int
	// Folded are the states whose section is folded.
	Folded map[string]bool
	// MentionSel is the role chosen in the list a mention being typed
	// shows; MentionHidden tells that Escape closed it, Mention that it
	// shows.
	MentionSel    int
	MentionHidden bool
	Mention       bool
	// Notes is what the user writes to send a task in review back.
	Notes string
	Err   string
	// Focus asks the view to focus the draft line once.
	Focus bool
	// EditID is the queued task being edited, or 0; the Edit fields are
	// its draft, and EditErr why saving it failed. They are not saved.
	EditID                                 int
	EditTitle, EditText, EditRole, EditDir string
	EditErr                                string
	// EditRoles caches the effective team of the editor's draft folder.
	// Its generation rejects asynchronous results from canceled/older drafts.
	EditRoles           []string
	EditRolesErr        string
	EditRolesLoading    bool
	EditRolesGeneration uint64
}

func (*State) Kind() string { return "tasks" }

// Saved is what the layout keeps of the pane.
type Saved struct {
	Dir       string `json:"dir,omitempty"`
	Workspace int    `json:"workspace,omitempty"`
}

func (s *State) Save() json.RawMessage {
	b, _ := json.Marshal(Saved{Dir: s.Dir, Workspace: s.Workspace})
	return b
}

func (*State) Close() {}
