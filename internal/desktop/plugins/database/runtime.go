package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	database "larik/internal/desktop/plugins/database/data"
)

type Runtime struct {
	State        *State
	Manager      func() *database.Manager
	Profile      func(string) (database.ConnectionConfig, bool)
	Work, Update func(func())
	Alive        func() bool
	CopyText     func(string)
}

// syncProfile copies the profile's driver and read-only setting into the pane.
func (r Runtime) syncProfile() {
	d := r.State
	if p, ok := r.Profile(d.Profile); ok {
		d.Driver, d.ReadOnly = p.Driver, p.ReadOnly
	}
}

func (r Runtime) LoadSchema() {
	d := r.State
	if d == nil || d.Profile == "" || r.Manager() == nil {
		return
	}
	r.syncProfile()
	seq, profile := d.SchemaLoad.Start(), d.Profile
	d.Status = "Loading schema…"
	r.Work(func() {
		tables, err := r.Manager().Schema(d.Ctx, profile, false)
		limited := r.Manager().SchemaLimited(profile)
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil || !d.SchemaLoad.Current(seq) {
				return
			}
			if err != nil {
				d.Status = err.Error()
				return
			}
			oldSchema, oldTable := d.Schema, d.Table
			d.Tables, d.SchemaLimited, d.Schema, d.Table, d.Status = tables, limited, "", "", ""
			d.ShowStructure = false
			if len(tables) > 0 {
				d.Schema, d.Table = tables[0].Schema, tables[0].Name
				for _, table := range tables {
					if !database.IsFunction(table.Type) {
						d.Schema, d.Table = table.Schema, table.Name
						break
					}
				}
				for _, table := range tables {
					if table.Schema == oldSchema && table.Name == oldTable {
						d.Schema, d.Table = oldSchema, oldTable
						break
					}
				}
				if oldSchema != d.Schema || oldTable != d.Table {
					d.ResetBrowse()
				}
				if database.IsFunction(FindObjectType(tables, d.Schema, d.Table)) {
					d.ShowFunctionDefinition = true
					r.LoadFunction()
				} else {
					d.ShowFunctionDefinition = false
					d.Results[DataResult].Offset = 0
					r.LoadRows(false)
				}
			}
		})
	})
}

func (r Runtime) OpenObject(object database.Table) {
	d := r.State
	if d.Schema == object.Schema && d.Table == object.Name && !d.ShowStructure && !d.ShowFunctionDefinition && d.Edits.Count() > 0 {
		return // already open; keep the staged edits
	}
	d.Guard(func() {
		if d.Schema != object.Schema || d.Table != object.Name {
			d.ResetBrowse()
		}
		d.Schema, d.Table = object.Schema, object.Name
		d.ShowStructure = false
		if database.IsFunction(object.Type) {
			d.ShowFunctionDefinition = true
			r.LoadFunction()
			return
		}
		d.ShowFunctionDefinition = false
		d.Results[DataResult].Offset = 0
		r.LoadRows(true)
	})
}

func (r Runtime) OpenStructure(object database.Table) {
	d := r.State
	d.Guard(func() {
		if d.Schema != object.Schema || d.Table != object.Name {
			d.ResetBrowse()
		}
		d.Schema, d.Table = object.Schema, object.Name
		d.ShowFunctionDefinition = false
		d.ShowStructure = true
	})
}

func (r Runtime) CopyCreationStatement(object database.Table) {
	d := r.State
	if d == nil || d.Profile == "" || r.Manager() == nil || r.CopyText == nil {
		return
	}
	copyText := r.CopyText
	profile := d.Profile
	r.Work(func() {
		statement, err := r.Manager().CreationStatement(d.Ctx, profile, object.Schema, object.Name, false)
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil {
				return
			}
			if err != nil {
				d.Status = err.Error()
				return
			}
			copyText(statement)
			d.Status = "Copied creation script"
		})
	})
}

func (r Runtime) CopyFunctionDefinition(object database.Table) {
	d := r.State
	if d == nil || d.Profile == "" || r.Manager() == nil || r.CopyText == nil {
		return
	}
	copyText := r.CopyText
	profile := d.Profile
	r.Work(func() {
		definition, err := r.Manager().FunctionDefinition(d.Ctx, profile, object.Schema, object.Name, false)
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil {
				return
			}
			if err != nil {
				d.Status = err.Error()
				return
			}
			copyText(definition)
			d.Status = "Copied function definition"
		})
	})
}

func (r Runtime) LoadFunction() {
	d := r.State
	if d == nil || d.Profile == "" || r.Manager() == nil {
		return
	}
	seq := d.FunctionLoad.Start()
	profile, schema, function := d.Profile, d.Schema, d.Table
	d.FunctionStatus, d.FunctionEditor = "Loading function definition…", nil
	r.Work(func() {
		definition, err := r.Manager().FunctionDefinition(d.Ctx, profile, schema, function, false)
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil || !d.FunctionLoad.Current(seq) {
				return
			}
			if err != nil {
				d.FunctionStatus = err.Error()
				return
			}
			buffer := editor.NewBuffer(definition)
			buffer.SetLanguage(editor.LanguageNamed("sql"))
			d.FunctionEditor = &editor.State{Buffer: buffer, ReadOnly: true, NoFolding: true, NoActiveLine: true, NoScrollPastEnd: true, Label: "Function definition"}
			d.FunctionStatus = ""
		})
	})
}

