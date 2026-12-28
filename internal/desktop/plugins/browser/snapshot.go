package browser

// Saved is the Browser plugin's persisted pane state. It may include page form
// text, so the Desktop host stores it only in the user's private app data.
type Saved struct {
	Tabs           []SavedTab `json:"tabs,omitempty"`
	Selected       int        `json:"selected,omitempty"`
	URL            string     `json:"url,omitempty"`
	State          []byte     `json:"state,omitempty"`
	Zoom           float64    `json:"zoom,omitempty"`
	DownloadFolder string     `json:"downloadFolder,omitempty"`
}

type SavedTab struct {
	URL            string  `json:"url,omitempty"`
	State          []byte  `json:"state,omitempty"`
	Zoom           float64 `json:"zoom,omitempty"`
	DownloadFolder string  `json:"downloadFolder,omitempty"`
	// Trace marks a Trace tab: the session trace inspector for this folder. Its address is not kept, as the
	// inspector's port and token change each time it starts.
	Trace string `json:"trace,omitempty"`
}
