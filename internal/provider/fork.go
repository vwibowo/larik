package provider

import (
	"bytes"
	"encoding/json"
	"errors"
)

// ForkReadOnly uses the actual running adapter, including its selected model,
// endpoint, credentials and SDK transport protections. It never rebuilds from
// possibly stale saved provider settings or starts an external delegated agent.
func ForkReadOnly(p Provider, outputCap int) (Provider, error) {
	if outputCap < 1 || outputCap > 8192 {
		return nil, errors.New("invalid worker output-token cap")
	}
	cloneExtra := func(extra map[string]any) (map[string]any, error) {
		// Only known inference-only options are accepted. In particular a custom
		// tools/messages/MCP field must not override a worker's restricted tool list.
		allowed := map[string]bool{"temperature": true, "top_p": true, "top_k": true, "seed": true, "thinking": true, "reasoning": true, "service_tier": true}
		for key := range extra {
			if !allowed[key] {
				return nil, errors.New("read-only subagents cannot use request_extra fields other than temperature, top_p, top_k, seed, thinking, reasoning or service_tier")
			}
		}
		if extra == nil {
			return nil, nil
		}
		b, e := json.Marshal(extra)
		if e != nil {
			return nil, errors.New("invalid worker inference options")
		}
		var result map[string]any
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		e = dec.Decode(&result)
		return result, e
	}
	capTokens := func(existing *int) *int {
		n := outputCap
		if existing != nil && *existing > 0 {
			n = min(n, *existing)
		}
		return &n
	}
	switch p := p.(type) {
	case *Responses:
		c := *p
		extra, e := cloneExtra(p.Extra)
		if e != nil {
			return nil, e
		}
		c.Extra = extra
		c.MaxOutputTokens = capTokens(p.MaxOutputTokens)
		return &c, nil
	case *Completions:
		c := *p
		extra, e := cloneExtra(p.Extra)
		if e != nil {
			return nil, e
		}
		c.Extra = extra
		c.MaxOutputTokens = capTokens(p.MaxOutputTokens)
		return &c, nil
	case *Anthropic:
		c := *p
		extra, e := cloneExtra(p.Extra)
		if e != nil {
			return nil, e
		}
		c.Extra = extra
		c.MaxTokens = outputCap
		if p.MaxTokens > 0 {
			c.MaxTokens = min(c.MaxTokens, p.MaxTokens)
		}
		return &c, nil
	default:
		return nil, errors.New("read-only subagents require a native Responses, Completions or Messages provider; delegated agents are not supported")
	}
}
