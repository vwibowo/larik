package catalog

import (
	"testing"

	"charm.land/catwalk/v3/pkg/catwalk"
)

func TestResolve(t *testing.T) {
	ps := Providers()
	if len(ps) == 0 {
		t.Fatal("no providers")
	}
	oa, err := Resolve("openai", ps[0].DefaultLargeModelID)
	if err == nil && ps[0].ID == "openai" && oa.BaseURL == "" {
		t.Fatal("openai needs a default base URL")
	}
	a, err := Resolve("anthropic", "claude-fable-5-2")
	if err != nil || a.APIType != catwalk.TypeMessages || a.BaseURL != "https://api.anthropic.com" ||
		a.KeyEnv != "ANTHROPIC_API_KEY" || a.Model.ContextWindow == 0 {
		t.Fatalf("%+v %v", a, err)
	}
	in, cached, out := a.Prices()
	if in <= 0 || out <= 0 || cached <= 0 {
		t.Fatal(in, cached, out)
	}
	if _, err := Resolve("nope", "x"); err == nil {
		t.Fatal("expected error")
	}
}
