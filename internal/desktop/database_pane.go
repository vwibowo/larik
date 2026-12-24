package desktop

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

func (a *App) databaseIconButton(id string, graphic *ui.SVG, tip string, disabled bool, action func()) {
	b := ui.Box().Key(id).Style(s.Width(30), s.Height(30), s.Align(s.Center), s.Justify(s.Center), s.Radius(6)).Focusable().Label(tip).Tooltip(tip).Disabled(disabled)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(s.Palette.SurfaceHover)
	}
	b.Children(func() { ui.Icon(graphic).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Text)) })
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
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

func (a *App) databaseToolbar(p *Pane, focusConnection bool) {
	d := p.databaseState()

	ui.Row().Style(s.Height(44), s.Gap(7), s.Padding(5, 10), s.Align(s.Center), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Icon(icon("database")).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.Accent))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.Editing {
			label := "Add connection"
			if d.OldName != "" {
				label = "Edit " + d.OldName
			}
			ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Bold), s.Grow(1), s.SingleLine(true))
			return
		}
		names := append([]string{"Choose connection"}, a.dbStore.Names()...)
		selection := d.Profile
		if selection == "" {
			selection = names[0]
		}
		// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selection in a *ui.Signal and pass it
		choice := ui.Select(&selection, names).Key("db-profile-choice").Style(s.Width(205), s.MinWidth(90)).Label("Database connection")
		if focusConnection {
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			choice.Focus()
		}
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if choice.Changed() {
			if selection == names[0] {
				selection = ""
			}
			a.databaseSelectProfile(p, selection)
		}
		a.databaseIconButton("db-add-profile", icon("plus"), "Add connection", false, func() { a.databaseBeginProfile(p, "") })
		a.databaseIconButton("db-edit-profile", icon("pencil"), "Edit connection", d.Profile == "", func() { a.databaseBeginProfile(p, d.Profile) })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.Profile == "" {
			ui.Spacer()
			return
		}
		a.databaseIconButton("db-refresh", icon("rotate-ccw"), "Refresh database objects", d.SchemaLoad.Busy, func() { d.Guard(func() { a.databaseLoadSchema(p) }) })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if d.ReadOnly {
			ui.Text("Read only").Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip("This connection is read only. Edit the connection to allow changes.")
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !d.Compact {
			ui.Spacer()
			a.databaseIconButton("db-objects-toggle", dbPanelIcon, "Show or hide objects", false, func() { d.ShowBrowser = !d.ShowBrowser; a.changed() })
			a.databaseIconButton("db-details-toggle", dbPanelRightIcon, "Show or hide row details", !d.HasSelectedRow(), func() { d.ShowDetails = !d.ShowDetails; a.changed() })
		} else {
			ui.Spacer()
		}
	})
}

