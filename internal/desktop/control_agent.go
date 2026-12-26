package desktop

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	databasepane "larik/internal/desktop/plugins/database"
	database "larik/internal/desktop/plugins/database/data"
	filespane "larik/internal/desktop/plugins/files"
	terminalplugin "larik/internal/desktop/plugins/terminal"
)

type controlledPane struct {
	ID   int    `json:"id"`
	Tab  int    `json:"tab"`
	Kind string `json:"kind"`
	Dir  string `json:"dir,omitempty"`
	URL  string `json:"url,omitempty"`
	SID  string `json:"session,omitempty"`
	// Profile is a Database pane's connection, named only when it allows
	// agent access.
	Profile string `json:"profile,omitempty"`
	// Status is what programs in a terminal pane report as OSC 7501;
	// Attention tells that the pane has something for the user that they
	// have not looked at, or a program waits for them.
	Status    *controlledStatus `json:"status,omitempty"`
	Attention bool              `json:"attention,omitempty"`
}

type controlledStatus struct {
	State string `json:"state"`
	Kind  string `json:"kind,omitempty"`
	App   string `json:"app,omitempty"`
	Title string `json:"title,omitempty"`
	Msg   string `json:"msg,omitempty"`
}

func paneKind(p *Pane) string {
	switch {
	case p.empty:
		return "empty"
	case p.unavailableKind != "":
		return p.unavailableKind
	case p.instance != nil:
		return p.instance.Kind()
	default:
		return "unknown"
	}
}

func paneInfo(p *Pane) controlledPane {
	info := controlledPane{ID: p.ID, Tab: p.Tab.ID, Kind: paneKind(p), Dir: p.info.Dir, SID: p.SID}
	if p.browserState() != nil {
		info.URL = p.browserState().URL
	}
	if r, ok := p.agentStatus(); ok {
		info.Status = controlStatusOf(r)
	}
	info.Attention = p.attention || p.blocked()
	return info
}

// controlPaneInfo is paneInfo with what only the App knows: a Database
// pane's connection, when agents may use it.
func (a *App) controlPaneInfo(p *Pane) controlledPane {
	info := paneInfo(p)
	if d := p.databaseState(); d != nil && d.Profile != "" && a.dbStore != nil && a.dbStore.Manager().AgentAllowed(d.Profile) {
		info.Profile = d.Profile
	}
	return info
}

func (a *App) controlPane(id int) (*Pane, error) {
	if id <= 0 {
		return nil, errors.New("a pane ID is required")
	}
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.ID == id && !p.closed {
				return p, nil
			}
		}
	}
	return nil, fmt.Errorf("pane %d not found", id)
}

func (a *App) controlTab(id int) (*Tab, error) {
	if id == 0 {
		if t := a.tab(); t != nil {
			return t, nil
		}
		return nil, errors.New("no Desktop tab is open")
	}
	for _, t := range a.tabs {
		if t.ID == id {
			return t, nil
		}
	}
	return nil, fmt.Errorf("tab %d not found", id)
}

func (a *App) controlList() any {
	type tabInfo struct {
		ID     int              `json:"id"`
		Name   string           `json:"name,omitempty"`
		Active bool             `json:"active"`
		Focus  int              `json:"focus"`
		Panes  []controlledPane `json:"panes"`
	}
	out := make([]tabInfo, 0, len(a.tabs))
	for i, t := range a.tabs {
		item := tabInfo{ID: t.ID, Name: t.Name, Active: i == a.active, Panes: []controlledPane{}}
		if t.Focus != nil {
			item.Focus = t.Focus.ID
		}
		for _, p := range t.panes() {
			item.Panes = append(item.Panes, a.controlPaneInfo(p))
		}
		out = append(out, item)
	}
	return out
}

func controlError(err error) controlResponse {
	if err == nil {
		return controlResponse{}
	}
	return controlResponse{Error: err.Error()}
}