// LoadRows reads the current page. Callers that replace rows the user may
// have edited wrap it in State.Guard.
func (r Runtime) LoadRows(activate bool) {
	d := r.State
	if d == nil || d.Profile == "" || d.Table == "" || r.Manager() == nil {
		return
	}
	v := &d.Results[DataResult]
	seq := d.RowsLoad.Start()
	profile, schema, table, offset, limit := d.Profile, d.Schema, d.Table, v.Offset, d.PageSize
	opts := d.Filter
	opts.SortColumn, opts.Descending = d.Sort.Column, d.Sort.Descending
	if limit <= 0 {
		limit = database.DefaultRows
	}
	d.Status, v.Status, v.Notice = "", "Loading rows…", ""
	if activate {
		d.SelectResult(DataResult)
	}
	r.Work(func() {
		start := time.Now()
		result, err := r.Manager().RowsWithOptions(d.Ctx, profile, schema, table, offset, limit, false, opts)
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil || !d.RowsLoad.Current(seq) {
				return
			}
			v.Elapsed = time.Since(start)
			if err != nil {
				v.Status = err.Error()
				return
			}
			v.Result, v.SelectedRow, v.Status = result, -1, ""
			v.Selection.Clear()
			v.Grid.Cells = ui.ColumnRange{}
			v.Source = schema + "." + table
			d.Edits = Edits{}
			d.InspectorField = -1
			if key := countKey(schema, table, opts); key != d.CountKey {
				r.loadCount(key, schema, table, opts)
			}
		})
	})
}

func countKey(schema, table string, opts database.RowOptions) string {
	b, _ := json.Marshal(opts.Filters)
	return schema + "." + table + "\x00" + opts.FilterColumn + "\x00" + string(b)
}

// loadCount counts the rows of the browsed table under its filters.
func (r Runtime) loadCount(key, schema, table string, opts database.RowOptions) {
	d := r.State
	seq, profile := d.CountLoad.Start(), d.Profile
	d.CountKey, d.RowCount, d.CountExact = key, -1, false
	r.Work(func() {
		n, exact, err := r.Manager().RowCount(d.Ctx, profile, schema, table, false, opts)
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil || !d.CountLoad.Current(seq) || d.CountKey != key {
				return
			}
			if err != nil {
				d.CountKey = "" // try again with the next page
				return
			}
			d.RowCount, d.CountExact = n, exact
		})
	})
}

// RunQuery runs the whole SQL editor.
func (r Runtime) RunQuery() {
	d := r.State
	if d == nil || d.SQL == nil {
		return
	}
	r.Execute(d.SQL.Buffer.String())
}

// Execute runs SQL from the editor, asking first when it would drop
// objects or change every row.
func (r Runtime) Execute(query string) {
	d := r.State
	if d == nil || d.Profile == "" || r.Manager() == nil || strings.TrimSpace(query) == "" {
		return
	}
	r.syncProfile()
	if !d.ReadOnly && !d.TrustDestructive[d.Profile] {
		if reason := database.Destructive(query, d.Driver); reason != "" {
			d.ConfirmSQL, d.ConfirmReason = query, reason
			d.SelectResult(QueryResult)
			return
		}
	}
	r.ExecuteConfirmed(query, database.DefaultRows)
}

// ExecuteConfirmed runs SQL without asking.
func (r Runtime) ExecuteConfirmed(query string, limit int) {
	d := r.State
	d.ConfirmSQL, d.ConfirmReason = "", ""
	r.RunSQL(query, "SQL query", func(ctx context.Context, profile, query string) (database.Result, func(), error) {
		out, err := r.Manager().Execute(ctx, profile, query, limit)
		if err != nil {
			return database.Result{}, nil, err
		}
		return out.Result, func() { r.afterExecute(out, query, limit) }, nil
	})
}

// afterExecute describes a run without a result set and refreshes what it
// may have changed.
func (r Runtime) afterExecute(out database.ExecResult, query string, limit int) {
	d := r.State
	v := &d.Results[QueryResult]
	v.Query, v.Limit = "", 0
	if out.HasRows && out.Statements == 1 && database.IsReadQuery(query, d.Driver) {
		v.Query, v.Limit = query, limit
	}
	switch {
	case out.HasRows:
		v.Notice = ""
	case out.Statements > 1:
		v.Notice = fmt.Sprintf("%d statements ran · %d rows affected", out.Statements, out.RowsAffected)
	default:
		v.Notice = fmt.Sprintf("Statement ran · %d rows affected", out.RowsAffected)
	}
	if out.ChangedSchema {
		d.Guard(r.LoadSchema) // reloading objects reloads the rows edits belong to
	} else if out.RowsAffected > 0 && d.Edits.Count() == 0 && d.Table != "" && !d.ShowFunctionDefinition {
		d.CountKey = ""
		r.LoadRows(false)
	}
}

