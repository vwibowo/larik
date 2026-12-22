package provider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACPRebindStartsFreshChatAndKeepsSelectedModel(t *testing.T) {
	oldDir, newDir := t.TempDir(), t.TempDir()
	p := newACP(t, oldDir)
	if _, err := p.Send(context.Background(), Request{Items: []Item{p.User("old question")}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.UseModel(context.Background(), "m2"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(oldDir, acpSessionName))
	if err != nil {
		t.Fatal(err)
	}
	p.BindSession(newDir)
	if p.sid != "" {
		t.Fatal("old remote conversation survived rebinding")
	}
	r, err := p.Send(context.Background(), Request{Items: []Item{p.User("fresh question")}}, nil)
	if err != nil || r.Reply != "[fresh question]" || p.current != "m2" {
		t.Fatalf("fresh send/model: %+v %v current=%s", r, err, p.current)
	}
	after, err := os.ReadFile(filepath.Join(oldDir, acpSessionName))
	if err != nil || string(after) != string(before) {
		t.Fatal("old remote session identity overwritten")
	}
	if _, err := os.Stat(filepath.Join(newDir, acpSessionName)); err != nil {
		t.Fatal("new remote session identity not saved")
	}
}
func TestClaudeRebindStartsFreshChatAndKeepsSelectedModel(t *testing.T) {
	oldDir, newDir := t.TempDir(), t.TempDir()
	p := newClaude(t, oldDir)
	if _, err := p.Send(context.Background(), Request{Items: []Item{p.User("old question")}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.UseModel(context.Background(), "opus"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(oldDir, "claude_session.json"))
	if err != nil {
		t.Fatal(err)
	}
	p.BindSession(newDir)
	if p.sid != "" || p.client != nil {
		t.Fatal("old Claude conversation/process survived rebinding")
	}
	r, err := p.Send(context.Background(), Request{Items: []Item{p.User("fresh question")}}, nil)
	if err != nil || !strings.Contains(r.Reply, "[fresh question|") || !strings.Contains(r.Reply, "resume=|") || !strings.Contains(r.Reply, "model=opus") || strings.Contains(r.Reply, "old question") {
		t.Fatalf("fresh send/model: %+v %v", r, err)
	}
	after, err := os.ReadFile(filepath.Join(oldDir, "claude_session.json"))
	if err != nil || string(after) != string(before) {
		t.Fatal("old Claude session identity overwritten")
	}
}
