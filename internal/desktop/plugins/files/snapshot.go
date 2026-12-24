package files

import (
	"encoding/json"
	"os"
	"path/filepath"
)

func (f *State) Save() json.RawMessage {
	b, _ := json.Marshal(f.Snapshot())
	return b
}

// Saved contains Files navigation preferences, never file contents.
type Saved struct {
	Root        string `json:"root,omitempty"`
	Selected    string `json:"selected,omitempty"`
	Query       string `json:"query,omitempty"`
	ShowHidden  bool   `json:"show_hidden,omitempty"`
	ShowIgnored bool   `json:"show_ignored,omitempty"`
	Wrap        bool   `json:"wrap,omitempty"`
	// MarkdownSource shows Markdown files as text rather than rendered.
	MarkdownSource bool    `json:"markdown_source,omitempty"`
	TreeWidth      float32 `json:"tree_width,omitempty"`
}

func (f *State) Snapshot() *Saved {
	return &Saved{Root: f.Root, Selected: f.Selected, Query: f.Query, ShowHidden: f.ShowHidden,
		ShowIgnored: f.ShowIgnored, Wrap: f.Wrap, MarkdownSource: f.MarkdownSource, TreeWidth: f.TreeW}
}

type Defaults struct {
	ShowHidden, ShowIgnored, Wrap bool
}

// NewRestoredState applies Files-owned defaults and validates a saved root.
func NewRestoredState(dir string, saved *Saved, defaults Defaults) *State {
	root := dir
	if saved != nil && saved.Root != "" {
		root = saved.Root
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		root = dir
	}
	f := NewState(filepath.Clean(root))
	f.ShowHidden, f.ShowIgnored, f.Wrap = defaults.ShowHidden, defaults.ShowIgnored, defaults.Wrap
	if saved != nil {
		f.Query, f.ShowHidden, f.ShowIgnored, f.Wrap = saved.Query, saved.ShowHidden, saved.ShowIgnored, saved.Wrap
		f.MarkdownSource = saved.MarkdownSource
		if saved.TreeWidth >= 120 && saved.TreeWidth <= 800 {
			f.TreeW = saved.TreeWidth
		}
	}
	return f
}
