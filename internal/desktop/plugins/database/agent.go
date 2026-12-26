package database

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	database "larik/internal/desktop/plugins/database/data"
)

// MaxDraftBytes bounds the SQL an agent puts in the editor, and the
// editor text a results snapshot hands back.
const MaxDraftBytes = 64 << 10

// DraftRequest is an agent's SQL for the pane's editor. Execute runs it in
// the pane when it is one read-only query.
type DraftRequest struct {
	SQL     string
	Execute bool
	// Agent names who drafted it, for the note the editor shows.
	Agent string
}

type DraftResult struct {
	Profile  string `json:"profile"`
	Executed bool   `json:"executed"`
	// NeedsUser tells that the draft waits for the user to run it, as it
	// is not a read-only query.
	NeedsUser bool   `json:"needsUser,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Draft puts an agent's SQL in the editor, on the UI thread. The text it
// replaces is one Undo away. With Execute, a single read-only query runs on
// the agent's read-only path and shows in the pane as the user's runs do;
// anything else stays in the editor for the user to run.
func Draft(r Runtime, req DraftRequest) (DraftResult, error) {
	d := r.State
	switch {
	case d == nil || d.SQL == nil:
		return DraftResult{}, errors.New("the Database pane is not ready")
	case strings.TrimSpace(req.SQL) == "":
		return DraftResult{}, errors.New("--sql is required")
	case len(req.SQL) > MaxDraftBytes:
		return DraftResult{}, errors.New("SQL is longer than 64 KiB")
	case d.Profile == "":
		return DraftResult{}, errors.New("the pane has no connection; pass --profile")
	}
	if err := DraftBlocked(d); err != nil {
		return DraftResult{}, err
	}
	d.SQL.Buffer.Set(req.SQL)
	d.DraftBy, d.DraftVersion = req.Agent, d.SQL.Buffer.Version()
	d.SelectResult(QueryResult) // shows the editor too
	out := DraftResult{Profile: d.Profile}
	if !req.Execute {
		return out, nil
	}
	r.syncProfile()
	if !database.IsReadQuery(req.SQL, d.Driver) {
		out.NeedsUser = true
		out.Reason = "only a single read-only query runs for an agent; the draft is in the editor for the user to run"
		return out, nil
	}
	r.RunAgentQuery(req.SQL)
	out.Executed = true
	return out, nil
}

// TrackDraft forgets who drafted the editor's text once the text changes:
// the user typed, undid the draft, or loaded a recent query. The host calls
// it once for the editor it makes.
func TrackDraft(d *State) {
	d.SQL.Buffer.OnEdit(func(_, _ editor.Snapshot, _ []editor.Change) {
		if d.DraftBy != "" && d.SQL.Buffer.Version() != d.DraftVersion {
			d.DraftBy = ""
			if d.Rev != nil {
				d.Rev.Bump()
			}
		}
	})
}

// DraftBlocked tells why an agent may not change the pane's editor or
// connection now: the user is in the middle of something there.
func DraftBlocked(d *State) error {
	switch {
	case d.Editing:
		return errors.New("the pane's connection form is open")
	case d.QueryLoad.Busy:
		return errors.New("a query is running in the pane")
	case d.ConfirmSQL != "":
		return errors.New("a statement in the pane is waiting for the user to confirm it")
	}
	return nil
}

// RunAgentQuery runs an agent's read-only query in the pane. It uses the
// agent path, so it fails if the connection lost agent access.
func (r Runtime) RunAgentQuery(query string) {
	d := r.State
	r.RunSQL(query, "SQL query", func(ctx context.Context, profile, query string) (database.Result, func(), error) {
		result, err := r.Manager().Query(ctx, profile, query, database.DefaultRows, true)
		return result, func() {
			v := &d.Results[QueryResult]
			v.Query, v.Limit, v.Notice = query, database.DefaultRows, ""
		}, err
	})
}

// ResultSnapshot is what the pane shows of a result, for an agent.
type ResultSnapshot struct {
	Profile string `json:"profile"`
	Driver  string `json:"driver,omitempty"`
	// Result is "query" or "data" (the browsed table).
	Result string `json:"result"`
	// Draft is the editor's text, which may differ from SQL, the
	// statement behind a query result.
	Draft      string            `json:"draft"`
	SQL        string            `json:"sql,omitempty"`
	Source     string            `json:"source,omitempty"`
	Schema     string            `json:"schema,omitempty"`
	Table      string            `json:"table,omitempty"`
	Offset     int               `json:"offset,omitempty"`
	Filters    []database.Filter `json:"filters,omitempty"`
	SortColumn string            `json:"sortColumn,omitempty"`
	SortDesc   bool              `json:"sortDescending,omitempty"`
	Columns    []string          `json:"columns"`
	Rows       [][]any           `json:"rows"`
	Truncated  bool              `json:"truncated"`
	// RowCount counts the table's rows under the filters, when known;
	// CountExact is false for an estimate.
	RowCount     *int64 `json:"rowCount,omitempty"`
	CountExact   bool   `json:"countExact,omitempty"`
	SelectedRows []int  `json:"selectedRows,omitempty"`
	// StagedEdits counts grid changes not yet committed; Rows are as the
	// database returned them.
	StagedEdits int    `json:"stagedEdits,omitempty"`
	Notice      string `json:"notice,omitempty"`
	// Status is an error or other message the result shows.
	Status    string `json:"status,omitempty"`
	Running   bool   `json:"running"`
	ElapsedMs int64  `json:"elapsedMs,omitempty"`
	TimedOut  bool   `json:"timedOut,omitempty"`
}

// Snapshot copies a result on the UI thread: which is "active" (or empty),
// "query" or "data". Rows are cut to limit and to MaxBytes, and share
// nothing with the pane, so the snapshot can be encoded on another thread.
func Snapshot(d *State, which string, limit int) (ResultSnapshot, error) {
	if d == nil {
		return ResultSnapshot{}, errors.New("pane is not Database")
	}
	index := d.ActiveResult
	switch which {
	case "", "active":
	case "query":
		index = QueryResult
	case "data":
		index = DataResult
	default:
		return ResultSnapshot{}, errors.New("--result is active, query or data")
	}
	v := &d.Results[index]
	rows := database.Bound(v.Result, BoundedRows(limit))
	s := ResultSnapshot{
		Profile: d.Profile, Driver: d.Driver, Result: "query", Source: v.Source, SQL: v.SQL,
		Columns: rows.Columns, Rows: rows.Rows, Truncated: rows.Truncated || v.Result.ValuesTruncated,
		Notice: v.Notice, Status: v.Status, ElapsedMs: v.Elapsed.Milliseconds(), Running: d.QueryLoad.Busy,
	}
	if s.Columns == nil {
		s.Columns = []string{}
	}
	if s.Rows == nil {
		s.Rows = [][]any{}
	}
	if d.SQL != nil {
		s.Draft = d.SQL.Buffer.String()
		if len(s.Draft) > MaxDraftBytes {
			s.Draft = s.Draft[:MaxDraftBytes]
		}
	}
	if index == DataResult {
		s.Result, s.SQL, s.Running = "data", "", d.RowsLoad.Busy
		s.Schema, s.Table, s.Offset = d.Schema, d.Table, v.Offset
		s.Filters = slices.Clone(d.Filter.Filters)
		s.SortColumn, s.SortDesc = d.LoadedSort.Column, d.LoadedSort.Descending
		s.StagedEdits = d.Edits.Count()
		if d.CountKey != "" && d.RowCount >= 0 {
			n := d.RowCount
			s.RowCount, s.CountExact = &n, d.CountExact
		}
	}
	if v.Selection != nil {
		for _, i := range v.Selection.PeekKeys() {
			if i >= 0 && i < len(s.Rows) {
				s.SelectedRows = append(s.SelectedRows, i)
			}
		}
		slices.Sort(s.SelectedRows)
	}
	if len(s.SelectedRows) == 0 && v.SelectedRow >= 0 && v.SelectedRow < len(s.Rows) {
		s.SelectedRows = []int{v.SelectedRow}
	}
	return s, nil
}
