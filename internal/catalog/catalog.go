// Package catalog resolves a provider/model pair to an endpoint, API type, prices and context window,
// from catwalk's embedded data (offline: nothing is fetched).
package catalog

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"
	"charm.land/catwalk/v3/pkg/embedded"
)

// Target is everything needed to talk to one model.
type Target struct {
	ProviderID, ProviderName string
	APIType                  catwalk.Type
	BaseURL                  string
	KeyEnv                   string
	Headers                  map[string]string
	Model                    catwalk.Model
}

// Prices are USD per million tokens.
func (t Target) Prices() (in, cached, out float64) {
	p := t.Model.Pricing
	cached = p.CacheHit
	if cached == 0 {
		cached = p.Input
	}
	return p.Input, cached, p.Output
}

// Known default endpoints for providers whose catwalk endpoint is an unset $VAR.
var defaultBase = map[string]string{"openai": "https://api.openai.com/v1", "anthropic": "https://api.anthropic.com"}

// Providers lists catalog providers by id. Only the three API types we can speak are included.
func Providers() []catwalk.Provider {
	var out []catwalk.Provider
	for _, p := range embedded.GetAll() {
		if supported(p.Type) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func supported(t catwalk.Type) bool {
	return t == catwalk.TypeResponses || t == catwalk.TypeCompletions || t == catwalk.TypeMessages
}

// Resolve finds provider and model. A model's own Type overrides the provider's.
func Resolve(providerID, modelID string) (Target, error) {
	for _, p := range Providers() {
		if string(p.ID) != providerID {
			continue
		}
		t := Target{ProviderID: providerID, ProviderName: p.Name, APIType: p.Type, Headers: p.DefaultHeaders,
			KeyEnv: strings.TrimPrefix(p.APIKey, "$"), BaseURL: expand(p.APIEndpoint)}
		if t.BaseURL == "" {
			t.BaseURL = defaultBase[providerID]
		}
		for _, m := range p.Models {
			if m.ID == modelID {
				if m.Type != "" && supported(m.Type) {
					t.APIType = m.Type
				}
				t.Model = m
				return t, nil
			}
		}
		// An unlisted model still works; prices and window are then unknown.
		t.Model = catwalk.Model{ID: modelID, Name: modelID}
		return t, nil
	}
	return Target{}, fmt.Errorf("unknown provider %q (see `larik-rook models`)", providerID)
}

// expand resolves a "$VAR" reference; anything else is returned as is.
func expand(s string) string {
	if strings.HasPrefix(s, "$") {
		return os.Getenv(strings.TrimPrefix(s, "$"))
	}
	return s
}
