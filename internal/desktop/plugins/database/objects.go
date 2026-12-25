package database

import (
	"fmt"
	"larik/internal/desktop/locales"
	"slices"
	"sort"
	"strings"

	"larik/internal/desktop/pane"
	database "larik/internal/desktop/plugins/database/data"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// objectNode is a row of the objects tree: a schema, or a table of one.
type objectNode struct {
	Schema string
	Table  *database.Table
}

func (n objectNode) key() string {
	if n.Table == nil {
		return "s:" + n.Schema
	}
	return "t:" + n.Table.Schema + "." + n.Table.Name
}

func (n objectNode) label() string {
	if n.Table != nil {
		return ObjectMarker(n.Table.Type) + "  " + n.Table.Name
	}
	if n.Schema == "" {
		return "Default"
	}
	return n.Schema
}

// schemaOptions are the choices of the schema filter.
func (d *State) schemaOptions() []string {
	options := []string{"All schemas"}
	seen := map[string]bool{}
	for _, table := range d.Tables {
		if !seen[table.Schema] {
			seen[table.Schema] = true
			name := table.Schema
			if name == "" {
				name = "Default"
			}
			options = append(options, name)
		}
	}
	sort.Strings(options[1:])
	return options
}

// visibleObjects are the schemas the search and filter leave, in order,
// and their tables; total is how many objects the filter alone leaves.
func (d *State) visibleObjects() (schemas []string, visible map[string][]database.Table, total int) {
	search := strings.ToLower(strings.TrimSpace(d.Search))
	filter := d.SchemaFilter
	if filter == "" || !ContainsString(d.schemaOptions(), filter) {
		filter = "All schemas"
	}
	visible = map[string][]database.Table{}
	for _, table := range d.Tables {
		name := table.Schema
		if name == "" {
			name = "Default"
		}
		if filter != "All schemas" && name != filter {
			continue
		}
		total++
		if search == "" || strings.Contains(strings.ToLower(table.Schema), search) || strings.Contains(strings.ToLower(table.Name), search) {
			if _, ok := visible[table.Schema]; !ok {
				schemas = append(schemas, table.Schema)
			}
			visible[table.Schema] = append(visible[table.Schema], table)
		}
	}
	return schemas, visible, total
}

func Objects(theme *ui.Theme, d *State, onOpen func(database.Table), menu func(*ui.Menu, database.Table)) {
	rev := d.Rev
	muted := s.TextColor(theme.TextMuted)
	border := s.BorderColor(theme.Border)
	searchText := pane.Field(rev, func() string { return d.Search }, func(t string) { d.Search = t })
	options := pane.Live(rev, d.schemaOptions)
	schemaFilter := pane.Field(rev, func() string {
		if d.SchemaFilter == "" || !ContainsString(d.schemaOptions(), d.SchemaFilter) {
			return "All schemas"
		}
		return d.SchemaFilter
	}, func(t string) { d.SchemaFilter = t })
	ui.Column().Style(s.Grow(1), s.MinWidth(0), border, s.BorderWidth(0, 1, 0, 0)).Children(func() {
		ui.Row().Style(s.Padding(7, 9), border, s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.SearchField(searchText).Placeholder("Find tables, views, functions").Key("db-items-search").Label("Find database objects").Style(s.Grow(1), s.MinWidth(0)).
				OnShortcut(0, ui.KeyEscape, func() { d.Search = ""; rev.Bump() })
		})
		ui.Row().Style(s.Gap(8), s.Padding(7, 9), border, s.Align(s.Center), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Select(schemaFilter, options).Key("db-schema-filter").Label("Filter by schema").Style(s.Grow(1), s.MinWidth(0))
		})
		ui.Show(pane.Bool(rev, func() bool { return strings.TrimSpace(d.Search) != "" }), func() {
			ui.Text(pane.Live(rev, func() string {
				_, visible, total := d.visibleObjects()
				matches := 0
				for _, tables := range visible {
					matches += len(tables)
				}
				return fmt.Sprintf("%d of %d objects", matches, total)
			})).Style(s.FontSize(11), muted, s.Padding(7, 12))
		})
		roots := pane.Live(rev, func() []objectNode {
			schemas, _, _ := d.visibleObjects()
			nodes := make([]objectNode, len(schemas))
			for i, schema := range schemas {
				nodes[i] = objectNode{Schema: schema}
			}
			return nodes
		})
		children := func(n objectNode) []objectNode {
			if n.Table != nil {
				return nil
			}
			rev.Track()
			_, visible, _ := d.visibleObjects()
			nodes := make([]objectNode, len(visible[n.Schema]))
			for i := range visible[n.Schema] {
				nodes[i] = objectNode{Schema: n.Schema, Table: &visible[n.Schema][i]}
			}
			return nodes
		}
		// What is open: schemas open as they first show, all of them while
		// a search runs, and the user's choice stays in d.SchemaOpen.
		open := ui.NewSet[string]()
		ui.WatchFunc(pane.Live(rev, func() []string {
			schemas, _, _ := d.visibleObjects()
			searching := strings.TrimSpace(d.Search) != ""
			var keys []string
			for _, schema := range schemas {
				if on := d.SchemaOpen[schema]; searching || on == nil || *on {
					keys = append(keys, objectNode{Schema: schema}.key())
				}
			}
			slices.Sort(keys)
			return keys
		}), func(keys, _ []string) {
			if !slices.Equal(keys, sortedKeys(open.PeekKeys())) {
				open.Replace(keys...)
			}
		}, slices.Equal)
		ui.WatchFunc(func() []string { return sortedKeys(open.Keys()) }, func(keys, _ []string) {
			if d.SchemaOpen == nil {
				d.SchemaOpen = map[string]*bool{}
			}
			changed := false
			schemas, _, _ := d.visibleObjects()
			for _, schema := range schemas {
				on := slices.Contains(keys, objectNode{Schema: schema}.key())
				if cur := d.SchemaOpen[schema]; cur == nil || *cur != on {
					d.SchemaOpen[schema] = &on
					changed = true
				}
			}
			if changed {
				rev.Bump()
			}
		}, slices.Equal)
		ui.ScrollView().Style(s.Grow(1)).Children(func() {
			ui.Tree(roots, objectNode.key, children, func(n objectNode, r ui.TreeRow) {
				row := r.Element()
				if n.Table == nil {
					ui.Text(n.label()).Style(s.SingleLine(true), s.MinWidth(0))
					row.Key("db-schema-" + n.Schema)
					return
				}
				table := *n.Table
				row.Key("db-table-" + table.Schema + "." + table.Name)
				row.Selected(pane.Bool(rev, func() bool { return d.Schema == table.Schema && d.Table == table.Name }))
				label := ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text(n.label()).Style(s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
				})
				label.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress && ev.Button == 0 {
						onOpen(table)
						rev.Bump()
					}
				})
				row.ContextMenu(func(m *ui.Menu) { menu(m, table) })
			}).Expanded(open).RowLabel(objectNode.label).Label("Database objects").Style(s.Padding(6, 8))
			ui.Show(pane.Bool(rev, func() bool { schemas, _, _ := d.visibleObjects(); return len(schemas) == 0 }), func() {
				ui.Show(pane.Bool(rev, func() bool { return d.SchemaLoad.Busy }), func() {
					ui.Row().Style(s.Padding(12, 12, 0, 12)).Children(func() { pane.Spinner(14) })
				})
				ui.Text(pane.Live(rev, func() string {
					switch {
					case d.SchemaLoad.Busy:
						return locales.DbObjectsLoading()
					case strings.TrimSpace(d.Search) != "":
						return "No objects match this search."
					}
					return "No tables, views, or functions in this connection."
				})).Style(s.Padding(12), muted)
			})
			ui.Show(pane.Bool(rev, func() bool { return d.SchemaLimited }), func() {
				ui.Text("Showing the first 500 objects. Open others from the SQL editor.").Style(s.FontSize(11), s.Padding(8, 12), muted)
			})
		})
	})
}

func sortedKeys(keys []string) []string {
	keys = slices.Clone(keys)
	slices.Sort(keys)
	return keys
}
