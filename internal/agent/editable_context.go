package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"larik/internal/llm"
)

type editableContext struct {
	Revision uint64        `json:"revision"`
	Messages []llm.Message `json:"messages"`
}
type contextSnapshot struct {
	revision uint64
	count    int
	data     []byte
	messages []llm.Message
}

func (a *Agent) ContextPath() string {
	if a.opts.Session == nil {
		return ""
	}
	return a.opts.Session.FilePath() + ".context.json"
}

// syncEditableContext runs only between complete model/tool exchanges. The
// prefix written before the last request can change, but its live tail cannot.
func (a *Agent) syncEditableContext(emit func(Event)) {
	path := a.ContextPath()
	if path == "" {
		return
	}
	a.mu.Lock()
	snapshot := a.editable
	current := append([]llm.Message(nil), a.messages...)
	a.mu.Unlock()
	if snapshot.data != nil {
		data, err := readContext(path)
		if err == nil && !bytes.Equal(data, snapshot.data) {
			var candidate editableContext
			err = json.Unmarshal(data, &candidate)
			if err == nil && candidate.Revision != snapshot.revision {
				err = fmt.Errorf("stale revision")
			}
			if err == nil {
				err = validateContext(candidate.Messages, snapshot.messages)
			}
			if err == nil && snapshot.count > len(current) {
				err = fmt.Errorf("context changed since export")
			}
			if err == nil {
				previous := append([]llm.Message(nil), current...)
				current = append(candidate.Messages, current[snapshot.count:]...)
				a.mu.Lock()
				a.pendingContext = previous
				a.mu.Unlock()
				if a.opts.Session != nil {
					err = a.opts.Session.AppendContext(current)
				}
				if err != nil {
					current = previous
					a.mu.Lock()
					a.pendingContext = nil
					a.mu.Unlock()
				}
				if err == nil {
					a.mu.Lock()
					a.messages = current
					a.lastContext = 0
					a.env.ForgetShown()
					a.mu.Unlock()
				}
			}
			if err != nil {
				emit(Event{Kind: EvNotice, Text: "context edit rejected: " + err.Error()})
			} else {
				emit(Event{Kind: EvNotice, Text: "loaded edited active context"})
			}
		} else if err != nil {
			emit(Event{Kind: EvNotice, Text: "could not read active context: " + err.Error()})
		}
	}
	next := editableContext{Revision: snapshot.revision + 1, Messages: current}
	data, err := json.MarshalIndent(next, "", "  ")
	if err == nil {
		err = writeContext(path, data)
	}
	if err != nil {
		emit(Event{Kind: EvNotice, Text: "could not export active context: " + err.Error()})
		return
	}
	a.mu.Lock()
	a.editable = contextSnapshot{revision: next.Revision, count: len(current), data: data, messages: current}
	a.mu.Unlock()
}
func writeContext(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".context-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}
func validateContext(messages, original []llm.Message) error {
	var protected []llm.Block
	for _, m := range original {
		for _, b := range m.Blocks {
			if b.Signature != "" || len(b.Raw) > 0 {
				protected = append(protected, b)
			}
		}
	}
	pending := map[string]bool{}
	var order []string
	seen := map[string]bool{}
	for _, m := range messages {
		if m.Role != llm.RoleUser && m.Role != llm.RoleAssistant {
			return fmt.Errorf("only user and assistant messages are editable")
		}
		for _, b := range m.Blocks {
			if b.Signature != "" || len(b.Raw) > 0 {
				found := false
				for _, p := range protected {
					if reflect.DeepEqual(b, p) {
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("provider-owned block was changed")
				}
			}
			switch b.Type {
			case llm.BlockToolUse:
				if m.Role != llm.RoleAssistant || b.ID == "" || seen[b.ID] || !json.Valid(b.Input) {
					return fmt.Errorf("invalid or duplicate tool call")
				}
				seen[b.ID] = true
				pending[b.ID] = true
				order = append(order, b.ID)
			case llm.BlockToolResult:
				if m.Role != llm.RoleUser || !pending[b.ID] || len(order) == 0 || order[0] != b.ID {
					return fmt.Errorf("orphan tool result")
				}
				delete(pending, b.ID)
				order = order[1:]
			case llm.BlockText, llm.BlockThinking, llm.BlockOpaque, llm.BlockImage, llm.BlockDocument:
			default:
				return fmt.Errorf("unknown block type %q", b.Type)
			}
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("tool calls must retain their results")
	}
	return nil
}

// Restore only transcript-schema failures, never auth, budget, effort or network
// failures. No tool has run for a rejected request.
func (a *Agent) restoreRejectedContext(err error, emit func(Event)) bool {
	var api *llm.APIError
	if !errors.As(err, &api) || (api.Status != 400 && api.Status != 422) {
		return false
	}
	text := api.Error()
	if !strings.Contains(text, "messages") && !strings.Contains(text, "tool") && !strings.Contains(text, "input") && !strings.Contains(text, "signature") {
		return false
	}
	a.mu.Lock()
	previous := a.pendingContext
	if previous == nil {
		a.mu.Unlock()
		return false
	}
	a.messages = previous
	a.pendingContext = nil
	a.editable = contextSnapshot{}
	a.lastContext = 0
	a.mu.Unlock()
	if a.opts.Session != nil {
		a.saveFailed(a.opts.Session.AppendContext(previous))
	}
	emit(Event{Kind: EvNotice, Text: "provider rejected edited context; restored the previous context"})
	return true
}

func readContext(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	const limit = 64 << 20
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e == nil && len(b) > limit {
		return nil, fmt.Errorf("active context exceeds 64 MiB")
	}
	return b, e
}