func (a *App) databaseView(p *Pane, opacity float32) {
	c := ui.Current()
	d := p.databaseState()
	theme := c.Theme()
	wantFocus := a.focusReq == p && a.tab() == p.Tab
	_, profileExists := a.dbStore.Get(d.Profile)
	focus := d.PlanFocus(wantFocus, profileExists, a.dbStore.Err() == nil)
	databasepane.View(theme, databasepane.DatabaseView{
		ID: strconv.Itoa(p.ID), Narrow: &d.Narrow, Compact: &d.Compact,
		LegacyEditorPercent: &d.LegacyEditorPercent, EditorHeight: &d.EditorHeight,
		BrowserWidth: &d.BrowserWidth, InspectorWidth: &d.InspectorWidth, Region: &d.Region,
		Editing: func() bool { return d.Editing }, ShowBrowser: func() bool { return d.ShowBrowser },
		ShowDetails: func() bool { return d.ShowDetails }, HasSelectedRow: d.HasSelectedRow,
		Profile: func() string { return d.Profile }, ProfileExists: func(name string) bool { _, ok := a.dbStore.Get(name); return ok },
		StoreError: a.dbStore.Err,
		Header:     func() { a.databaseToolbar(p, focus.Connection) },
		Form: func() {
			databasepane.ProfileForm(theme, databasepane.FormOptions{
				State: d, FocusName: focus.Name, PasswordField: func(label string) {
					config, ok := a.dbStore.Get(d.OldName)
					databasepane.PasswordField(d, label, ok && config.HasPassword)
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
			databasepane.Empty(theme, databasepane.EmptyOptions{State: d, Names: a.dbStore.Names(), DatabaseIcon: icon("database"),
				Refresh: func() { a.databaseLoadSchema(p); a.changed() }, Add: func() { a.databaseBeginProfile(p, "") }})
		},
		Objects: func() {
			databasepane.Objects(theme, d, func(object database.Table) { a.databaseRuntime(p).OpenObject(object); a.changed() },
				func(m *ui.Menu, object database.Table) { a.databaseObjectMenu(p, m, object) })
		},
		Center: func() {
			a.ensureDatabaseEditor(p)
			r := a.databaseRuntime(p)
			shortcut := "Ctrl+Enter"
			if runtime.GOOS == "darwin" {
				shortcut = "⌘↩"
			}
			databasepane.Center(theme, databasepane.CenterOptions{
				State: d, PaneOpacity: opacity, BackIcon: dbBackIcon, CopyIcon: icon("copy"),
				RunShortcut: shortcut, FocusSQL: focus.SQL, IconButton: func(id string, graphic *ui.SVG, tip string, disabled bool, action func()) {
					a.databaseIconButton(id, graphic, tip, disabled, action)
				},
				OpenObject: func(object database.Table) { r.OpenObject(object) }, RunQuery: func() { r.RunQuery() },
				RunSQL:      func(query string) { r.Execute(query) },
				RunAnalyze:  func(query string) { r.RunAnalyze(query) },
				CancelQuery: r.CancelQuery,
				ConfirmRun:  func(bool) { r.ExecuteConfirmed(d.ConfirmSQL, database.DefaultRows) },
				DrawResults: func() { a.databaseResults(theme, p, opacity) },
			})
		},
		Inspector: func() {
			databasepane.Inspector(theme, databasepane.InspectorOptions{State: d, BackIcon: dbBackIcon, CopyIcon: icon("copy"), EditIcon: icon("pencil"),
				IconButton: func(id string, graphic *ui.SVG, tip string, disabled bool, action func()) {
					a.databaseIconButton(id, graphic, tip, disabled, action)
				}})
		},
	})
	if wantFocus {
		a.focusReq = nil
	}
}

func (a *App) databaseResults(theme *ui.Theme, p *Pane, opacity float32) {
	r := a.databaseRuntime(p)
	databasepane.Results(theme, databasepane.ResultsOptions{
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

func (a *App) databaseObjectMenu(p *Pane, m *ui.Menu, object database.Table) {
	c := ui.Current()
	r := a.databaseRuntime(p)
	databasepane.ObjectMenu(m, object, p.databaseState().Driver, databasepane.ObjectMenuActions{
		Open: func() { r.OpenObject(object) }, OpenStructure: func() { r.OpenStructure(object) },
		CopyText: func(value string) {
			// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
			c.Services().WriteClipboard(value)
		},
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

func (a *App) databaseRefreshShortcut() {
	t := a.tab()
	if t == nil || t.Focus == nil || t.Focus.databaseState() == nil || a.paletteOpen || a.cheatOpen {
		return
	}
	p := t.Focus
	p.databaseState().Shortcuts(func() { a.databaseLoadSchema(p) }, func() { a.databaseRuntime(p).Commit() })
}

func (p *Pane) databaseLabel() (string, string) {
	if p.databaseState() == nil || p.databaseState().Profile == "" {
		return "Database", ""
	}
	return "Database", p.databaseState().Profile
}
