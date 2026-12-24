package database

import (
	"sort"
	"strings"

	database "larik/internal/desktop/plugins/database/data"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func Objects(theme *ui.Theme, d *State, onOpen func(database.Table), menu func(*ui.Menu, database.Table)) {
	search := strings.ToLower(strings.TrimSpace(d.Search))
	schemaOptions := []string{"All schemas"}
	seenSchemas := make(map[string]bool)
	for _, table := range d.Tables {
		if !seenSchemas[table.Schema] {
			seenSchemas[table.Schema] = true
			name := table.Schema
			if name == "" {
				name = "Default"
			}
			schemaOptions = append(schemaOptions, name)
		}
	}
	sort.Strings(schemaOptions[1:])
	if d.SchemaFilter == "" || !ContainsString(schemaOptions, d.SchemaFilter) {
		d.SchemaFilter = "All schemas"
	}
	schemas := make([]string, 0)
	visible := make(map[string][]database.Table)
	for _, table := range d.Tables {
		schemaName := table.Schema
		if schemaName == "" {
			schemaName = "Default"
		}
		if d.SchemaFilter != "All schemas" && schemaName != d.SchemaFilter {
			continue
		}
		if search == "" || strings.Contains(strings.ToLower(table.Schema), search) || strings.Contains(strings.ToLower(table.Name), search) {
			if _, ok := visible[table.Schema]; !ok {
				schemas = append(schemas, table.Schema)
			}
			visible[table.Schema] = append(visible[table.Schema], table)
		}
	}
	// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.BorderColor(theme.Border), s.BorderWidth(0, 1, 0, 0)).Children(func() {
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Padding(7, 9), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep d.Search in a *ui.Signal and pass it
			ui.SearchField(&d.Search).Placeholder("Find tables, views, functions").Key("db-items-search").Label("Find database objects").Style(s.Grow(1), s.MinWidth(0)).
				OnShortcut(0, ui.KeyEscape, func() { d.Search = "" })
		})
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Gap(8), s.Padding(7, 9), s.BorderColor(theme.Border), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep d.SchemaFilter in a *ui.Signal and pass it
			ui.Select(&d.SchemaFilter, schemaOptions).Key("db-schema-filter").Label("Filter by schema").Style(s.Grow(1), s.MinWidth(0))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if search != "" {
			matches := 0
			for _, tables := range visible {
				matches += len(tables)
			}
			total := 0
			for _, table := range d.Tables {
				schemaName := table.Schema
				if schemaName == "" {
					schemaName = "Default"
				}
				if d.SchemaFilter == "All schemas" || d.SchemaFilter == schemaName {
					total++
				}
			}
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("%d of %d objects", matches, total).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Padding(7, 12))
		}
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			ui.Tree(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, schema := range schemas {
					if d.SchemaOpen == nil {
						d.SchemaOpen = map[string]*bool{}
					}
					open := d.SchemaOpen[schema]
					if open == nil {
						initial := true
						open = &initial
						d.SchemaOpen[schema] = open
					}
					if search != "" {
						*open = true
					}
					name := schema
					if name == "" {
						name = "Default"
					}
					// TODO(mygo 1.0): ui.TreeItem is gone: ui.Tree(roots, key, children, row) makes the tree from data, and what is open is .Expanded(set), a *ui.Set of keys
					item := ui.TreeItem(name, open, func() {
						for _, table := range visible[schema] {
							label := ObjectMarker(table.Type) + "  " + table.Name
							row := ui.TreeItem(label, nil, nil).Key("db-table-" + table.Schema + "." + table.Name).Selected(d.Schema == table.Schema && d.Table == table.Name)
							if row.Clicked() {
								onOpen(table)
							}
							row.ContextMenu(func(m *ui.Menu) { menu(m, table) })
						}
					}).Key("db-schema-" + schema)

					if item.Clicked() {
						*open = true
					}
				}
			}).Style(s.Padding(6, 8))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(schemas) == 0 && !d.SchemaLoad.Busy {
				message := "No tables, views, or functions in this connection."
				if search != "" {
					message = "No objects match this search."
				}
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(message).Style(s.Padding(12), s.TextColor(theme.TextMuted))
			} else if len(schemas) == 0 && d.SchemaLoad.Busy {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Loading database objects…").Style(s.Padding(12), s.TextColor(theme.TextMuted))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.SchemaLimited {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Showing the first 500 objects. Open others from the SQL editor.").Style(s.FontSize(11), s.Padding(8, 12), s.TextColor(theme.TextMuted))
			}
		})
	})
}
