package database

import (
	"github.com/egoist/mygo/ui"
)

// View owns the Larik database layout inside a Larik Desktop pane.
type DatabaseView struct {
	ID                                                              string
	Narrow, Compact                                                 *bool
	LegacyEditorPercent, EditorHeight, BrowserWidth, InspectorWidth *float32
	Region                                                          *int
	Editing, ShowBrowser, ShowDetails, HasSelectedRow               func() bool
	Profile                                                         func() string
	ProfileExists                                                   func(string) bool
	StoreError                                                      func() error
	Header, Form, Empty, Objects, Center, Inspector                 func()
}

type FocusPlan struct {
	SQL, Name, Connection bool
}

// PlanFocus chooses the visible input for a newly focused Database pane.
func (d *State) PlanFocus(wantFocus, profileExists, storeReady bool) FocusPlan {
	plan := FocusPlan{}
	plan.SQL = wantFocus && !d.Editing && storeReady && profileExists && !d.ShowStructure && !d.ShowFunctionDefinition
	if plan.SQL {
		d.EditorCollapsed = false
		d.Region = ResultsRegion
	}
	plan.Name = wantFocus && d.Editing
	plan.Connection = wantFocus && !plan.SQL && !plan.Name
	return plan
}

func View(c *ui.Context, theme *ui.Theme, v DatabaseView) ui.Element {
	pane := ui.Column(c.Key(v.ID + "-database")).Grow(1).MinWidth(0).MinHeight(0).
		Focusable()
	if bounds := pane.Bounds(); bounds.W > 0 {
		*v.Narrow, *v.Compact = bounds.W < 600, bounds.W < 980
		if *v.LegacyEditorPercent > 0 && bounds.H > 0 {
			if *v.LegacyEditorPercent == 34 {
				*v.EditorHeight = 180
			} else {
				*v.EditorHeight = max(120, min(bounds.H**v.LegacyEditorPercent/100, 320))
			}
			*v.LegacyEditorPercent = 0
		}
		if bounds.H > 0 {
			*v.EditorHeight = max(120, min(*v.EditorHeight, bounds.H*0.70))
		}
	}
	return pane.Children(func() {
		v.Header()
		if v.Editing() {
			v.Form()
			return
		}
		if err := v.StoreError(); err != nil {
			ui.Text(c, "Cannot load saved connections: "+err.Error()).Padding(16).TextColor(theme.Danger)
			return
		}
		profile := v.Profile()
		if profile == "" {
			v.Empty()
			return
		}
		if !v.ProfileExists(profile) {
			ui.Text(c, "Connection removed. Choose another from the toolbar.").Padding(16)
			return
		}
		if *v.Compact {
			ui.Tabs(c.Key("db-regions"), v.Region, "Tables", "Results", "Details").Label("Database region")
			switch *v.Region {
			case TablesRegion:
				v.Objects()
			case DetailsRegion:
				v.Inspector()
			default:
				v.Center()
			}
			return
		}
		main := v.Center
		if v.ShowBrowser() {
			center := main
			main = func() { ui.SplitPercent(c, v.BrowserWidth, v.Objects, center).Grow(1) }
		}
		if v.ShowDetails() && v.HasSelectedRow() {
			ui.SplitPercent(c, v.InspectorWidth, main, v.Inspector).Grow(1)
		} else {
			main()
		}
	})
}
