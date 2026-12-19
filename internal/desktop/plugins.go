package desktop

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
	browserplugin "larik/internal/desktop/plugins/browser"
	databaseplugin "larik/internal/desktop/plugins/database"
	filesplugin "larik/internal/desktop/plugins/files"
	tasksplugin "larik/internal/desktop/plugins/tasks"
	terminalplugin "larik/internal/desktop/plugins/terminal"
)

// Built-ins are registered explicitly so their order is stable in the chooser.
var panePlugins = mustPaneRegistry()

// Host bindings connect registered plugin instances to the Desktop window.
// Plugins render their pane content and use host callbacks for workspace actions.
type desktopPluginBinding struct {
	open    func(*App, *Pane)
	restore func(*App, *Pane, *savedNode)
	render  func(*App, *ui.Context, *colors, *Tab, *Pane, float32)
	keys    func(*App, *ui.Context)
}

// paneBindings is set in init: the bindings' functions reach back to
// code that uses them, as restoring a pane, which a variable's
// initializer may not.
var paneBindings map[string]desktopPluginBinding

func init() { paneBindings = mustPaneBindings() }

// ControlActionKnown lets the CLI reject unknown actions using the same
// catalog the running Desktop host uses.
func ControlActionKnown(action string) bool { return panePlugins.KnownAction(action) }

// ControlOpenKindKnown includes the host-owned empty chooser as well as plugins.
func ControlOpenKindKnown(kind string) bool {
	_, registered := panePlugins.Get(kind)
	return kind == "empty" || registered
}

// ControlHelp keeps CLI documentation aligned with the registered plugins.
func ControlHelp() string {
	var b strings.Builder
	b.WriteString("Usage: larik desktop control [--agent name] workspace list|focus|close | pane open <kind> | pane <id> <action> | task ... | events | access revoke\n")
	b.WriteString("Any pane: pane <id> focus | pane <id> close   (close ends a terminal pane's program)\n")
	b.WriteString("Pane kinds: empty")
	for _, plugin := range panePlugins.All() {
		b.WriteString(" ")
		b.WriteString(plugin.Kind)
	}
	b.WriteString("\nPane actions:\n")
	for _, plugin := range panePlugins.All() {
		fmt.Fprintf(&b, "  %s: %s\n", plugin.Kind, strings.Join(plugin.Actions, ", "))
	}
	b.WriteString("Terminal panes:\n")
	b.WriteString("  pane open terminal --run 'CMD' [--report-to <id>|self]   start CMD in a new pane; it reports working, then done or error;\n")
	b.WriteString("                                   with --report-to, a line is typed into that pane's agent when CMD needs it or ends\n")
	b.WriteString("  pane <id> status                 what programs in the pane report (blocked, working, done, error)\n")
	b.WriteString("  pane <id> wait [--until blocked,done,exit] [--timeout S] [--new]   wait for it to need you, finish or exit\n")
	b.WriteString("Task boards of the AI team's Workspaces:\n")
	b.WriteString("  task list [--role R] [--workspace W]   the tasks; task <id> list shows one in full\n")
	b.WriteString("  task workspaces                    the Workspaces, each a board for a project folder\n")
	b.WriteString("  task roles                         the team's roles\n")
	b.WriteString("  task add --role R --title T [--text INSTRUCTIONS] [--dir D] [--workspace W]   add a task; Desktop runs it when a worker is free;\n")
	b.WriteString("                                   it goes to your own task's Workspace, else to the folder's\n")
	b.WriteString("  task claim --role R                take the next queued task of R yourself\n")
	b.WriteString("  task [<id>] done|fail [--text ...]   report your task's end (the id defaults to $LARIK_TASK_ID)\n")
	b.WriteString("  task <id> approve|reopen|retry|cancel|remove [--text ...]   review or manage a task\n")
	b.WriteString("Events:\n")
	b.WriteString("  events [--pane <id>] [--since SEQ] [--once] [--timeout S]   follow what changes, one JSON object a line:\n")
	b.WriteString("                                   pane.opened, pane.closed, pane.kind, pane.status, pane.program, pane.attention, focus, gap\n")
	return strings.TrimSuffix(b.String(), "\n")
}

