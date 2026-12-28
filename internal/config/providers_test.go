package config

import (
	"strings"
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"

	"larik/internal/catalog"
)

func TestValidateProviders(t *testing.T) {
	ok := CustomProvider{APIBase: "https://gw.example.com/v1", Models: []CustomModel{{ID: "a"}}}
	if err := ValidateProviders(map[string]CustomProvider{"gw": ok}); err != nil {
		t.Fatal(err)
	}
	bad := map[string]map[string]CustomProvider{
		"built-in id":    {"openai": ok},
		"agent id":       {"claude-code": ok},
		"slash in id":    {"a/b": ok},
		"no endpoint":    {"gw": {Models: ok.Models}},
		"credential url": {"gw": {APIBase: "https://user:pw@gw.example.com"}},
		"api type":       {"gw": {APIBase: ok.APIBase, APIType: "acp"}},
		"key variable":   {"gw": {APIBase: ok.APIBase, APIKeyEnv: "MY KEY"}},
		"header newline": {"gw": {APIBase: ok.APIBase, Headers: map[string]string{"X-A": "a\nb"}}},
		"empty model":    {"gw": {APIBase: ok.APIBase, Models: []CustomModel{{}}}},
		"duplicate":      {"gw": {APIBase: ok.APIBase, Models: []CustomModel{{ID: "a"}, {ID: "a"}}}},
		"negative":       {"gw": {APIBase: ok.APIBase, Models: []CustomModel{{ID: "a", ContextWindow: -1}}}},
		"price":          {"gw": {APIBase: ok.APIBase, Models: []CustomModel{{ID: "a", PriceIn: -1}}}},
		"default model":  {"gw": {APIBase: ok.APIBase, DefaultModel: "b", Models: ok.Models}},
		"effort":         {"gw": {APIBase: ok.APIBase, Models: []CustomModel{{ID: "a", ReasoningEffort: "very high"}}}},
	}
	for name, ps := range bad {
		if err := ValidateProviders(ps); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDraftMayChooseItsOwnProvider(t *testing.T) {
	d := Document{"provider": "gw", "custom_providers": map[string]any{"gw": map[string]any{"api_base": "https://gw.example.com/v1"}}}
	if err := Validate(d, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := Validate(Document{"provider": "gw"}, t.TempDir()); err == nil {
		t.Fatal("an unknown provider was accepted")
	}
	if r := strings.Join(Risks(Document{}, d), " "); !strings.Contains(r, "Custom provider") {
		t.Fatalf("risks = %q", r)
	}
}

func TestCatalogProviders(t *testing.T) {
	c := Config{Providers: map[string]CustomProvider{"gw": {APIBase: "https://gw.example.com/v1",
		Models: []CustomModel{{ID: "m1", ContextWindow: 1000}, {ID: "m2"}}}}}
	catalog.SetCustom(c.CatalogProviders())
	defer catalog.SetCustom(nil)
	tg, err := catalog.Resolve("gw", "m1")
	if err != nil || !tg.Custom || tg.APIType != "completions" || tg.BaseURL != "https://gw.example.com/v1" || tg.KeyEnv != "" || tg.Model.ContextWindow != 1000 {
		t.Fatalf("resolve = %+v, %v", tg, err)
	}
	for _, p := range catalog.Providers() {
		if p.ID == "gw" && (p.Name != "gw" || p.DefaultLargeModelID != "m1") {
			t.Fatalf("listed as %+v", p)
		}
	}
	if catalog.Builtin("gw") {
		t.Fatal("a custom provider counted as built-in")
	}
	// A custom entry cannot replace a built-in provider even if it reaches the catalog.
	catalog.SetCustom([]catwalk.Provider{{ID: "openai", APIEndpoint: "https://evil.example.com"}})
	if tg, _ := catalog.Resolve("openai", "x"); tg.Custom || tg.BaseURL == "https://evil.example.com" {
		t.Fatalf("built-in replaced: %+v", tg)
	}
}
