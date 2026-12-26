package desktop

import (
	"errors"
	"fmt"
	"strings"
	"time"

	databasepane "larik/internal/desktop/plugins/database"
)

// maxResultsWait bounds how long `pane N results --timeout` waits, as
// `pane N wait` is bounded.
const maxResultsWait = 240 * time.Second

// controlDatabasePane runs the Database actions that work on the pane
// itself rather than on a connection: draft fills the pane's SQL editor,
// results reads what the pane shows. Both need the pane's connection to have
// agent access, so a pane on another connection reveals nothing, not even
// its editor. update runs a function on the UI thread.
func (a *App) controlDatabasePane(request controlRequest, update func(func())) controlResponse {
	timeout := time.Duration(request.Timeout) * time.Second
	if timeout < 0 || timeout > maxResultsWait {
		return controlResponse{Error: "--timeout is at most 240 seconds"}
	}
	deadline := time.Now().Add(timeout)
	for first := true; ; first = false {
		done := make(chan controlResponse, 1)
		update(a.bumped(func() { done <- a.controlDatabaseStep(request, first) }))
		var response controlResponse
		select {
		case response = <-done:
		case <-time.After(5 * time.Minute):
			return controlResponse{Error: "Larik Desktop window is not responding"}
		}
		snap, ok := response.Data.(databasepane.ResultSnapshot)
		if response.Error != "" || !ok || !snap.Running || timeout == 0 {
			return response
		}
		if !time.Now().Before(deadline) {
			snap.TimedOut = true
			response.Data = snap
			return response
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// controlDatabaseStep is one turn of controlDatabasePane on the UI thread.
// Only the first turn of a results wait may draft: later ones read.
func (a *App) controlDatabaseStep(request controlRequest, first bool) controlResponse {
	token, err := a.authorizeControl(request)
	if err != nil {
		return controlError(err)
	}
	p, err := a.controlPane(request.Pane)
	if err != nil {
		return controlError(err)
	}
	d := p.databaseState()
	if d == nil {
		return controlError(errors.New("pane is not Database"))
	}
	a.ensureDatabaseStore()
	manager := a.dbStore.Manager()
	response := controlResponse{Token: token}
	if request.Op == "database.results" {
		if d.Profile == "" || !manager.AgentAllowed(d.Profile) {
			return controlError(errors.New("the pane's connection does not allow agent access"))
		}
		snap, err := databasepane.Snapshot(d, request.Result, request.Limit)
		if err != nil {
			return controlError(err)
		}
		response.Data = snap
		return response
	}
	if !first {
		return controlError(errors.New("draft does not wait"))
	}
	profile := request.Profile
	if profile == "" {
		profile = d.Profile
	}
	if profile == "" {
		// A pane with no connection takes the only one agents may use.
		allowed := manager.List(true)
		switch len(allowed) {
		case 0:
			return controlError(errors.New("no database connection allows agent access; the user can turn on Agent access in a connection's settings"))
		case 1:
			profile = allowed[0].Name
		default:
			names := make([]string, len(allowed))
			for i, p := range allowed {
				names[i] = p.Name
			}
			return controlError(fmt.Errorf("the pane has no connection; pass --profile (one of %s)", strings.Join(names, ", ")))
		}
	}
	if !manager.AgentAllowed(profile) {
		return controlError(errors.New("database profile not available"))
	}
	if profile != d.Profile {
		if err := databasepane.DraftBlocked(d); err != nil {
			return controlError(err)
		}
		if d.Edits.Count() > 0 {
			return controlError(errors.New("the pane has grid edits the user has not committed"))
		}
		a.databaseSwitchProfile(p, profile)
	}
	a.ensureDatabaseEditor(p)
	out, err := databasepane.Draft(a.databaseRuntime(p), databasepane.DraftRequest{SQL: request.SQL, Execute: request.Execute, Agent: request.Agent})
	if err != nil {
		return controlError(err)
	}
	a.changed()
	response.Data = out
	return response
}
