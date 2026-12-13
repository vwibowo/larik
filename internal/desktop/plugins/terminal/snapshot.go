package terminal

// Saved contains terminal presentation state. The session ID remains in the
// host's layout because the host owns session attachment and termination.
type Saved struct {
	FontSize float32 `json:"fontSize,omitempty"`
	Cols     int     `json:"cols,omitempty"`
	Rows     int     `json:"rows,omitempty"`
}
