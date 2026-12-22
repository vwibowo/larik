// Package status names what a program in a terminal is doing, in the terms
// of the OSC 7501 program status protocol: idle, working, done, blocked or
// error. Larik Desktop reads these reports from the programs in its panes.
package status

// State is what the program is doing.
type State string

const (
	Idle    State = "idle"    // waiting for the user, nothing new to see
	Working State = "working" // a turn or background task is running
	Done    State = "done"    // the last turn finished
	Blocked State = "blocked" // waiting on the user; Kind says for what
	Error   State = "error"   // the last turn failed
)

// Kind is what a blocked program is waiting for.
type Kind string

const (
	Permission Kind = "permission" // approve a tool call or a plan
	Question   Kind = "question"   // answer the model's question
	Auth       Kind = "auth"       // sign in again
)

// Live reports whether the state only means something while its process
// runs. Working and blocked from a process that has exited read as idle.
func (s State) Live() bool { return s == Working || s == Blocked }