func mustPaneRegistry() *pane.Registry {
	r, err := pane.NewRegistry(terminalplugin.Plugin(), browserplugin.Plugin(), filesplugin.Plugin(), databaseplugin.Plugin(), tasksplugin.Plugin())
	if err != nil {
		panic(err)
	}
	return r
}

func mustPaneBindings() map[string]desktopPluginBinding {
	bindings := map[string]desktopPluginBinding{
		"terminal": {
			open: func(a *App, p *Pane) { a.startTerminal(p, 0, 0) },
			render: func(a *App, c *ui.Context, _ *colors, t *Tab, p *Pane, _ float32) {
				a.renderTerminal(c, t, p)
			},
		},
		"browser": {
			open: func(a *App, p *Pane) { a.startBrowser(p) },
			keys: (*App).browserShortcuts,
			restore: func(a *App, p *Pane, node *savedNode) {
				a.startBrowserSaved(p, decodePaneData(node.Data, node.Browser))
			},
			render: func(a *App, c *ui.Context, k *colors, t *Tab, p *Pane, _ float32) {
				a.browserView(c, k, t, p)
			},
		},
		"files": {
			open: func(a *App, p *Pane) { a.startFiles(p) },
			keys: (*App).filesShortcuts,
			restore: func(a *App, p *Pane, node *savedNode) {
				a.startFilesSaved(p, decodePaneData(node.Data, node.Files))
			},
			render: func(a *App, c *ui.Context, _ *colors, _ *Tab, p *Pane, opacity float32) {
				a.filesView(c, p, opacity)
			},
		},
		"database": {
			open: func(a *App, p *Pane) { a.startDatabase(p) },
			keys: (*App).databaseRefreshShortcut,
			restore: func(a *App, p *Pane, node *savedNode) {
				a.startDatabaseSaved(p, decodePaneData(node.Data, node.Database))
			},
			render: func(a *App, c *ui.Context, _ *colors, _ *Tab, p *Pane, opacity float32) {
				a.databaseView(c, p, opacity)
			},
		},
		"tasks": {
			open: func(a *App, p *Pane) { a.startTasks(p, nil) },
			restore: func(a *App, p *Pane, node *savedNode) {
				a.startTasks(p, decodePaneData[tasksplugin.Saved](node.Data, nil))
			},
			render: func(a *App, c *ui.Context, k *colors, t *Tab, p *Pane, _ float32) {
				a.tasksView(c, k, t, p)
			},
		},
	}
	for _, plugin := range panePlugins.All() {
		binding, ok := bindings[plugin.Kind]
		if !ok || binding.open == nil || binding.render == nil || plugin.Kind != "terminal" && binding.restore == nil {
			panic(fmt.Sprintf("pane plugin %q has no Desktop binding", plugin.Kind))
		}
	}
	if len(bindings) != len(panePlugins.All()) {
		panic("Desktop has bindings for unregistered pane kinds")
	}
	return bindings
}

func decodePaneData[T any](raw json.RawMessage, legacy *T) *T {
	if len(raw) == 0 {
		return legacy
	}
	saved := new(T)
	_ = json.Unmarshal(raw, saved)
	return saved
}

// paneOffered tells whether new panes of kind can open in the window: the
// Browser when Settings allows it, and Files and Database only on this
// machine, as they read its disk.
func (a *App) paneOffered(kind string) bool {
	switch kind {
	case "browser":
		return prefs.browserOn()
	case "files", "database", "tasks":
		return !a.isRemote()
	}
	return true
}

func (a *App) startRegisteredPane(p *Pane, kind string) {
	if !a.paneOffered(kind) {
		return
	}
	if binding, ok := paneBindings[kind]; ok {
		binding.open(a, p)
	}
}
