package database

import (
	"encoding/json"
	"strings"
)

func (d *State) Save() json.RawMessage {
	b, _ := json.Marshal(d.Snapshot())
	return b
}

// Saved contains Database pane preferences and its SQL draft, never credentials.
type Saved struct {
	Version         int     `json:"version,omitempty"`
	Profile         string  `json:"profile,omitempty"`
	Schema          string  `json:"schema,omitempty"`
	Table           string  `json:"table,omitempty"`
	SQL             string  `json:"sql,omitempty"`
	BrowserWidth    float32 `json:"browser_width,omitempty"`
	InspectorWidth  float32 `json:"inspector_width,omitempty"`
	EditorHeight    float32 `json:"editor_height,omitempty"`
	EditorCollapsed bool    `json:"editor_collapsed,omitempty"`
	ActiveResult    int     `json:"active_result,omitempty"`
	PageSize        int     `json:"page_size,omitempty"`
	ShowBrowser     bool    `json:"show_browser"`
	ShowDetails     bool    `json:"show_details"`
}

func (d *State) Snapshot() *Saved {
	s := &Saved{
		Version: 2, Profile: d.Profile, Schema: d.Schema, Table: d.Table,
		BrowserWidth: d.BrowserWidth, InspectorWidth: d.InspectorWidth,
		EditorHeight: d.EditorHeight, EditorCollapsed: d.EditorCollapsed, ActiveResult: d.ActiveResult,
		PageSize: d.PageSize, ShowBrowser: d.ShowBrowser, ShowDetails: d.ShowDetails,
	}
	if d.SQL != nil && d.SQL.Buffer != nil {
		s.SQL = d.SQL.Buffer.String()
	}
	return s
}

// Restore applies the pane-local portion of a saved layout after the editor exists.
func (d *State) Restore(saved *Saved) {
	if saved == nil {
		return
	}
	d.Profile, d.Schema, d.Table = saved.Profile, saved.Schema, saved.Table
	d.SQL.Buffer.Set(saved.SQL)
	d.EditorCollapsed = saved.ActiveResult != QueryResult &&
		(strings.TrimSpace(saved.SQL) == "" || saved.Version >= 2 && saved.EditorCollapsed)
	if saved.Version == 0 {
		return
	}
	if saved.BrowserWidth > 0 {
		d.BrowserWidth = saved.BrowserWidth
	}
	if saved.InspectorWidth > 0 {
		d.InspectorWidth = saved.InspectorWidth
	}
	if saved.EditorHeight > 0 {
		d.EditorHeight = saved.EditorHeight
	}
	if saved.ActiveResult >= DataResult && saved.ActiveResult <= QueryResult {
		d.ActiveResult = saved.ActiveResult
		if d.ActiveResult == QueryResult {
			d.EditorCollapsed = false
		}
	}
	switch saved.PageSize {
	case 25, 50, 100, 250, 500:
		d.PageSize = saved.PageSize
	}
	d.ShowBrowser, d.ShowDetails = saved.ShowBrowser, saved.ShowDetails
}
