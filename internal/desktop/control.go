package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"larik/internal/desktop/pane"
	"larik/internal/desktop/rex"
)

type controlRequest struct {
	Op  string `json:"op"`
	Dir string `json:"dir,omitempty"`
	// Base is the folder, on this computer, the control command ran in:
	// a relative Dir is relative to it when the window shows this
	// computer, and to the focused pane's folder when it shows another.
	Base    string `json:"base,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Token   string `json:"token,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Tab     int    `json:"tab,omitempty"`
	Pane    int    `json:"pane,omitempty"`
	URL     string `json:"url,omitempty"`
	Ref     string `json:"ref,omitempty"`
	Text    string `json:"text,omitempty"`
	Enter   bool   `json:"enter,omitempty"`
	Profile string `json:"profile,omitempty"`
	Schema  string `json:"schema,omitempty"`
	Table   string `json:"table,omitempty"`
	SQL     string `json:"sql,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	// Execute runs a database draft in the pane when it reads only;
	// Result picks the result a database results request reads.
	Execute bool   `json:"execute,omitempty"`
	Result  string `json:"result,omitempty"`
	Path    string `json:"path,omitempty"`
	// Run is the program a new terminal pane starts; Until, Timeout (in
	// seconds) and New say what `pane N wait` waits for.
	Run string `json:"run,omitempty"`
	// ReportTo is the pane (an ID, or "self") whose agent a new pane's
	// program reports to; Session is the caller's own terminal session,
	// which "self" means.
	ReportTo string `json:"reportTo,omitempty"`
	Session  string `json:"session,omitempty"`
	Until    string `json:"until,omitempty"`
	Timeout  int    `json:"timeout,omitempty"`
	New      bool   `json:"new,omitempty"`
	// Since is the seq of the last event an events request saw; a
	// negative one asks only for what happens from now.
	Since int64 `json:"since,omitempty"`
	// Phone is the id of a paired phone, for phone.revoke.
	Phone string `json:"phone,omitempty"`
	// Task, Action, Title and Role are what task.* requests act on: the
	// task board of the Workspace's AI team.
	Task   int    `json:"task,omitempty"`
	Action string `json:"action,omitempty"`
	Title  string `json:"title,omitempty"`
	Role   string `json:"role,omitempty"`
	// Workspace is the board task add puts a task on, and task list
	// lists; 0 is, for add, the workspace of the task's folder.
	Workspace int `json:"workspace,omitempty"`
}

type controlResponse struct {
	Error string `json:"error,omitempty"`
	Token string `json:"token,omitempty"`
	Data  any    `json:"data,omitempty"`
}

// ControlRequest and ControlResponse are the stable CLI-facing request and
// response shapes. The socket remains an implementation detail.
type ControlRequest = controlRequest
type ControlResponse = controlResponse

func controlPath() string {
	if path := os.Getenv("LARIK_DESKTOP_CONTROL"); path != "" {
		return path
	}
	return rex.ControlPath()
}

func existingDirectory(dir string) (string, error) {
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	return abs, nil
}

// OpenDatabase asks the open Larik Desktop window to show a Database pane.
func OpenDatabase(dir string) error {
	abs, err := existingDirectory(dir)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("unix", controlPath(), 500*time.Millisecond)
	if err != nil {
		return errors.New("Larik Desktop is not open; start it with `larik desktop`")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(controlRequest{Op: "open_database", Dir: abs}); err != nil {
		return err
	}
	var response controlResponse
	if err := json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&response); err != nil {
		return fmt.Errorf("Larik Desktop did not answer: %w", err)
	}
	if response.Error != "" {
		return errors.New(response.Error)
	}
	return nil
}

// Control sends a structured agent request to the running Desktop window.
func Control(request ControlRequest) (ControlResponse, error) {
	conn, err := net.DialTimeout("unix", controlPath(), 500*time.Millisecond)
	if err != nil {
		return ControlResponse{}, errors.New("Larik Desktop is not open; start it with `larik desktop`")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return ControlResponse{}, err
	}
	var response ControlResponse
	if err := json.NewDecoder(io.LimitReader(conn, 2<<20)).Decode(&response); err != nil {
		return ControlResponse{}, fmt.Errorf("Larik Desktop did not answer: %w", err)
	}
	if response.Error != "" {
		return response, errors.New(response.Error)
	}
	return response, nil
}

func listenControl(path string, openDatabase func(string) error) (func(), error) {
	return listenControlHandler(path, func(request controlRequest) controlResponse {
		if request.Op != "open_database" {
			return controlResponse{Error: "unknown desktop control request"}
		}
		dir, err := existingDirectory(request.Dir)
		if err == nil {
			err = openDatabase(dir)
		}
		if err != nil {
			return controlResponse{Error: err.Error()}
		}
		return controlResponse{}
	})
}

func listenControlHandler(path string, handle func(controlRequest) controlResponse) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("desktop control path is not a socket: %s", path)
		}
		conn, dialErr := net.DialTimeout("unix", path, 200*time.Millisecond)
		if dialErr == nil {
			conn.Close()
			return nil, errors.New("another Larik Desktop window is already open")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		os.Remove(path)
		return nil, err
	}
	var once sync.Once
	closeListener := func() { once.Do(func() { listener.Close(); os.Remove(path) }) }
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))
				var request controlRequest
				response := controlResponse{}
				if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&request); err != nil {
					response.Error = "invalid desktop control request"
				} else {
					response = handle(request)
				}
				_ = json.NewEncoder(conn).Encode(response)
			}()
		}
	}()
	return closeListener, nil
}

func (a *App) openDatabaseControlled(dir string) error {
	if !a.paneOffered("database") {
		return errors.New("the window is showing " + a.currentMachine().Name + "; switch it to " + thisMachine() + " to open a Database pane")
	}
	t := a.tab()
	if t == nil {
		t = a.newTab(dir)
	}
	if t.Focus == nil || !t.Focus.empty {
		a.split(false)
	}
	if t.Focus == nil || !t.Focus.empty {
		return errors.New("could not create a Database pane")
	}
	p := t.Focus
	p.startDir, p.info.Dir = dir, dir
	a.startDatabase(p)
	if p.databaseState() == nil {
		return errors.New("could not open the Database pane")
	}
	if a.win != nil {
		a.win.Focus()
	}
	a.changed()
	return nil
}

// resolvePaneControl checks the grant before looking up a pane. A denied
// caller must not learn whether a pane ID or plugin action exists.
func (a *App) resolvePaneControl(request controlRequest) (controlRequest, string, error) {
	action, ok := strings.CutPrefix(request.Op, "pane.")
	if !ok {
		return request, "", nil
	}
	token, err := a.authorizeControl(request)
	if err != nil {
		return request, "", err
	}
	p, err := a.controlPane(request.Pane)
	if err != nil {
		return request, token, err
	}
	kind := paneKind(p)
	if !panePlugins.Supports(kind, action) {
		return request, token, fmt.Errorf("pane does not support action %s", action)
	}
	request.Op = kind + "." + action
	if token != "" {
		request.Token = token
	}
	return request, token, nil
}

func controlLane(op string) pane.ControlLane {
	kind, action, ok := strings.Cut(op, ".")
	if !ok || !panePlugins.Supports(kind, action) {
		return pane.ControlUI
	}
	plugin, _ := panePlugins.Get(kind)
	return plugin.ControlLane
}

func (a *App) startControl(win *mygo.Window) func() {
	closeListener, err := listenControlHandler(rex.ControlPath(), func(request controlRequest) (response controlResponse) {
		if _, ok := strings.CutPrefix(request.Op, "pane."); ok {
			type resolved struct {
				request controlRequest
				token   string
				err     error
			}
			done := make(chan resolved, 1)
			win.Update(a.bumped(func() {
				resolvedRequest, token, err := a.resolvePaneControl(request)
				done <- resolved{request: resolvedRequest, token: token, err: err}
			}))
			select {
			case result := <-done:
				if result.err != nil {
					return controlError(result.err)
				}
				request = result.request
				if result.token != "" {
					defer func() { response.Token = result.token }()
				}
			case <-time.After(5 * time.Minute):
				return controlResponse{Error: "Larik Desktop window is not responding"}
			}
		}
		if request.Op == "terminal.wait" {
			return a.handleControlWait(request, win)
		}
		if request.Op == "events" {
			// The grant is checked on the window's thread; the wait is not.
			done := make(chan controlResponse, 1)
			win.Update(a.bumped(func() {
				token, err := a.authorizeControl(request)
				done <- controlResponse{Token: token, Error: controlError(err).Error}
			}))
			var auth controlResponse
			select {
			case auth = <-done:
			case <-time.After(5 * time.Minute):
				return controlResponse{Error: "Larik Desktop window is not responding"}
			}
			if auth.Error != "" {
				return auth
			}
			response := a.controlEvents(request)
			response.Token = auth.Token
			return response
		}
		switch controlLane(request.Op) {
		case pane.ControlPage:
			return a.handleControlBrowser(request, win)
		case pane.ControlWorker:
			return a.handleControlRead(request, win)
		}
		done := make(chan controlResponse, 1)
		win.Update(a.bumped(func() { done <- a.handleControl(request) }))
		select {
		case response := <-done:
			return response
		case <-time.After(5 * time.Minute):
			return controlResponse{Error: "Larik Desktop window is not responding"}
		}
	})
	if err != nil {
		a.err = "Could not start desktop control: " + err.Error()
		return func() {}
	}
	return closeListener
}
