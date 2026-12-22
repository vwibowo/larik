// Package provider adapts model APIs to the agent loop. Transcript items stay in each API's native JSON
// so the model can edit transcript.json and the API accepts the result unchanged.
package provider

import (
	"context"
	"encoding/json"
	"time"
)

// Item is one native transcript entry.
type Item = json.RawMessage

// Call is a tool call the model made.
type Call struct {
	ID        string
	Name      string
	Arguments string
}

// Usage is the token accounting of one request.
type Usage struct {
	Input, Cached, CacheWrite, Output int
	// CostUSD is the cost of the request when the provider itself reports it (a delegated agent that prices its own
	// calls); the harness then uses it instead of computing one from prices.
	CostUSD float64
	// Context is the prompt size of the last model call in the response, when it differs from Input: a delegated
	// agent makes several calls per turn and reports their sum as Input. 0 means Input is that size.
	Context int
	// CostIncomplete says some earlier work's cost was lost (an agent process killed before it reported), so the
	// session's accounted cost undercounts.
	CostIncomplete bool
}

// Request is everything one model call needs.
type Request struct {
	Instructions string
	Items        []Item
	Tools        []Tool
	SessionID    string // prompt-cache routing key
}

// Tool is a function tool spec; Parameters is a JSON schema.
type Tool struct {
	Name, Description string
	Parameters        map[string]any
}

// Response is the digested result of one model call.
type Response struct {
	Items      []Item // to append to the transcript
	Calls      []Call
	Reply      string
	Usage      Usage
	Incomplete bool   // cut off, e.g. by the output limit
	Refusal    string // non-empty when the model refused
}

// Provider speaks one API format.
type Provider interface {
	Send(ctx context.Context, req Request, onText func(string)) (*Response, error)
	User(text string) Item
	ToolResult(callID, text string) Item
	// Text is the visible text of an item for replaying history: role "user" or "assistant", or "" to skip
	// (tool plumbing, reasoning, harness meter lines).
	Text(item Item) (role, text string)
	// Shape classifies an item for compaction.
	Shape(item Item) Shape
}

// Image is a picture attached to a message.
type Image struct {
	Name, MIME string
	Data       []byte
}

// ImageUser is implemented by providers that can put images in a user message. The images are stored inline in
// the transcript item, in the API's own format, like everything else in it.
type ImageUser interface {
	UserImages(text string, imgs []Image) Item
}

// Kind classifies a transcript item for cutting and summarizing.
type Kind string

const (
	KindUser      Kind = "user"      // a message from the person or the framework
	KindAssistant Kind = "assistant" // model output: text, reasoning, tool calls
	KindResult    Kind = "result"    // a tool result
	KindOther     Kind = "other"
)

// Shape is what compaction needs to know about an item.
type Shape struct {
	Kind    Kind
	Calls   []string // ids of tool calls the item makes
	Results []string // ids of tool calls the item answers
	Opaque  bool     // reasoning only: nothing a summary can use
}

// SummaryPrefix starts the user message that stands in for compacted history.
const SummaryPrefix = "The conversation history before this point was compacted into the following summary:\n\n<summary>\n"

// harnessLine reports whether text is a framework note rather than something the person wrote.
func harnessLine(text string) bool { return len(text) >= 9 && text[:9] == "[harness]" }

// Error is an HTTP-level failure with the body the API returned.
type Error struct {
	Status     int
	Body       string
	RetryAfter time.Duration // parsed metadata, never raw headers
}

func (e *Error) Error() string { return "model API error " + itoa(e.Status) + ": " + e.Body }

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// Delegating is implemented by a provider that runs its own agent loop and tools (an ACP agent). The harness then
// sends it no tools, does not compact or edit its transcript, and waits for the undo checkpoint before each call.
type Delegating interface{ Delegating() bool }

// Observer lets a delegating provider report what its agent does, so the person sees it and decides.
type Observer struct {
	ToolEvent func(ToolEvent) // preferred correlated lifecycle; legacy callbacks remain supported
	ToolStart func(command, description string)
	ToolEnd   func(result string)
	// Ask is called for a permission request; true allows it. Nil means deny.
	Ask func(ctx context.Context, description string) bool
	// Notice is news for the person, such as a conversation the agent no longer has.
	Notice func(text string)
}

// Observable is implemented by providers that take an Observer.
type Observable interface{ SetObserver(Observer) }

// SessionBinder is implemented by providers that keep state per session; the agent calls it when it starts with a
// session and whenever it moves to another one.
type SessionBinder interface{ BindSession(dir string) }
