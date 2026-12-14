package agent

import (
	"encoding/json"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/session"
	"os"
	"strings"
	"testing"
)

func TestEditableContextRoundTripPreservesLiveTailAndHistory(t *testing.T) {
	a, _, _ := setup(t, permission.ModeYolo)
	a.appendMessage(llm.UserText("original request"), nil)
	a.appendMessage(assistant(llm.TextBlock("old details")), nil)
	emit := func(Event) {}
	a.syncEditableContext(emit)
	var file editableContext
	b, e := os.ReadFile(a.ContextPath())
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &file); e != nil {
		t.Fatal(e)
	}
	file.Messages = []llm.Message{llm.UserText("model summary")}
	b, _ = json.Marshal(file)
	os.WriteFile(a.ContextPath(), b, 0600)
	a.appendMessage(llm.UserText("new steering"), nil)
	a.syncEditableContext(emit)
	st, e := session.Load(a.SessionPath())
	if e != nil {
		t.Fatal(e)
	}
	if len(st.All) != 3 {
		t.Fatalf("history rewritten: %d", len(st.All))
	}
	if len(st.Messages) != 2 || st.Messages[0].Text() != "model summary" || st.Messages[1].Text() != "new steering" {
		t.Fatalf("active context: %+v", st.Messages)
	}
	before := a.messages
	os.WriteFile(a.ContextPath(), []byte(`{"revision":0,"messages":[]}`), 0600)
	var notice string
	a.syncEditableContext(func(e Event) { notice += e.Text })
	if !strings.Contains(notice, "rejected") || len(a.messages) != len(before) {
		t.Fatal("stale edit accepted")
	}
	fork, branch, e := session.Fork(t.TempDir(), a.SessionPath(), -1)
	if e != nil {
		t.Fatal(e)
	}
	defer fork.Close()
	if len(branch.Messages) != 2 || branch.Messages[0].Text() != "model summary" {
		t.Fatal("fork lost active context")
	}
}