func (a *App) handleControl(request controlRequest) controlResponse {
	if request.Op == "open_database" {
		dir, err := existingDirectory(request.Dir)
		if err != nil {
			return controlError(err)
		}
		return controlError(a.openDatabaseControlled(dir))
	}
	if request.Op == "access.revoke" {
		if err := validateAgentName(request.Agent); err != nil {
			return controlError(err)
		}
		if a.win == nil {
			return controlResponse{Error: "Desktop grant revocation requires an open window"}
		}
		result, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win,
			Title: "Revoke Desktop agent access?", Message: "Revoke access for " + request.Agent + "? Its saved credential will stop working.",
			Buttons: []string{"Cancel", "Revoke"}, DefaultButton: 0, CancelButton: 0})
		if err != nil || result.Button != 1 {
			return controlResponse{Error: "Desktop grant revocation cancelled"}
		}
		return controlError(revokeGrant(request.Agent))
	}
	// Phone pairing needs no agent grant: the code shows only on Desktop's
	// screen, and revoking asks the person first.
	if strings.HasPrefix(request.Op, "phone.") {
		return a.controlPhone(request)
	}
	token, err := a.authorizeControl(request)
	if err != nil {
		return controlError(err)
	}
	if request.Op == "access.request" {
		return controlResponse{Token: token, Data: map[string]bool{"granted": true}}
	}
	response := a.runControl(request)
	response.Token = token
	return response
}

func (a *App) runControl(request controlRequest) controlResponse {
	switch request.Op {
	case "list":
		return controlResponse{Data: a.controlList()}
	case "open":
		return a.controlOpen(request)
	case "focus":
		p, err := a.controlPane(request.Pane)
		if err != nil {
			return controlError(err)
		}
		for i, t := range a.tabs {
			if t == p.Tab {
				a.active = i
				break
			}
		}
		p.Tab.setFocus(p)
		a.focusReq = p
		if a.win != nil {
			a.win.Focus()
		}
		a.changed()
		return controlResponse{Data: a.controlPaneInfo(p)}
	case "close":
		p, err := a.controlPane(request.Pane)
		if err != nil {
			return controlError(err)
		}
		a.closePane(p, closeControl)
		return controlResponse{Data: map[string]any{"closed": request.Pane}}
	case "terminal.read", "terminal.send":
		return a.controlTerminal(request)
	case "terminal.status":
		return a.controlStatus(request)
	case "task.list", "task.workspaces", "task.add", "task.do", "task.claim", "task.remove", "task.roles":
		return a.controlTask(request)
	default:
		return controlResponse{Error: "unknown Desktop control operation"}
	}
}

func (a *App) controlOpen(request controlRequest) controlResponse {
	if !ControlOpenKindKnown(request.Kind) {
		return controlResponse{Error: "unknown pane kind"}
	}
	if request.Kind == "browser" && request.URL != "" && !browserAllowed(browserURL(request.URL)) {
		return controlResponse{Error: "invalid browser URL"}
	}
	if request.Kind == "browser" && !prefs.browserOn() {
		return controlResponse{Error: "Browser is disabled in Desktop Settings"}
	}
	if !a.paneOffered(request.Kind) {
		return controlResponse{Error: "the window is showing " + a.currentMachine().Name + ", where " + request.Kind + " panes are not available; switch it to " + thisMachine()}
	}
	if request.Profile != "" {
		if request.Kind != "database" {
			return controlResponse{Error: "--profile only works with: pane open database"}
		}
		a.ensureDatabaseStore()
		if !a.dbStore.Manager().AgentAllowed(request.Profile) {
			return controlResponse{Error: "database profile not available"}
		}
	}
	if request.Run != "" {
		if request.Kind != "terminal" {
			return controlResponse{Error: "--run is only for terminal panes"}
		}
		if err := validateRun(request.Run); err != nil {
			return controlError(err)
		}
	}
	var supervisor *Pane
	if request.ReportTo != "" {
		if request.Run == "" {
			return controlResponse{Error: "--report-to only works with --run"}
		}
		var err error
		if supervisor, err = a.reportTarget(request); err != nil {
			return controlError(err)
		}
	}
	dir := request.Dir
	if dir == "" {
		dir = a.currentDir()
	}
	dir, err := a.controlDirectory(dir, request.Base)
	if err != nil {
		return controlError(err)
	}
	var t *Tab
	if request.Tab == 0 && len(a.tabs) == 0 {
		t = a.newTab(dir)
	} else {
		t, err = a.controlTab(request.Tab)
		if err != nil {
			return controlError(err)
		}
		for i, tab := range a.tabs {
			if tab == t {
				a.active = i
				break
			}
		}
		if t.Focus == nil || !t.Focus.empty {
			a.split(false)
		}
	}
	p := t.Focus
	if p == nil || !p.empty {
		return controlResponse{Error: "could not create pane"}
	}
	p.startDir, p.info.Dir = dir, dir
	if request.Kind == "browser" {
		a.startBrowserSaved(p, &savedBrowser{URL: browserURL(request.URL)})
	} else if request.Run != "" {
		a.startRun(p, request.Run)
		// Whatever the program reports from here on is news, even a result
		// that comes before the window first looks.
		p.reportTo, p.statusSeeded = supervisor, true
	} else {
		a.startRegisteredPane(p, request.Kind)
	}
	if paneKind(p) != request.Kind {
		return controlResponse{Error: "could not open pane"}
	}
	if request.Profile != "" {
		a.databaseSwitchProfile(p, request.Profile)
	}
	return controlResponse{Data: a.controlPaneInfo(p)}
}

