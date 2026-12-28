package config

import (
	"fmt"

	"larik/internal/trace"
)

// Performance controls apply between tasks. Zero disables optional deadlines;
// snapshot cleanup always has a finite budget (zero uses its 30-second default).
func init() {
	Fields = append(Fields,
		Field{Path: "request_timeout_s", Section: "Performance & diagnostics", Label: "Model request deadline (seconds)", Help: "Direct model APIs only, per attempt. 0 disables. Reasoning and tool events still count toward elapsed time. Does not limit a delegated agent's internal loop.", Example: "600", Kind: "deadline", Effect: NextTask},
		Field{Path: "stream_idle_timeout_s", Section: "Performance & diagnostics", Label: "Model stream idle limit (seconds)", Help: "Direct APIs only. 0 disables. Network bytes, heartbeats and non-text events reset activity; not just visible text.", Example: "120", Kind: "deadline", Effect: NextTask},
		Field{Path: "connection_max_retries", Section: "Performance & diagnostics", Label: "Connection retries", Help: "Retries after connection/stream failures before any response text. 0 disables. Delegated prompts and partial responses are never automatically replayed.", Example: "4", Kind: "nonnegative", Effect: NextTask},
		Field{Path: "retry_timeout_s", Section: "Performance & diagnostics", Label: "Retry elapsed budget (seconds)", Help: "Starts on the first retryable failure; includes retry delays and subsequent attempts. 0 disables the elapsed budget, but retry counts still apply.", Example: "120", Kind: "deadline", Effect: NextTask},
		Field{Path: "task_timeout_s", Section: "Performance & diagnostics", Label: "Whole task deadline (seconds)", Help: "0 permits long tasks. Applies to model calls, tools and delegated turns, including permission waits. Bounded undo finalization may continue after cancellation.", Example: "1800", Kind: "deadline", Effect: NextTask},
		Field{Path: "snapshot_timeout_s", Section: "Performance & diagnostics", Label: "Undo lifecycle budget (seconds)", Help: "Aggregate budget for each checkpoint/finalization, including Git and lock waits. 0 uses 30 seconds. Failure leaves undo unavailable, never a falsely completed record.", Example: "30", Kind: "default-int", Effect: NextTask},
		Field{Path: "debug_timings", Section: "Performance & diagnostics", Label: "Record task timings", Help: "On writes the last task's bounded, content-free timings.json and shows a summary. Includes overlapping spans, not a sum of wall times. No prompts, commands, keys or reasoning are logged.", Kind: "bool", Effect: NextTask},
		Field{Path: "debug_trace.level", Section: "Performance & diagnostics", Label: "Session trace", Help: "Writes trace.jsonl in the session for `larik trace`, which shows it in your browser. Metadata records sizes, ids, outcomes and timings only. Full also records prompts, commands, outputs and replies (known keys and secret-looking variables are redacted). Not sent anywhere.", Kind: "choice", Choices: options("off:Off|meta:Metadata only|full:Full content"), Effect: NextTask},
		Field{Path: "debug_trace.max_mb", Section: "Performance & diagnostics", Label: "Trace size limit (MB)", Help: "At this size trace.jsonl is renamed trace.1.jsonl (one earlier part kept) and a new one starts. 0 uses 64.", Example: "64", Kind: "default-int", Effect: NextTask},
	)
}

// ValidatePerformance is also used at startup: direct JSON edits must not turn
// a negative/overflowing duration into an accidentally disabled deadline.
func ValidatePerformance(c Config) error {
	for _, item := range []struct {
		name  string
		value int
	}{{"request_timeout_s", c.RequestTimeoutS}, {"stream_idle_timeout_s", c.StreamIdleTimeoutS}, {"retry_timeout_s", c.RetryTimeoutS}, {"task_timeout_s", c.TaskTimeoutS}, {"snapshot_timeout_s", c.SnapshotTimeoutS}} {
		if item.value < 0 || item.value > 604800 {
			return fmt.Errorf("%s must be 0–604800 seconds", item.name)
		}
	}
	if !trace.ValidLevel(c.Trace.Level) {
		return fmt.Errorf("debug_trace.level must be off, meta or full")
	}
	if c.Trace.MaxMB < 0 || c.Trace.MaxMB > 4096 {
		return fmt.Errorf("debug_trace.max_mb must be between 0 and 4096")
	}
	if c.ConnectionMaxRetries < 0 || c.ConnectionMaxRetries > 1000 {
		return fmt.Errorf("connection_max_retries must be between 0 and 1000")
	}
	return nil
}