// LoadMore repeats the last read-only query with more rows. It runs on the
// read-only path, so repeating a query can never change data.
func (r Runtime) LoadMore() {
	d := r.State
	v := &d.Results[QueryResult]
	if v.Query == "" || v.Limit >= database.MaxRows {
		return
	}
	query, limit := v.Query, min(database.MaxRows, v.Limit+database.DefaultRows)
	r.RunSQL(query, "SQL query", func(ctx context.Context, profile, query string) (database.Result, func(), error) {
		result, err := r.Manager().Query(ctx, profile, query, limit, false)
		return result, func() { v.Query, v.Limit = query, limit }, err
	})
}

func (r Runtime) RunAnalyze(query string) {
	d := r.State
	if d == nil || d.Profile == "" || r.Manager() == nil || strings.TrimSpace(query) == "" {
		return
	}
	r.RunSQL(query, "SQL analysis", func(ctx context.Context, profile, query string) (database.Result, func(), error) {
		result, err := r.Manager().Analyze(ctx, profile, query, database.DefaultRows, false)
		return result, func() { d.Results[QueryResult].Query = "" }, err
	})
}

// CancelQuery stops the running query.
func (r Runtime) CancelQuery() {
	d := r.State
	if d.QueryCancel != nil {
		d.QueryCancel()
	}
}

// RunSQL runs a query in the background. On success, the result replaces
// Query results and then, on the UI thread, the optional func run returned.
func (r Runtime) RunSQL(query, source string, run func(context.Context, string, string) (database.Result, func(), error)) {
	d := r.State
	if d.QueryCancel != nil {
		d.QueryCancel()
	}
	ctx, cancel := context.WithCancel(d.Ctx)
	d.QueryCancel = cancel
	v := &d.Results[QueryResult]
	seq, profile := d.QueryLoad.Start(), d.Profile
	runningStatus := "Running query…"
	if source == "SQL analysis" {
		runningStatus = "Running analysis…"
	}
	d.Status, v.Status, v.Notice = "", runningStatus, ""
	d.SelectResult(QueryResult)
	r.Work(func() {
		start := time.Now()
		result, after, err := run(ctx, profile, query)
		cancelled := ctx.Err() != nil && d.Ctx.Err() == nil
		cancel()
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil || !d.QueryLoad.Current(seq) {
				return
			}
			d.QueryCancel = nil
			v.Elapsed = time.Since(start)
			if err != nil {
				if cancelled && errors.Is(err, context.Canceled) || cancelled && strings.Contains(err.Error(), "cancel") {
					v.Status = "Query cancelled"
				} else {
					v.Status = err.Error()
				}
				return
			}
			v.Result, v.SelectedRow, v.Status = result, -1, ""
			d.RememberQuery(profile, query)
			v.Selection.Clear()
			v.Grid.Cells = ui.ColumnRange{}
			v.Source = source
			if after != nil {
				after()
			}
		})
	})
}

// Commit writes the staged grid edits in one transaction and reloads the page.
func (r Runtime) Commit() {
	d := r.State
	e := &d.Edits
	if d.Edits.Count() == 0 || e.Saving || r.Manager() == nil {
		return
	}
	object, ok := FindObject(d.Tables, d.Schema, d.Table)
	if !ok {
		e.Error = "Table structure is unavailable; refresh and try again"
		return
	}
	v := &d.Results[DataResult]
	changes, err := e.Changes(object, v.Result)
	if err != nil {
		e.Error = err.Error()
		return
	}
	e.Saving, e.Error, e.Active = true, "", nil
	profile, schema, table := d.Profile, d.Schema, d.Table
	r.Work(func() {
		n, err := r.Manager().ApplyChanges(d.Ctx, profile, schema, table, changes)
		r.Update(func() {
			if !r.Alive() || d.Ctx.Err() != nil || d.Profile != profile || d.Schema != schema || d.Table != table {
				return
			}
			e.Saving = false
			if err != nil {
				e.Error = err.Error()
				return
			}
			e.Review = false
			d.Edits = Edits{}
			d.CountKey = ""
			r.LoadRows(false)
			v.Notice = fmt.Sprintf("Saved %d changes · %d rows affected", len(changes), n)
		})
	})
}

// ChangePreview returns the SQL a commit would run, for review.
func (r Runtime) ChangePreview() (string, error) {
	d := r.State
	object, ok := FindObject(d.Tables, d.Schema, d.Table)
	if !ok {
		return "", errors.New("table structure is unavailable")
	}
	changes, err := d.Edits.Changes(object, d.Results[DataResult].Result)
	if err != nil {
		return "", err
	}
	statements, err := database.ChangeStatements(d.Driver, object, changes)
	if err != nil {
		return "", err
	}
	lines := make([]string, len(statements))
	for i, s := range statements {
		lines[i] = database.Preview(d.Driver, s)
	}
	return strings.Join(lines, "\n"), nil
}

// Discard drops staged edits.
func (r Runtime) Discard() {
	r.State.Edits = Edits{}
	r.State.InspectorField = -1
}
