package agent

import (
	"context"
	"larik/internal/llm"
	"larik/internal/memory"
	"larik/internal/permission"
	"larik/internal/tools"
	"path/filepath"
	"testing"
)

func TestUserMemoryWritesNeedHumanApproval(t *testing.T) {
	dir := t.TempDir()
	store := memory.New(filepath.Join(dir, "project"), filepath.Join(dir, "user"))
	p := &fakeProvider{script: []llm.Message{assistant(toolUse("mem", "memory", `{"action":"save","scope":"user","name":"x","content":"secret"}`)), assistant(llm.TextBlock("done"))}}
	a := New(Options{Provider: p, Model: "m", Cwd: dir, Tools: tools.NewRegistry(memory.Tool{S: store}), Perms: permission.NewChecker(permission.ModeBuild, permission.Rules{}, dir)})
	events := drain(a.Run(context.Background(), "save note"), PermissionReply{})
	if len(permissionEvents(events)) != 1 {
		t.Fatal("missing human approval")
	}
	if _, ok := store.Get("x", memory.ScopeUser); ok {
		t.Fatal("denied memory write ran")
	}
}
