package database

import (
	"context"
	"maps"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"larik/internal/desktop/pane"
	database "larik/internal/desktop/plugins/database/data"
)

const (
	DataResult = iota
	QueryResult
)

const (
	TablesRegion = iota
	ResultsRegion
	DetailsRegion
)

// Load tracks one kind of background work. Each kind has its own sequence
// number, so starting a query does not discard a table page that is still
// loading, and its own busy flag, so it disables only its own controls.
type Load struct {
	Seq  uint64
	Busy bool
}

// Start begins a new load and returns its sequence number.
func (l *Load) Start() uint64 {
	l.Seq++
	l.Busy = true
	return l.Seq
}

// Current reports whether seq is the newest load, and marks it done.
func (l *Load) Current(seq uint64) bool {
	if l.Seq != seq {
		return false
	}
	l.Busy = false
	return true
}

// Abandon forgets any load in progress.
func (l *Load) Abandon() {
	l.Seq++
	l.Busy = false
}

// State is the database pane's persistent UI state. Connection credentials
// remain in the host's profile store, never in a pane snapshot.
type State struct {
	// Rev follows the host's plain state, this State's included: the
	// host sets it as it makes or restores the pane, and bumps it as the
	// state changes.
	Rev                                           *pane.Rev
	Ctx                                           context.Context
	Cancel                                        context.CancelFunc
	SchemaLoad, RowsLoad, QueryLoad, FunctionLoad Load
	QueryCancel                                   context.CancelFunc
	Profile                                       string
	Driver                                        string
	ReadOnly                                      bool
	SchemaLimited                                 bool
	EmptyChoice                                   string
	Tables                                        []database.Table
	SchemaOpen                                    map[string]*bool
	Schema, Table                                 string
	SQL                                           *editor.State
	FunctionEditor                                *editor.State
	FunctionStatus                                string
	ShowFunctionDefinition                        bool
	ShowStructure                                 bool
	ExportSeq                                     uint64
	Search                                        string
	SchemaFilter                                  string
	PageSize                                      int
	Sort, LoadedSort                              ui.SortOrder
	Filter                                        database.RowOptions
	// FilterDrafts are the conditions being written in the filter bar;
	// Filter.Filters are those applied.
	FilterDrafts []database.Filter
	FilterOpen   bool
	// RowCount counts the rows of the table under the applied filters;
	// CountExact is false for a catalog estimate. CountKey names the table
	// and filters it was counted for, empty when unknown.
	RowCount                                       int64
	CountExact                                     bool
	CountKey                                       string
	CountLoad                                      Load
	PageInput                                      string
	History                                        map[string][]string
	Results                                        [2]ResultView
	ActiveResult, Region                           int
	Status                                         string
	Editing, Deleting                              bool
	OldName, DraftName, DraftDriver, DraftValue    string
	DraftHost, DraftPort, DraftDatabase, DraftUser string
	DraftPasswordEnv, DraftPassword, DraftSSLMode  string
	DraftClearPassword                             bool
	DraftTrust                                     bool
	DraftReadOnly, DraftAgentAccess                bool
	TestingConnection                              bool
	BrowserWidth, InspectorWidth, EditorHeight     float32
	EditorCollapsed                                bool
	LegacyEditorPercent                            float32
	ShowBrowser, ShowDetails                       bool
	Narrow, Compact                                bool

	// Edits are the data grid's staged changes to the loaded table page.
	Edits Edits
	// Pending is an action held back until the user decides what happens
	// to staged edits it would discard.
	Pending func()
	// ConfirmSQL is a statement waiting for the user to confirm a
	// destructive run; ConfirmReason says why.
	ConfirmSQL, ConfirmReason string
	// TrustDestructive skips that confirmation for a connection in this pane.
	TrustDestructive map[string]bool
	// DraftBy names the agent that wrote the editor's text, until the
	// text changes from DraftVersion, the buffer version its draft made.
	DraftBy      string
	DraftVersion uint64
	// InspectorField is the Details field being edited, or -1.
	InspectorField int
	InspectorDraft string
}

func (*State) Kind() string { return "database" }

type ResultView struct {
	Result      database.Result
	SelectedRow int
	Offset      int
	Elapsed     time.Duration
	Status      string
	// Notice is a neutral message, such as rows affected by a statement.
	Notice string
	Source string
	// SQL is the statement that made a Query result, whether or not it
	// read only; empty for table data.
	SQL string
	// Query and Limit repeat a read-only query with more rows.
	Query string
	Limit int
	// Selection is the rows chosen, by index; Cells the block of columns
	// chosen across them and the cell cursor's column; Layout the order
	// and widths of the columns the user arranged.
	Selection *ui.Set[int]
	Cells     *ui.Signal[ui.ColumnRange]
	Layout    *ui.Signal[ui.TableLayout]
	FocusGrid bool
	// selectedColumns are the IDs of the columns chosen in the grid
	// showing the result; nil while none does.
	selectedColumns func() []string
}

// SelectedColumns are the IDs of the grid's columns chosen.
func (v *ResultView) SelectedColumns() []string {
	if v.selectedColumns == nil {
		return nil
	}
	return v.selectedColumns()
}

