package database

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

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

// State is the database pane's persistent UI state. Connection credentials
// remain in the host's profile store, never in a pane snapshot.
type State struct {
	Ctx                                            context.Context
	Cancel                                         context.CancelFunc
	Seq                                            uint64
	Profile                                        string
	Driver                                         string
	EmptyChoice                                    string
	Tables                                         []database.Table
	SchemaOpen                                     map[string]*bool
	Schema, Table                                  string
	SQL                                            *editor.State
	FunctionEditor                                 *editor.State
	FunctionStatus                                 string
	ShowFunctionDefinition                         bool
	ShowStructure                                  bool
	ExportSeq                                      uint64
	Search                                         string
	SchemaFilter                                   string
	PageSize                                       int
	Sort, LoadedSort                               ui.SortOrder
	Filter                                         database.RowOptions
	FilterColumn, FilterValue                      string
	FilterNull, FilterOpen                         bool
	History                                        map[string][]string
	Results                                        [2]ResultView
	ActiveResult, Region                           int
	Loading                                        bool
	Status                                         string
	Editing, Deleting                              bool
	OldName, DraftName, DraftDriver, DraftValue    string
	DraftHost, DraftPort, DraftDatabase, DraftUser string
	DraftPasswordEnv, DraftPassword, DraftSSLMode  string
	DraftClearPassword                             bool
	DraftTrust                                     bool
	TestingConnection                              bool
	BrowserWidth, InspectorWidth, EditorHeight     float32
	EditorCollapsed                                bool
	LegacyEditorPercent                            float32
	ShowBrowser, ShowDetails                       bool
	Narrow, Compact                                bool
}

func (*State) Kind() string { return "database" }

type ResultView struct {
	Result      database.Result
	SelectedRow int
	Offset      int
	Elapsed     time.Duration
	Status      string
	Source      string
	Grid        ui.ListState
	Selection   ui.Selection[int]
	FocusGrid   bool
}

func NewState() *State {
	ctx, cancel := context.WithCancel(context.Background())
	d := &State{
		Ctx: ctx, Cancel: cancel, DraftDriver: "sqlite",
		BrowserWidth: 26, InspectorWidth: 76, EditorHeight: 180,
		EditorCollapsed: true, History: map[string][]string{},
		PageSize: database.DefaultRows, ShowBrowser: true, Region: ResultsRegion,
	}
	for i := range d.Results {
		d.Results[i].SelectedRow = -1
	}
	return d
}

func (d *State) CurrentResult() *ResultView { return &d.Results[d.ActiveResult] }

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
	d.FilterColumn, d.FilterValue = "", ""
	d.FilterNull, d.FilterOpen = false, false
	d.Results[DataResult].Offset = 0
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

func (d *State) Close() {
	d.Seq++
	d.ExportSeq++
	if d.Cancel != nil {
		d.Cancel()
	}
}

func (d *State) ClearProfile() {
	d.Seq++
	d.ExportSeq++
	d.Profile, d.Schema, d.Table, d.Status = "", "", "", ""
	d.Tables, d.FunctionEditor = nil, nil
	d.ShowFunctionDefinition, d.ShowStructure = false, false
	d.ResetBrowse()
	for i := range d.Results {
		d.Results[i] = ResultView{SelectedRow: -1}
	}
}
