package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik-rook/internal/agent"
	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

type sessionProbe struct {
	bound    string
	requests []provider.Request
}

func (p *sessionProbe) BindSession(dir string) { p.bound = dir }
func (*sessionProbe) User(text string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": "user", "text": text})
	return b
}
func (p *sessionProbe) ToolResult(_, text string) provider.Item { return p.User(text) }
func (*sessionProbe) Text(provider.Item) (string, string)       { return "", "" }
func (*sessionProbe) Shape(provider.Item) provider.Shape {
	return provider.Shape{Kind: provider.KindUser}
}
func (p *sessionProbe) Send(_ context.Context, r provider.Request, _ func(string)) (*provider.Response, error) {
	p.requests = append(p.requests, r)
	return &provider.Response{Reply: "fresh answer"}, nil
}

func freshTestAgent(t *testing.T) (string, *agent.Agent, *sessionProbe) {
	t.Helper()
	home, work := t.TempDir(), t.TempDir()
	dir, err := session.NewDir(home)
	if err != nil {
		t.Fatal(err)
	}
	s, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Lock(); err != nil {
		t.Fatal(err)
	}
	p := &sessionProbe{bound: dir}
	s.Info = session.Info{Workdir: work, APIType: "responses", Provider: "provider", Model: "selected-model", Title: "old chat", ContextSum: "old context hash"}
	s.Items = []provider.Item{p.User("old conversation")}
	s.Meta.Turn, s.Meta.CostUSD = 5, 4
	if err = s.Save(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Workdir = work
	cfg.Model = "launch-model"
	cfg.Mode = "build"
	a := agent.New(cfg, p, s, "old system prompt")
	t.Cleanup(func() { s.Unlock(); a.Sess.Unlock() })
	return home, a, p
}
func TestFreshSessionPersistsAndKeepsProviderSettings(t *testing.T) {
	home, a, p := freshTestAgent(t)
	old := a.Sess
	oldConfig := a.Cfg
	before, err := os.ReadFile(filepath.Join(old.Dir, "transcript.json"))
	if err != nil {
		t.Fatal(err)
	}
	a.Note("old pending note")
	a.Steer("old queued message")
	snap, err := freshSession(home, a, func(dir string) string { return "system prompt for " + dir }, func() string { return "approved fresh context" })
	if err != nil {
		t.Fatal(err)
	}
	next := a.Sess
	if next == old || next.Meta.SessionID == old.Meta.SessionID || len(next.Items) != 0 || next.Meta.Turn != 0 || next.Meta.CostUSD != 0 {
		t.Fatal("new session did not reset context/meter")
	}
	if a.Prov != p || a.Cfg.Model != oldConfig.Model || a.Cfg.Mode != oldConfig.Mode || next.Info.Model != "selected-model" || next.Info.Provider != "provider" || next.Info.Title != "" || next.Info.ContextSum != "" {
		t.Fatal("settings lost or old identity/context reused")
	}
	if a.Snap != snap || !strings.Contains(a.Prompt, next.Dir) || a.FirstContext != "approved fresh context" || p.bound != next.Dir {
		t.Fatal("session paths/provider context not rebound")
	}
	persisted, err := session.Open(next.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Meta.SessionID != next.Meta.SessionID || persisted.Info.Model != next.Info.Model {
		t.Fatal("fresh identity not persisted")
	}
	if err = persisted.Lock(); !errors.Is(err, session.ErrInUse) {
		persisted.Unlock()
		t.Fatalf("new session not locked: %v", err)
	}
	released, err := session.Open(old.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = released.Lock(); err != nil {
		t.Fatalf("old lock not released: %v", err)
	}
	released.Unlock()
	after, err := os.ReadFile(filepath.Join(old.Dir, "transcript.json"))
	if err != nil || string(before) != string(after) {
		t.Fatal("old transcript changed")
	}
	if list := sameFolder(home, a.Cfg.Workdir, next.Dir); len(list) != 1 || list[0].Dir != old.Dir {
		t.Fatal("old chat not resumable")
	}
	a.Snap = nil // test request contents without running workspace snapshot commands
	if _, err = a.Submit(context.Background(), "new question"); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(p.requests[0].Items)
	if strings.Contains(string(request), "old conversation") || strings.Contains(string(request), "old pending") || strings.Contains(string(request), "old queued") || !strings.Contains(string(request), "approved fresh context") || !strings.Contains(string(request), "new question") {
		t.Fatalf("new request retained old context: %s", request)
	}
}
func TestFreshSessionFailureKeepsOldSessionLocked(t *testing.T) {
	_, a, p := freshTestAgent(t)
	old := a.Sess
	badHome := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(badHome, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := freshSession(badHome, a, func(string) string { return "new" }, func() string { return "new context" }); err == nil {
		t.Fatal("expected failure")
	}
	if a.Sess != old || p.bound != old.Dir || a.Prompt != "old system prompt" {
		t.Fatal("failed clear switched session")
	}
	probe, err := session.Open(old.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = probe.Lock(); !errors.Is(err, session.ErrInUse) {
		probe.Unlock()
		t.Fatal("failed clear released current lock")
	}
}

func TestFreshSessionKeepsPlanModeAndRuntimeOverrides(t *testing.T) {
	home, a, p := freshTestAgent(t)
	window, limit := 8192, 3.0
	a.Cfg.Mode = "plan"
	a.Cfg.ContextWindow = &window
	a.Cfg.MaxCostUSD = &limit
	a.Cfg.ReasoningEffort = "low"
	a.Vision = true
	prices := &agent.Prices{In: 2, Out: 8}
	a.Prices = prices
	if _, err := freshSession(home, a, func(string) string { return "new system" }, func() string { return "trusted context" }); err != nil {
		t.Fatal(err)
	}
	if a.Cfg.Mode != "plan" || a.Cfg.ContextWindow != &window || a.Cfg.MaxCostUSD != &limit || a.Cfg.ReasoningEffort != "low" || !a.Vision || a.Prices != prices || a.Prov != p {
		t.Fatal("clear reset runtime authority/model settings")
	}
}
