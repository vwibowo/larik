package database

import (
	"larik/internal/desktop/pane"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// View owns the Larik database layout inside a Larik Desktop pane.
type DatabaseView struct {
	Rev                                                             *pane.Rev
	ID                                                              string
	Narrow, Compact                                                 *bool
	LegacyEditorPercent, EditorHeight, BrowserWidth, InspectorWidth *float32
	Region                                                          *int
	Editing, ShowBrowser, ShowDetails                               func() bool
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

func View(theme *ui.Theme, v DatabaseView) ui.Element {
	rev := v.Rev
	el := ui.Column().Key(v.ID+"-database").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Focusable()
	size := el.Size()
	ui.Watch(size.Get, func(b, _ ui.Size) {
		if b.Width <= 0 {
			return
		}
		*v.Narrow, *v.Compact = b.Width < 600, b.Width < 980
		if *v.LegacyEditorPercent > 0 && b.Height > 0 {
			if *v.LegacyEditorPercent == 34 {
				*v.EditorHeight = 180
			} else {
				*v.EditorHeight = max(120, min(b.Height**v.LegacyEditorPercent/100, 320))
			}
			*v.LegacyEditorPercent = 0
		}
		if b.Height > 0 {
			*v.EditorHeight = max(120, min(*v.EditorHeight, b.Height*0.70))
		}
		rev.Bump()
	})
	region := pane.Ptr(rev, v.Region)
	browserWidth := pane.Ptr(rev, v.BrowserWidth)
	inspectorWidth := pane.Ptr(rev, v.InspectorWidth)
	// The layout, made anew as what it shows changes. The details column
	// follows ShowDetails alone, not the row chosen, so that choosing the
	// first row leaves the grid as it is.
	type layout struct {
		editing, compact, browser, details, exists bool
		storeErr, profile                          string
		region                                     int
	}
	return el.Children(func() {
		v.Header()
		ui.DynamicOn(pane.Live(rev, func() layout {
			l := layout{editing: v.Editing(), profile: v.Profile()}
			if err := v.StoreError(); err != nil {
				l.storeErr = err.Error()
			}
			if l.editing || l.storeErr != "" || l.profile == "" {
				return l
			}
			l.exists = v.ProfileExists(l.profile)
			l.compact = *v.Compact
			if l.compact {
				l.region = *v.Region
			} else {
				l.browser, l.details = v.ShowBrowser(), v.ShowDetails()
			}
			return l
		}), func(l layout) {
			switch {
			case l.editing:
				v.Form()
				return
			case l.storeErr != "":
				ui.Text("Cannot load saved connections: "+l.storeErr).Style(s.Padding(16), s.TextColor(theme.Danger))
				return
			case l.profile == "":
				v.Empty()
				return
			case !l.exists:
				ui.Text("Connection removed. Choose another from the toolbar.").Style(s.Padding(16))
				return
			}
			if l.compact {
				ui.Tabs(region, "Tables", "Results", "Details").Key("db-regions").Label("Database region")
				switch l.region {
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
			if l.browser {
				center := main
				main = func() { ui.SplitPercent(browserWidth, v.Objects, center).Style(s.Grow(1)) }
			}
			if l.details {
				ui.SplitPercent(inspectorWidth, main, v.Inspector).Style(s.Grow(1))
			} else {
				main()
			}
		})
	})
}