// ready makes the view's signals, for a ResultView made other than by
// NewState.
func (v *ResultView) ready() *ResultView {
	if v.Selection == nil {
		v.Selection = ui.NewSet[int]()
	}
	if v.Cells == nil {
		v.Cells = ui.NewSignal(ui.ColumnRange{})
	}
	if v.Layout == nil {
		v.Layout = ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal)
	}
	return v
}

// ClearSelection forgets the rows and cells chosen.
func (v *ResultView) ClearSelection() {
	v.ready()
	v.Selection.Clear()
	v.Cells.Set(ui.ColumnRange{})
}

// ColumnWidths are the widths the columns were given, by ID.
func (v *ResultView) ColumnWidths() map[string]float32 {
	v.ready()
	widths := maps.Clone(v.Layout.Peek().Widths)
	if widths == nil {
		widths = map[string]float32{}
	}
	return widths
}

// SetColumnWidths gives the columns widths, by ID.
func (v *ResultView) SetColumnWidths(widths map[string]float32) {
	v.ready()
	l := v.Layout.Peek()
	l.Widths = widths
	v.Layout.Set(l)
}

func NewState() *State {
	ctx, cancel := context.WithCancel(context.Background())
	d := &State{
		Ctx: ctx, Cancel: cancel, DraftDriver: "sqlite",
		BrowserWidth: 26, InspectorWidth: 76, EditorHeight: 180,
		EditorCollapsed: true, History: map[string][]string{},
		PageSize: database.DefaultRows, ShowBrowser: true, Region: ResultsRegion,
		InspectorField: -1, Rev: pane.NewRev(),
	}
	for i := range d.Results {
		v := &d.Results[i]
		v.SelectedRow = -1
		v.ready()
	}
	return d
}

func (d *State) CurrentResult() *ResultView { return &d.Results[d.ActiveResult] }

// Loading reports whether the active result is waiting for data.
func (d *State) Loading() bool {
	if d.ActiveResult == QueryResult {
		return d.QueryLoad.Busy
	}
	return d.RowsLoad.Busy
}

// Busy reports whether any background work is running.
func (d *State) Busy() bool {
	return d.SchemaLoad.Busy || d.RowsLoad.Busy || d.QueryLoad.Busy || d.FunctionLoad.Busy
}

func (d *State) SelectResult(index int) {
	d.ActiveResult = index
	d.Region = ResultsRegion
	if index == QueryResult {
		d.EditorCollapsed = false
	}
}

func (d *State) ResetBrowse() {
	d.Sort = ui.SortOrder{}
	d.LoadedSort = ui.SortOrder{}
	d.Filter = database.RowOptions{}
	d.FilterDrafts, d.FilterOpen = nil, false
	d.CountKey, d.PageInput = "", ""
	d.Results[DataResult].Offset = 0
	d.Edits = Edits{}
}

func (d *State) RememberQuery(profile, query string) {
	if profile == "" || query == "" {
		return
	}
	if d.History == nil {
		d.History = map[string][]string{}
	}
	history := []string{query}
	for _, old := range d.History[profile] {
		if old != query && len(history) < 20 {
			history = append(history, old)
		}
	}
	d.History[profile] = history
}

func (d *State) HasSelectedRow() bool {
	v := d.CurrentResult()
	return v.SelectedRow >= 0 && v.SelectedRow < len(v.Result.Rows)
}

func (d *State) abandonLoads() {
	d.SchemaLoad.Abandon()
	d.RowsLoad.Abandon()
	d.CountLoad.Abandon()
	d.QueryLoad.Abandon()
	d.FunctionLoad.Abandon()
	if d.QueryCancel != nil {
		d.QueryCancel()
		d.QueryCancel = nil
	}
}

func (d *State) Close() {
	d.abandonLoads()
	d.ExportSeq++
	if d.Cancel != nil {
		d.Cancel()
	}
}

func (d *State) ClearProfile() {
	d.abandonLoads()
	d.ExportSeq++
	d.Profile, d.Schema, d.Table, d.Status = "", "", "", ""
	d.ReadOnly, d.SchemaLimited = false, false
	d.Tables, d.FunctionEditor = nil, nil
	d.ShowFunctionDefinition, d.ShowStructure = false, false
	d.ConfirmSQL, d.ConfirmReason, d.Pending = "", "", nil
	d.InspectorField = -1
	d.ResetBrowse()
	d.ResetResults()
}

// ResetResults empties the results for another connection, keeping the
// signals their grids are bound to.
func (d *State) ResetResults() {
	for i := range d.Results {
		d.Results[i].reset()
	}
}

// reset empties the view for another connection. Its signals stay, and
// are emptied: the grid the view made is bound to them, and a view
// without them would fail the next frame.
func (v *ResultView) reset() {
	sel, cells, layout, cols := v.Selection, v.Cells, v.Layout, v.selectedColumns
	*v = ResultView{SelectedRow: -1, Selection: sel, Cells: cells, Layout: layout, selectedColumns: cols}
	v.ClearSelection()
	v.Layout.Set(ui.TableLayout{})
}

// Guard runs action now, or holds it until the user decides what happens to
// staged edits when the action would replace the rows they belong to.
func (d *State) Guard(action func()) {
	if d.Edits.Count() == 0 {
		action()
		return
	}
	d.Pending = action
}
