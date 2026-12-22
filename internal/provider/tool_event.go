package provider

import "time"

// ToolEvent is display-only lifecycle metadata. State is running, completed,
// failed, interrupted, or finished (outcome unknown). IDs correlate overlapping
// calls; descriptions and results must not be interpreted as execution status.
type ToolEvent struct {
	ID, ParentID               string
	Name, Command, Description string
	State, Result              string
	At                         time.Time
}
