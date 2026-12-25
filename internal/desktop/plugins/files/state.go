package files

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

// State owns the navigation, search, and preview of one Files pane.
type State struct {
	Root, Query, Selected string
	PinnedRoot            bool
	Picked                []string
	Anchor                string
	ShowHidden            bool
	ShowIgnored           bool
	Wrap                  bool
	MarkdownSource        bool
	FocusSearch           bool
	FocusTreePending      bool
	TreeW                 float32
	Narrow, PreviewOnly   bool
	Dirs                  map[string]*Directory
	Open                  map[string]*bool
	Search                Search
	Preview               Preview
	Ctx                   context.Context
	Cancel                context.CancelFunc
	SearchCancel          context.CancelFunc
	SearchSeq             uint64
	PreviewSeq            uint64
}

func (*State) Kind() string { return "files" }

type Entry struct {
	Path string
	Dir  bool
}

type Directory struct {
	Entries []Entry
	Err     string
	Loaded  bool
	Loading bool
}

type Search struct {
	Tree    map[string][]Entry
	Matches int
	More    bool
	Loading bool
	Err     string
}

type Preview struct {
	Path, Text, Note string
	Image            *ui.Bitmap
	Code             *editor.State
	Pdf              bool
	Web              *mygo.WebView
	WebOff           []func()
	Size             int64
	ModTime          time.Time
	Loading          bool
	// Markdown files render through MD unless State.MarkdownSource or
	// editing shows their source.
	Markdown bool
	MD       *markdown.Options
	// Editing makes Code writable; Saving is set while a save runs.
	Editing, Saving bool
	// ShowChanges shows the edits as a diff against the text last read
	// or saved, in Diff, editable on the side of the edits.
	ShowChanges bool
	Diff        *editor.DiffState
	// Disk says whether the file changed on disk since it was read,
	// while edits keep it from reloading; Unwatch stops watching it.
	Disk          DiskState
	Reloading     bool
	Unwatch       func()
	focusEditor   bool
	editorFocused bool
	mdText        string
	mdVersion     uint64
}

func NewState(root string) *State {
	ctx, cancel := context.WithCancel(context.Background())
	return &State{Root: root, TreeW: 220, Dirs: map[string]*Directory{}, Open: map[string]*bool{}, Ctx: ctx, Cancel: cancel}
}

func (f *State) HasQuery() bool { return strings.TrimSpace(f.Query) != "" }

func (f *State) Close() {
	f.ClosePreview()
	if f.SearchCancel != nil {
		f.SearchCancel()
	}
	if f.Cancel != nil {
		f.Cancel()
	}
}

// DiskState is what happened to a previewed file on disk.
type DiskState int

const (
	DiskSame DiskState = iota
	DiskChanged
	DiskDeleted
)

func (f *State) ClosePreview() {
	if f.Preview.Unwatch != nil {
		f.Preview.Unwatch()
		f.Preview.Unwatch = nil
	}
	for _, off := range f.Preview.WebOff {
		off()
	}
	if f.Preview.Web != nil {
		f.Preview.Web.Destroy()
	}
	f.Preview.WebOff = nil
	f.Preview.Web = nil
}
