package browser

import (
	"encoding/json"

	"github.com/egoist/mygo"
)

// Current is embedded so the active tab's address, page, and find state are
// directly available to the Desktop view.
type Current = Tab

type State struct {
	*Current
	Tabs     []*Tab
	Selected int
	Closed   []SavedTab
}

type Tab struct {
	View           *mygo.WebView
	ControlRefs    bool
	URL            string
	Address        string
	Title          string
	Find           string
	FindOpen       bool
	FindFocus      bool
	FindResult     mygo.FindResult
	AddrFocus      bool
	AddrActive     bool
	Zoom           float64
	DownloadFolder string
	ErrorText      string
	DownloadText   string
	DownloadPath   string
	// Trace is the folder of a Trace tab (see SavedTab.Trace).
	Trace string
}

func (*State) Kind() string { return "browser" }

// PrepareView keeps the active tab and native keyboard handoff in Browser
// state. The host uses the returned flag when placing the system webview.
func (b *State) PrepareView(wantFocus bool) bool {
	if b.Current == nil {
		b.Current = &Tab{}
		b.Tabs = []*Tab{b.Current}
	}
	if wantFocus && (b.URL == "" || b.View == nil) {
		b.AddrFocus = true
	}
	return b.AddrFocus || b.FindOpen && b.FindFocus
}

func (b *State) Save() json.RawMessage {
	raw, _ := json.Marshal(b.Snapshot())
	return raw
}

func (b *State) Close() {
	for _, tab := range b.Tabs {
		if tab.View != nil {
			tab.View.Destroy()
			tab.View = nil
		}
	}
}

func (b *State) SelectTab(i int) {
	if i < 0 || i >= len(b.Tabs) {
		return
	}
	if b.Current != nil && b.Current != b.Tabs[i] {
		b.Current.AddrActive = false
		b.Current.FindFocus = false
		b.Current.ControlRefs = false
	}
	b.Selected, b.Current = i, b.Tabs[i]
}

func (b *State) Snapshot() *Saved {
	s := &Saved{Selected: b.Selected}
	for _, tab := range b.Tabs {
		s.Tabs = append(s.Tabs, tab.Snapshot())
	}
	if len(s.Tabs) > 0 {
		active := s.Tabs[min(s.Selected, len(s.Tabs)-1)]
		s.URL, s.State, s.Zoom, s.DownloadFolder = active.URL, active.State, active.Zoom, active.DownloadFolder
	}
	return s
}

func (tab *Tab) Snapshot() SavedTab {
	s := SavedTab{URL: tab.URL, Zoom: tab.Zoom, DownloadFolder: tab.DownloadFolder}
	if tab.Trace != "" {
		s.URL, s.Trace = "", tab.Trace // the address dies with the inspector; the history too
		return s
	}
	if tab.View != nil {
		if u := tab.View.Page().URL(); u != "" {
			s.URL = u
		}
		if state, err := tab.View.Page().SessionState(); err == nil {
			s.State = state
		}
	}
	return s
}

func (b *State) FindPage(next, backward bool) {
	if b.View == nil || b.Find == "" {
		b.FindResult = mygo.FindResult{}
		return
	}
	if r, err := b.View.Page().FindInPage(b.Find, mygo.FindOptions{FindNext: next, Backward: backward}); err == nil {
		b.FindResult = r
	}
}

func (b *State) CloseFind() {
	b.FindOpen = false
	if b.View != nil {
		b.View.Page().StopFindInPage()
		b.View.Focus()
	}
}
