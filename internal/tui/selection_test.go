package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"

	"larik/internal/catalog"
	"larik/internal/config"
	"larik/internal/setup"
)

func selectionResult(m *model, provider, name string) *setup.Result {
	return &setup.Result{Provider: m.ag.Prov, Target: catalog.Target{
		ProviderID: provider, APIType: catwalk.TypeResponses,
		Model: catwalk.Model{ID: name, ContextWindow: 128000},
	}}
}

func TestModelSelectionPersistsAndKeepsOtherSettings(t *testing.T) {
	m, home := quickModel(t)
	seed := `{"provider":"openai","model":"old","api_base":"http://localhost:1234/v1","api_type":"responses","api_key_env":"LOCAL_KEY","auth":"none","context_window":4096,"vision":false,"reasoning_effort":"high","bash_timeout_s":300}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	m.configBase = saved(t, home).Clone()
	// A separate saved edit must still show a restart reminder after the switch.
	m.configBase.Set("reasoning_effort", "medium")
	m.opt.Build = func(string) (*setup.Result, error) { return selectionResult(m, "openai", "chosen"), nil }
	m.command("/model chosen")
	cfg, err := config.Load(home) // the same entry point as the next launch
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "openai" || cfg.Model != "chosen" || cfg.ContextWindow != nil {
		t.Fatalf("startup: %+v", cfg)
	}
	if cfg.APIBase != "http://localhost:1234/v1" || cfg.APIType != "responses" || cfg.APIKeyEnv != "LOCAL_KEY" || cfg.Auth != "none" || cfg.BashTimeoutS != 300 || cfg.Vision == nil || *cfg.Vision {
		t.Fatalf("lost unrelated settings: %+v", cfg)
	}
	if len(m.restartFields) != 1 || m.restartFields[0] != "reasoning_effort" {
		t.Fatalf("restart fields: %v", m.restartFields)
	}
}

func TestProviderSelectionPersistsAndClearsOldConnection(t *testing.T) {
	m, home := quickModel(t)
	seed := `{"provider":"openai","model":"old","api_base":"http://localhost:1234/v1","api_type":"responses","api_key_env":"OLD_KEY","context_window":4096,"bash_timeout_s":300}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	m.configBase = saved(t, home).Clone()
	m.opt.Providers = func() []Choice { return []Choice{{Spec: "claude-code"}} }
	m.opt.NewProvider = func(string) (*setup.Result, string, error) {
		r := selectionResult(m, "claude-code", "sonnet")
		r.Target.APIType = catwalk.Type("claude-code")
		return r, "", nil
	}
	m.command("/provider claude-code")
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "claude-code" || cfg.Model != "sonnet" || cfg.BashTimeoutS != 300 {
		t.Fatalf("startup: %+v", cfg)
	}
	doc := saved(t, home)
	for _, path := range []string{"api_base", "api_type", "api_key_env", "context_window"} {
		if _, ok := doc.Get(path); ok {
			t.Fatalf("stale %s: %v", path, doc)
		}
	}
	if m.configRestart {
		t.Fatalf("already applied: %v", m.restartFields)
	}
	if !strings.Contains(lastBlock(m).text, "Startup default saved") {
		t.Fatalf("feedback: %v", lastBlock(m))
	}
}

func TestFailedSelectionsDoNotPersist(t *testing.T) {
	for _, command := range []string{"/model broken", "/model incompatible", "/provider missing"} {
		t.Run(command, func(t *testing.T) {
			m, home := quickModel(t)
			m.opt.Build = func(spec string) (*setup.Result, error) {
				if spec == "broken" {
					return nil, errors.New("build failed")
				}
				r := selectionResult(m, "anthropic", "incompatible")
				r.Target.APIType = catwalk.TypeMessages
				return r, nil
			}
			m.opt.Providers = func() []Choice { return nil }
			m.opt.NewProvider = func(string) (*setup.Result, string, error) { return nil, "", errors.New("provider failed") }
			m.command(command)
			if _, err := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(err) {
				t.Fatalf("failed switch wrote config: %v", err)
			}
		})
	}
}

func TestSelectionSaveFailureKeepsRuntimeSwitch(t *testing.T) {
	for _, command := range []string{"/model chosen", "/provider openai"} {
		t.Run(command, func(t *testing.T) {
			m, home := quickModel(t)
			target := filepath.Join(t.TempDir(), "config.json")
			seed := []byte(`{"model":"old"}`)
			if err := os.WriteFile(target, seed, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(home, "config.json")); err != nil {
				t.Fatal(err)
			}
			m.opt.Build = func(string) (*setup.Result, error) { return selectionResult(m, "openai", "chosen"), nil }
			m.opt.Providers = func() []Choice { return nil }
			m.opt.NewProvider = func(string) (*setup.Result, string, error) { return selectionResult(m, "openai", "chosen"), "", nil }
			m.command(command)
			if m.opt.Title != "openai/chosen" {
				t.Fatalf("switch was lost: %s", m.opt.Title)
			}
			found := false
			for _, b := range m.blocks {
				if b.k == kError && strings.Contains(b.text, "session-only") {
					found = true
				}
			}
			if !found {
				t.Fatal("missing persistence failure warning")
			}
			b, err := os.ReadFile(target)
			if err != nil || string(b) != string(seed) {
				t.Fatalf("save failure changed original: %s %v", b, err)
			}
		})
	}
}

func TestDelegatedSelectionWithoutModelClearsPreviousModel(t *testing.T) {
	m, home := quickModel(t)
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"model":"old"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.saveSelection(selectionResult(m, "agy", ""), true); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved(t, home).Get("model"); ok {
		t.Fatal("kept the old model")
	}
}

func TestAcceptedModelSwitchUpdatesEmbeddingBeforeNextBuild(t *testing.T) {
	m, home := quickModel(t)
	active := selectionResult(m, "openai", "initial")
	var calls int
	m.opt.ModelChanged = func(r *setup.Result) { active = r; calls++ }
	m.opt.Build = func(spec string) (*setup.Result, error) {
		if spec == "first" {
			return selectionResult(m, "openrouter", "first"), nil
		}
		if spec == "incompatible" {
			r := selectionResult(m, "anthropic", spec)
			r.Target.APIType = catwalk.TypeMessages
			return r, nil
		}
		return selectionResult(m, active.Target.ProviderID, spec), nil
	}
	m.command("/model first")
	m.command("/model incompatible")
	m.command("/model second")
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || cfg.Provider != "openrouter" || cfg.Model != "second" {
		t.Fatalf("active provider lost: calls=%d config=%+v", calls, cfg)
	}
}
