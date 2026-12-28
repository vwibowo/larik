package config

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"

	"larik/internal/catalog"
	"larik/internal/mcp"
)

// CustomProvider is one entry of the "custom_providers" key: an endpoint the catalog does not know, usually an
// OpenAI-compatible gateway or local server, with the models it serves.
type CustomProvider struct {
	Name         string            `json:"name"`          // shown in menus; default the id
	APIType      string            `json:"api_type"`      // completions (default) | responses | messages
	APIBase      string            `json:"api_base"`      // required
	APIKeyEnv    string            `json:"api_key_env"`   // variable or saved key; empty sends no key
	Headers      map[string]string `json:"headers"`       // ${NAME} is replaced from the environment
	DefaultModel string            `json:"default_model"` // default the first model
	Models       []CustomModel     `json:"models"`
}

// CustomModel describes one model of a custom provider. Zero values mean unknown.
type CustomModel struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	ContextWindow   int64   `json:"context_window"`
	MaxOutputTokens int64   `json:"max_output_tokens"`
	Vision          bool    `json:"vision"`
	PriceIn         float64 `json:"price_in"`     // USD per million input tokens
	PriceCached     float64 `json:"price_cached"` // USD per million cached input tokens; default price_in
	PriceOut        float64 `json:"price_out"`    // USD per million output tokens
	// ReasoningEffort is sent for this model instead of the global reasoning_effort ("low", "medium", "high", or
	// what the server takes); "off" sends no reasoning setting, for servers that reject it.
	ReasoningEffort string `json:"reasoning_effort"`
}

// EffortOff is the per-model reasoning_effort that sends none.
const EffortOff = "off"

var providerID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// ValidateProviders checks the "custom_providers" key. Error messages name ids, never header values.
func ValidateProviders(ps map[string]CustomProvider) error {
	for id, p := range ps {
		if !providerID.MatchString(id) {
			return fmt.Errorf("custom_providers: %q: use lowercase letters, digits, '.', '_' or '-' (no '/')", id)
		}
		if catalog.Builtin(id) || id == "agy" || id == "claude-code" {
			return fmt.Errorf("custom_providers: %q is a built-in provider; choose another id", id)
		}
		switch p.APIType {
		case "", "completions", "responses", "messages":
		default:
			return fmt.Errorf("custom_providers.%s.api_type: use completions, responses or messages", id)
		}
		if p.APIBase == "" {
			return fmt.Errorf("custom_providers.%s.api_base: required", id)
		}
		if err := validURL(p.APIBase, true); err != nil {
			return fmt.Errorf("custom_providers.%s.api_base: %w", id, err)
		}
		if p.APIKeyEnv != "" && !ValidEnvName(p.APIKeyEnv) {
			return fmt.Errorf("custom_providers.%s.api_key_env: use a variable name such as MY_GATEWAY_KEY", id)
		}
		for k, v := range p.Headers {
			if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "\x00\r\n: ") || strings.ContainsAny(v, "\x00\r\n") {
				return fmt.Errorf("custom_providers.%s.headers: names must be nonempty tokens and values a single line", id)
			}
		}
		seen := map[string]bool{}
		for _, m := range p.Models {
			if strings.TrimSpace(m.ID) == "" || strings.ContainsAny(m.ID, "\x00\r\n") {
				return fmt.Errorf("custom_providers.%s.models: every model needs an id", id)
			}
			if seen[m.ID] {
				return fmt.Errorf("custom_providers.%s.models: %q is listed twice", id, m.ID)
			}
			seen[m.ID] = true
			if m.ContextWindow < 0 || m.MaxOutputTokens < 0 {
				return fmt.Errorf("custom_providers.%s.models.%s: token counts cannot be negative", id, m.ID)
			}
			if e := m.ReasoningEffort; len(e) > 32 || strings.ContainsAny(e, "\x00\r\n\t \"") {
				return fmt.Errorf("custom_providers.%s.models.%s.reasoning_effort: use a short word such as low, high or off", id, m.ID)
			}
			for _, x := range []float64{m.PriceIn, m.PriceCached, m.PriceOut} {
				if x < 0 || math.IsNaN(x) || math.IsInf(x, 0) {
					return fmt.Errorf("custom_providers.%s.models.%s: prices must be nonnegative USD per million tokens", id, m.ID)
				}
			}
		}
		if p.DefaultModel != "" && len(p.Models) > 0 && !seen[p.DefaultModel] {
			return fmt.Errorf("custom_providers.%s.default_model: %q is not in models", id, p.DefaultModel)
		}
	}
	return nil
}

// CatalogProviders turns the "custom_providers" key into catalog entries, header ${NAME} references expanded.
func (c Config) CatalogProviders() []catwalk.Provider {
	ids := make([]string, 0, len(c.Providers))
	for id := range c.Providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []catwalk.Provider
	for _, id := range ids {
		p := c.Providers[id]
		cp := catwalk.Provider{ID: catwalk.InferenceProvider(id), Name: p.Name, Type: catwalk.Type(p.APIType),
			APIEndpoint: p.APIBase, DefaultLargeModelID: p.DefaultModel}
		if cp.Name == "" {
			cp.Name = id
		}
		if cp.Type == "" {
			cp.Type = catwalk.TypeCompletions
		}
		if p.APIKeyEnv != "" {
			cp.APIKey = "$" + p.APIKeyEnv
		}
		if len(p.Headers) > 0 {
			cp.DefaultHeaders = map[string]string{}
			for k, v := range p.Headers {
				cp.DefaultHeaders[k] = mcp.Expand(v)
			}
		}
		for _, m := range p.Models {
			cm := catwalk.Model{ID: m.ID, Name: m.Name, ContextWindow: m.ContextWindow, DefaultMaxTokens: m.MaxOutputTokens,
				Capabilities: catwalk.Capabilities{Vision: m.Vision},
				Pricing:      catwalk.Pricing{Input: m.PriceIn, CacheHit: m.PriceCached, Output: m.PriceOut},
				Reasoning:    catwalk.Reasoning{DefaultEffortLevel: m.ReasoningEffort}}
			if cm.Name == "" {
				cm.Name = m.ID
			}
			cp.Models = append(cp.Models, cm)
		}
		if cp.DefaultLargeModelID == "" && len(cp.Models) > 0 {
			cp.DefaultLargeModelID = cp.Models[0].ID
		}
		out = append(out, cp)
	}
	return out
}
