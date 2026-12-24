package desktop

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	databasepane "larik/internal/desktop/plugins/database"
	database "larik/internal/desktop/plugins/database/data"
)

type databasePane = databasepane.State

type savedDatabase = databasepane.Saved

func (p *Pane) databaseState() *databasepane.State {
	if p == nil {
		return nil
	}
	d, _ := p.instance.(*databasepane.State)
	return d
}

func (p *Pane) databaseSnapshot() *savedDatabase {
	if p.databaseState() == nil {
		return nil
	}
	return p.databaseState().Snapshot()
}

func (a *App) startDatabase(p *Pane) { a.startDatabaseSaved(p, nil) }

func (a *App) startDatabaseSaved(p *Pane, saved *savedDatabase) {
	if p == nil || p.closed || !p.empty {
		return
	}
	a.ensureDatabaseStore()
	d := databasepane.NewState()
	d.PageSize, d.ShowBrowser = prefs.DatabasePageSize, prefs.DatabaseShowBrowser
	p.empty, p.instance = false, d
	a.ensureDatabaseEditor(p)
	d.Restore(saved)
	if err := a.dbStore.Err(); err != nil {
		d.Status = err.Error()
	} else if d.Profile != "" {
		if profile, ok := a.dbStore.Get(d.Profile); ok {
			d.Driver, d.ReadOnly = profile.Driver, profile.ReadOnly
			if profile.HasPassword && a.dbSecretsLoading {
				d.Status = "Loading saved password…"
			} else {
				a.databaseLoadSchema(p)
			}
		} else {
			d.ClearProfile()
		}
	}
	if p.Tab != nil && a.tab() == p.Tab && p.Tab.Focus == p {
		a.focusReq = p
	}
	a.changed()
}

func (a *App) ensureDatabaseStore() {
	if a.dbStore == nil {
		a.dbStore = loadDatabaseStoreMetadata(databaseStorePath(), systemDatabaseSecrets{})
		a.applyDatabaseTimeout()
		store := a.dbStore
		win := a.win
		a.dbSecretsLoading = true
		go func() {
			store.hydrateSecrets()
			update := func() {
				if a.dbStore != store {
					return
				}
				a.dbSecretsLoading = false
				for _, tab := range a.tabs {
					for _, pane := range tab.panes() {
						if pane.databaseState() == nil || pane.databaseState().Profile == "" {
							continue
						}
						profile, ok := store.Get(pane.databaseState().Profile)
						if ok && profile.HasPassword {
							a.databaseLoadSchema(pane)
						}
					}
				}
			}
			if win != nil {
				win.Update(func() {
					if a.win == win {
						update()
					}
				})
			} else {
				a.post(update)
			}
		}()
	}
}

func (a *App) ensureDatabaseEditor(p *Pane) {
	d := p.databaseState()
	if d == nil || d.SQL != nil {
		return
	}
	d.SQL = &editor.State{Buffer: editor.NewBuffer(""), Placeholder: "SELECT * FROM …", Label: "SQL query", NoFolding: true, NoScrollPastEnd: true}
	d.SQL.Buffer.SetLanguage(editor.LanguageNamed("sql"))
	d.SQL.OnInput = func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEnter && ev.Mods == ui.Cmd {
			a.databaseRunQuery(p)
			return true
		}
		return false
	}
	d.SQL.OnCompletion = func(req editor.CompletionRequest) {
		d.SQL.ShowCompletions(req.Offset-len(req.Prefix), databasepane.Completions(d.Driver, d.Tables, d.Schema, d.Table, d.SQL, req))
	}
}

func (a *App) databaseRuntime(p *Pane) databasepane.Runtime {
	d := p.databaseState()
	return databasepane.Runtime{
		State: d, Manager: a.dbStore.Manager, Profile: a.dbStore.Get,
		Work: func(fn func()) { go fn() },
		Update: func(fn func()) {
			if a.win != nil {
				a.win.Update(fn)
			} else {
				a.post(fn)
			}
		},
		Alive:    func() bool { return !p.closed && p.databaseState() == d },
		CopyText: func(value string) { a.services.WriteClipboard(value) },
	}
}