// controlDirectory checks the folder of a pane an agent opens. A relative
// folder is relative to base, where the control command ran, on this
// computer. While the window shows another machine the folder is on that
// machine, whose disk this process cannot see: a relative one is relative
// to the focused pane's folder there, and neither is checked.
func (a *App) controlDirectory(dir, base string) (string, error) {
	if !a.isRemote() {
		if base != "" && !filepath.IsAbs(dir) {
			dir = filepath.Join(base, dir)
		}
		return existingDirectory(dir)
	}
	if !path.IsAbs(dir) {
		from := a.currentDir()
		if !path.IsAbs(from) {
			return "", fmt.Errorf("the folder %q is not an absolute path on %s", dir, a.currentMachine().Name)
		}
		dir = path.Join(from, dir)
	}
	return path.Clean(dir), nil
}

func (a *App) controlTerminal(request controlRequest) controlResponse {
	p, err := a.controlPane(request.Pane)
	if err != nil {
		return controlError(err)
	}
	data, err := terminalplugin.Control(p.terminal(), terminalplugin.ControlRequest{
		Action: strings.TrimPrefix(request.Op, "terminal."), Limit: request.Limit,
		Text: request.Text, Enter: request.Enter,
	})
	if err != nil {
		return controlError(err)
	}
	return controlResponse{Data: data}
}

func (a *App) handleControlRead(request controlRequest, win *mygo.Window) controlResponse {
	if request.Op == "database.draft" || request.Op == "database.results" {
		return a.controlDatabasePane(request, win.Update)
	}
	type readTarget struct {
		token string
		root  string
		store *database.Manager
		err   error
	}
	done := make(chan readTarget, 1)
	win.Update(a.bumped(func() {
		target := readTarget{}
		target.token, target.err = a.authorizeControl(request)
		if target.err == nil {
			if request.Op == "database.profiles" {
				a.ensureDatabaseStore()
			}
			if request.Op != "database.profiles" {
				var p *Pane
				p, target.err = a.controlPane(request.Pane)
				if target.err == nil && strings.HasPrefix(request.Op, "files.") {
					if p.filesState() == nil {
						target.err = errors.New("pane is not Files")
					} else {
						target.root = p.filesState().Root
					}
				} else if target.err == nil && p.databaseState() == nil {
					target.err = errors.New("pane is not Database")
				}
			}
			if a.dbStore != nil {
				target.store = a.dbStore.Manager()
			}
		}
		done <- target
	}))
	var target readTarget
	select {
	case target = <-done:
	case <-time.After(5 * time.Minute):
		return controlResponse{Error: "Larik Desktop window is not responding"}
	}
	if target.err != nil {
		return controlError(target.err)
	}
	response := controlResponse{Token: target.token}
	if strings.HasPrefix(request.Op, "database.") {
		data, err := databasepane.Control(target.store, databasepane.ControlRequest{
			Action: strings.TrimPrefix(request.Op, "database."), Profile: request.Profile,
			Schema: request.Schema, Table: request.Table, SQL: request.SQL, Limit: request.Limit,
		})
		if err != nil {
			return controlError(err)
		}
		response.Data = data
		return response
	}
	data, err := filespane.Control(target.root, strings.TrimPrefix(request.Op, "files."), request.Path)
	if err != nil {
		return controlError(err)
	}
	response.Data = data
	return response
}

func boundedControlRows(limit int) int {
	return databasepane.BoundedRows(limit)
}

func safeControlFilesPath(root, path string) (string, error) {
	return filespane.SafeControlPath(root, path)
}
