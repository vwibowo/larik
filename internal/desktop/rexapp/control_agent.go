package rexapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"larik/internal/desktop/rexapp/internal/database"
	"larik/internal/desktop/rexapp/internal/filespane"
)

type controlledPane struct {
	ID   int    `json:"id"`
	Tab  int    `json:"tab"`
	Kind string `json:"kind"`
	Dir  string `json:"dir,omitempty"`
	URL  string `json:"url,omitempty"`
	SID  string `json:"session,omitempty"`
}

func paneKind(p *Pane) string {
	switch {
	case p.empty:
		return "empty"
	case p.term != nil:
		return "terminal"
	case p.browser != nil:
		return "browser"
	case p.files != nil:
		return "files"
	case p.database != nil:
		return "database"
	default:
		return "unknown"
	}
}

func paneInfo(p *Pane) controlledPane {
	info := controlledPane{ID: p.ID, Tab: p.Tab.ID, Kind: paneKind(p), Dir: p.info.Dir, SID: p.SID}
	if p.browser != nil {
		info.URL = p.browser.url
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
			item.Panes = append(item.Panes, paneInfo(p))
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
		return controlResponse{Data: paneInfo(p)}
	case "close":
		p, err := a.controlPane(request.Pane)
		if err != nil {
			return controlError(err)
		}
		a.closePane(p)
		return controlResponse{Data: map[string]any{"closed": request.Pane}}
	case "terminal.read", "terminal.send":
		return a.controlTerminal(request)
	default:
		return controlResponse{Error: "unknown Desktop control operation"}
	}
}

func (a *App) controlOpen(request controlRequest) controlResponse {
	if request.Kind != "empty" && request.Kind != "terminal" && request.Kind != "browser" && request.Kind != "files" && request.Kind != "database" {
		return controlResponse{Error: "kind must be empty, terminal, browser, files, or database"}
	}
	if request.Kind == "browser" && request.URL != "" && !browserAllowed(browserURL(request.URL)) {
		return controlResponse{Error: "invalid browser URL"}
	}
	if request.Kind == "browser" && !prefs.browserOn() {
		return controlResponse{Error: "Browser is disabled in Desktop Settings"}
	}
	dir := request.Dir
	if dir == "" {
		dir = a.currentDir()
	}
	dir, err := existingDirectory(dir)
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
	switch request.Kind {
	case "terminal":
		a.startTerminal(p, 80, 24)
	case "browser":
		a.startBrowserSaved(p, &savedBrowser{URL: browserURL(request.URL)})
	case "files":
		a.startFiles(p)
	case "database":
		a.startDatabase(p)
	}
	if paneKind(p) != request.Kind {
		return controlResponse{Error: "could not open pane"}
	}
	return controlResponse{Data: paneInfo(p)}
}

func (a *App) controlTerminal(request controlRequest) controlResponse {
	p, err := a.controlPane(request.Pane)
	if err != nil {
		return controlError(err)
	}
	if p.term == nil {
		return controlResponse{Error: "pane is not a terminal"}
	}
	if request.Op == "terminal.read" {
		text := p.term.Text()
		if request.Limit <= 0 || request.Limit > 200 {
			request.Limit = 50
		}
		lines := strings.Split(text, "\n")
		if len(lines) > request.Limit {
			lines = lines[len(lines)-request.Limit:]
		}
		text = strings.Join(lines, "\n")
		if len(text) > 128<<10 {
			text = text[len(text)-(128<<10):]
		}
		return controlResponse{Data: map[string]any{"text": text}}
	}
	if len(request.Text) > 64<<10 {
		return controlResponse{Error: "terminal input exceeds 64 KiB"}
	}
	text := request.Text
	if request.Enter {
		text += "\r"
	}
	p.term.Send([]byte(text))
	return controlResponse{Data: map[string]any{"sent": len(text)}}
}

func (a *App) handleControlRead(request controlRequest, win *mygo.Window) controlResponse {
	type readTarget struct {
		token string
		root  string
		store *database.Manager
		err   error
	}
	done := make(chan readTarget, 1)
	win.Update(func() {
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
					if p.files == nil {
						target.err = errors.New("pane is not Files")
					} else {
						target.root = p.files.Root
					}
				} else if target.err == nil && p.database == nil {
					target.err = errors.New("pane is not Database")
				}
			}
			if a.dbStore != nil {
				target.store = a.dbStore.Manager()
			}
		}
		done <- target
	})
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
		if target.store == nil {
			return controlResponse{Error: "database service unavailable"}
		}
		request.Limit = boundedControlRows(request.Limit)
		var err error
		switch request.Op {
		case "database.profiles":
			response.Data = target.store.List(true)
		case "database.schema":
			response.Data, err = target.store.Schema(context.Background(), request.Profile, true)
		case "database.rows":
			response.Data, err = target.store.Rows(context.Background(), request.Profile, request.Schema, request.Table, 0, request.Limit, true)
		case "database.query":
			response.Data, err = target.store.Query(context.Background(), request.Profile, request.SQL, request.Limit, true)
		}
		if err != nil {
			return controlError(err)
		}
		return response
	}
	path, err := safeControlFilesPath(target.root, request.Path)
	if err != nil {
		return controlError(err)
	}
	if request.Op == "files.list" {
		entries, err := filespane.ReadDir(context.Background(), target.root, path, false, false)
		if err != nil {
			return controlError(err)
		}
		if len(entries) > 200 {
			entries = entries[:200]
		}
		response.Data = entries
		return response
	}
	info, err := os.Stat(path)
	if err != nil {
		return controlError(err)
	}
	if !info.Mode().IsRegular() || info.Size() > filespane.MaxFilePreview {
		return controlResponse{Error: "file is not a previewable text file"}
	}
	preview := filespane.ReadPreview(path)
	if preview.Image != nil || preview.Pdf {
		return controlResponse{Error: "file is not a text preview"}
	}
	response.Data = map[string]any{"path": path, "text": preview.Text, "note": preview.Note}
	return response
}

func boundedControlRows(limit int) int {
	if limit <= 0 || limit > database.MaxRows {
		return database.DefaultRows
	}
	return limit
}

func safeControlFilesPath(root, path string) (string, error) {
	if path == "" {
		path = root
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if !filesPathInside(root, path) {
		return "", errors.New("path is outside the Files pane root")
	}
	return path, nil
}

func marshalJS(value string) string {
	b, _ := json.Marshal(value)
	return string(b)
}