// applyDatabaseTimeout gives database operations the time limit chosen in Settings.
func (a *App) applyDatabaseTimeout() {
	if a.dbStore != nil {
		a.dbStore.Manager().SetTimeout(time.Duration(prefs.DatabaseTimeout) * time.Second)
	}
}

func (a *App) databaseLoadSchema(p *Pane) { a.databaseRuntime(p).LoadSchema() }
func (a *App) databaseLoadRows(p *Pane, offset int) {
	p.databaseState().Results[databasepane.DataResult].Offset = offset
	a.databaseRuntime(p).LoadRows(true)
}
func (a *App) databaseRunQuery(p *Pane) { a.databaseRuntime(p).RunQuery() }

func (a *App) databaseSelectProfile(p *Pane, name string) {
	d := p.databaseState()
	if d == nil || d.Profile == name {
		return
	}
	d.Guard(func() { a.databaseSwitchProfile(p, name) })
	a.changed()
}

func (a *App) databaseSwitchProfile(p *Pane, name string) {
	d := p.databaseState()
	d.ClearProfile()
	d.Profile = name
	if config, ok := a.dbStore.Get(name); ok {
		d.Driver, d.ReadOnly = config.Driver, config.ReadOnly
		if config.HasPassword && a.dbSecretsLoading {
			d.Status = "Loading saved password…"
		} else {
			a.databaseLoadSchema(p)
		}
	}
	a.changed()
}

func (a *App) databaseBeginProfile(p *Pane, name string) {
	if p == nil || p.databaseState() == nil {
		return
	}
	databasepane.BeginProfile(p.databaseState(), name, a.dbStore)
}

func (a *App) databaseSaveProfile(p *Pane) {
	name, oldName, ok := databasepane.SaveProfile(p.databaseState(), a.dbStore)
	if !ok {
		return
	}
	for _, tab := range a.tabs {
		for _, other := range tab.panes() {
			d := other.databaseState()
			if d == nil || other != p && (oldName == "" || d.Profile != oldName) {
				continue
			}
			d.Profile = name
			for i := range d.Results {
				d.Results[i] = databasepane.ResultView{SelectedRow: -1}
			}
			a.databaseLoadSchema(other)
		}
	}
	a.changed()
}

func (a *App) databaseDeleteProfile(p *Pane, name string) {
	if err := databasepane.DeleteProfile(name, a.dbStore); err != nil {
		p.databaseState().Status = err.Error()
		return
	}
	for _, tab := range a.tabs {
		for _, other := range tab.panes() {
			if other.databaseState() != nil && other.databaseState().Profile == name {
				other.databaseState().ClearProfile()
			}
		}
	}
	p.databaseState().Deleting, p.databaseState().Editing = false, false
	a.changed()
}

func (a *App) databaseChooseFile(p *Pane) {
	win := a.win
	if win == nil {
		return
	}
	d := p.databaseState()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Choose SQLite database", DefaultPath: p.startDir})
		win.Update(func() {
			if p.closed || p.databaseState() != d {
				return
			}
			if err != nil {
				d.Status = err.Error()
			} else if len(paths) > 0 {
				d.DraftValue = paths[0]
			}
		})
	}()
}

func (a *App) databaseIconButton(c *ui.Context, id string, graphic *ui.SVG, tip string, disabled bool, action func()) {
	b := ui.Box(c.Key(id)).Size(30, 30).Center().Focusable().Radius(6).Label(tip).Tooltip(tip).Disabled(disabled)
	if b.Hovered() {
		b.Background(c.Theme().SurfaceHover)
	}
	b.Children(func() { ui.Icon(c, graphic).Size(15, 15).TextColor(c.Theme().Text) })
	if b.Clicked() && action != nil {
		action()
	}
}

var (
	dbBackIcon       = databaseSVG(`<path d="m15 18-6-6 6-6"/>`)
	dbPanelIcon      = databaseSVG(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/>`)
	dbPanelRightIcon = databaseSVG(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M15 3v18"/>`)
)

func databaseSVG(body string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`))
}

func (a *App) databaseToolbar(c *ui.Context, p *Pane, focusConnection bool) {
	d := p.databaseState()
	theme := c.Theme()
	ui.Row(c).Height(44).Gap(7).Padding(5, 10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
		ui.Icon(c, icon("database")).Size(16, 16).TextColor(theme.Accent)
		if d.Editing {
			label := "Add connection"
			if d.OldName != "" {
				label = "Edit " + d.OldName
			}
			ui.Text(c, label).FontSize(13).Bold().Grow(1).SingleLine()
			return
		}
		names := append([]string{"Choose connection"}, a.dbStore.Names()...)
		selection := d.Profile
		if selection == "" {
			selection = names[0]
		}
		choice := ui.Select(c.Key("db-profile-choice"), &selection, names).Width(205).MinWidth(90).Label("Database connection")
		if focusConnection {
			choice.Focus()
		}
		if choice.Changed() {
			if selection == names[0] {
				selection = ""
			}
			a.databaseSelectProfile(p, selection)
		}
		a.databaseIconButton(c, "db-add-profile", icon("plus"), "Add connection", false, func() { a.databaseBeginProfile(p, "") })
		a.databaseIconButton(c, "db-edit-profile", icon("pencil"), "Edit connection", d.Profile == "", func() { a.databaseBeginProfile(p, d.Profile) })
		if d.Profile == "" {
			ui.Spacer(c)
			return
		}
		a.databaseIconButton(c, "db-refresh", icon("rotate-ccw"), "Refresh database objects", d.SchemaLoad.Busy, func() { d.Guard(func() { a.databaseLoadSchema(p) }) })
		if d.ReadOnly {
			ui.Text(c, "Read only").FontSize(11).TextColor(theme.TextMuted).SingleLine().Tooltip("This connection is read only. Edit the connection to allow changes.")
		}
		if !d.Compact {
			ui.Spacer(c)
			a.databaseIconButton(c, "db-objects-toggle", dbPanelIcon, "Show or hide objects", false, func() { d.ShowBrowser = !d.ShowBrowser; a.changed() })
			a.databaseIconButton(c, "db-details-toggle", dbPanelRightIcon, "Show or hide row details", !d.HasSelectedRow(), func() { d.ShowDetails = !d.ShowDetails; a.changed() })
		} else {
			ui.Spacer(c)
		}
	})
}

func (a *App) databaseView(c *ui.Context, p *Pane, opacity float32) {
	d := p.databaseState()
	theme := c.Theme()
	wantFocus := a.focusReq == p && a.tab() == p.Tab
	_, profileExists := a.dbStore.Get(d.Profile)
	focus := d.PlanFocus(wantFocus, profileExists, a.dbStore.Err() == nil)
	databasepane.View(c, theme, databasepane.DatabaseView{
		ID: strconv.Itoa(p.ID), Narrow: &d.Narrow, Compact: &d.Compact,
		LegacyEditorPercent: &d.LegacyEditorPercent, EditorHeight: &d.EditorHeight,
		BrowserWidth: &d.BrowserWidth, InspectorWidth: &d.InspectorWidth, Region: &d.Region,
		Editing: func() bool { return d.Editing }, ShowBrowser: func() bool { return d.ShowBrowser },
		ShowDetails: func() bool { return d.ShowDetails }, HasSelectedRow: d.HasSelectedRow,
		Profile: func() string { return d.Profile }, ProfileExists: func(name string) bool { _, ok := a.dbStore.Get(name); return ok },
		StoreError: a.dbStore.Err,
		Header:     func() { a.databaseToolbar(c, p, focus.Connection) },
		Form: func() {
			databasepane.ProfileForm(c, theme, databasepane.FormOptions{
				State: d, FocusName: focus.Name, PasswordField: func(label string) {
					config, ok := a.dbStore.Get(d.OldName)
					databasepane.PasswordField(c, d, label, ok && config.HasPassword)
				},
				ChooseSQLiteFile: func() { a.databaseChooseFile(p) },
				Test: func() {
					databasepane.TestConnection(d, a.dbStore, func(fn func()) { go fn() }, func(fn func()) {
						if a.win != nil {
							a.win.Update(fn)
						} else {
							a.post(fn)
						}
					}, func() bool { return !p.closed && p.databaseState() == d })
				},
				Save: func() { a.databaseSaveProfile(p) }, Delete: func(name string) { a.databaseDeleteProfile(p, name) },
			})
		},
		Empty: func() {
			databasepane.Empty(c, theme, databasepane.EmptyOptions{State: d, Names: a.dbStore.Names(), DatabaseIcon: icon("database"),
				Refresh: func() { a.databaseLoadSchema(p); a.changed() }, Add: func() { a.databaseBeginProfile(p, "") }})
		},
		Objects: func() {
			databasepane.Objects(c, theme, d, func(object database.Table) { a.databaseRuntime(p).OpenObject(object); a.changed() },
				func(m *ui.Menu, object database.Table) { a.databaseObjectMenu(c, p, m, object) })
		},
		Center: func() {
			a.ensureDatabaseEditor(p)
			r := a.databaseRuntime(p)
			shortcut := "Ctrl+Enter"
			if runtime.GOOS == "darwin" {
				shortcut = "⌘↩"
			}
			databasepane.Center(c, theme, databasepane.CenterOptions{
				State: d, PaneOpacity: opacity, BackIcon: dbBackIcon, CopyIcon: icon("copy"),
				RunShortcut: shortcut, FocusSQL: focus.SQL, IconButton: func(id string, graphic *ui.SVG, tip string, disabled bool, action func()) {
					a.databaseIconButton(c, id, graphic, tip, disabled, action)
				},
				OpenObject: func(object database.Table) { r.OpenObject(object) }, RunQuery: func() { r.RunQuery() },
				RunSQL:      func(query string) { r.Execute(query) },
				RunAnalyze:  func(query string) { r.RunAnalyze(query) },
				CancelQuery: r.CancelQuery,
				ConfirmRun:  func(bool) { r.ExecuteConfirmed(d.ConfirmSQL, database.DefaultRows) },
				DrawResults: func() { a.databaseResults(c, theme, p, opacity) },
			})
		},
		Inspector: func() {
			databasepane.Inspector(c, theme, databasepane.InspectorOptions{State: d, BackIcon: dbBackIcon, CopyIcon: icon("copy"), EditIcon: icon("pencil"),
				IconButton: func(id string, graphic *ui.SVG, tip string, disabled bool, action func()) {
					a.databaseIconButton(c, id, graphic, tip, disabled, action)
				}})
		},
	})
	if wantFocus {
		a.focusReq = nil
	}
}

func (a *App) databaseResults(c *ui.Context, theme *ui.Theme, p *Pane, opacity float32) {
	r := a.databaseRuntime(p)
	databasepane.Results(c, theme, databasepane.ResultsOptions{
		State: p.databaseState(), PaneOpacity: opacity,
		Export: func() { a.databaseExportResult(p) }, LoadRows: func() { r.LoadRows(true) },
		LoadMore: r.LoadMore, Commit: r.Commit, Discard: r.Discard, Preview: r.ChangePreview,
		OpenStructure: func() {
			if object, ok := databasepane.FindObject(p.databaseState().Tables, p.databaseState().Schema, p.databaseState().Table); ok {
				a.databaseRuntime(p).OpenStructure(object)
			}
		},
	})
}

func (a *App) databaseObjectMenu(c *ui.Context, p *Pane, m *ui.Menu, object database.Table) {
	r := a.databaseRuntime(p)
	databasepane.ObjectMenu(m, object, p.databaseState().Driver, databasepane.ObjectMenuActions{
		Open: func() { r.OpenObject(object) }, OpenStructure: func() { r.OpenStructure(object) },
		CopyText:     func(value string) { c.Services().WriteClipboard(value) },
		CopyFunction: func() { r.CopyFunctionDefinition(object) }, CopyCreation: func() { r.CopyCreationStatement(object) },
		ExportCSV: func() { a.databaseExportObject(p, object) },
	})
}

func (a *App) databaseExportResult(p *Pane) {
	d := p.databaseState()
	v := d.CurrentResult()
	if len(v.Result.Columns) == 0 {
		return
	}
	data, err := databasepane.CSV(v.Result)
	if err != nil {
		v.Status = err.Error()
		return
	}
	name := "database-query.csv"
	if d.ActiveResult == databasepane.DataResult {
		name = "database-data.csv"
		if d.Table != "" {
			name = d.Table + ".csv"
		}
	}
	a.databaseSaveCSV(p, name, data, d.ActiveResult)
}

func (a *App) databaseExportObject(p *Pane, object database.Table) {
	d := p.databaseState()
	v := &d.Results[databasepane.DataResult]
	source := object.Schema + "." + object.Name
	if v.Source == source && len(v.Result.Columns) > 0 {
		data, err := databasepane.CSV(v.Result)
		if err != nil {
			d.Status = err.Error()
			return
		}
		a.databaseSaveCSV(p, object.Name+".csv", data, databasepane.DataResult)
		return
	}
	d.ExportSeq++
	seq, profile, limit := d.ExportSeq, d.Profile, d.PageSize
	d.Status = "Loading rows for CSV export…"
	go func() {
		result, err := a.dbStore.Manager().Rows(d.Ctx, profile, object.Schema, object.Name, 0, limit, false)
		update := func() {
			if p.closed || p.databaseState() != d || d.Ctx.Err() != nil || d.ExportSeq != seq {
				return
			}
			if err != nil {
				d.Status = "Export failed: " + err.Error()
				return
			}
			data, err := databasepane.CSV(result)
			if err != nil {
				d.Status = "Export failed: " + err.Error()
				return
			}
			d.Status = ""
			a.databaseSaveCSV(p, object.Name+".csv", data, databasepane.DataResult)
		}
		if a.win != nil {
			a.win.Update(update)
		} else {
			a.post(update)
		}
	}()
}

func (a *App) databaseSaveCSV(p *Pane, suggested string, data []byte, result int) {
	win := a.win
	if win == nil {
		p.databaseState().Results[result].Status = "CSV export requires an open window"
		return
	}
	d := p.databaseState()
	suggested = strings.NewReplacer("/", "_", "\\", "_").Replace(suggested)
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: "Export loaded database results", DefaultPath: suggested,
			Filters: []mygo.FileFilter{{Name: "CSV", Extensions: []string{"csv"}}}})
		if err == nil && path != "" {
			err = os.WriteFile(path, data, 0o644)
		}
		win.Update(func() {
			if p.closed || p.databaseState() != d {
				return
			}
			if err != nil {
				d.Results[result].Status = "Export failed: " + err.Error()
			} else if path != "" {
				d.Results[result].Status = "Exported loaded results to CSV"
			}
		})
	}()
}

func (a *App) databaseRefreshShortcut(c *ui.Context) {
	t := a.tab()
	if t == nil || t.Focus == nil || t.Focus.databaseState() == nil || a.paletteOpen || a.cheatOpen {
		return
	}
	p := t.Focus
	p.databaseState().Shortcuts(c, func() { a.databaseLoadSchema(p) }, func() { a.databaseRuntime(p).Commit() })
}

func (p *Pane) databaseLabel() (string, string) {
	if p.databaseState() == nil || p.databaseState().Profile == "" {
		return "Database", ""
	}
	return "Database", p.databaseState().Profile
}
