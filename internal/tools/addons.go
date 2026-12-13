package tools

import (
	"fmt"
	"slices"
	"strings"
)

const (
	AddonRawOutput = "raw_output"
	AddonLSP       = "lsp"
	AddonMCP       = "mcp"
	AddonNotebook  = "notebook"
	AddonMemory    = "memory"
	AddonSubagents = "subagents"
	AddonWeb       = "web"
	AddonSkills    = "skills"
)

// Addons are the optional tool groups selected for a session. A nil selection
// on a resume or fork inherits the source session's recorded groups.
type Addons []string

func (a Addons) Has(name string) bool { return slices.Contains(a, name) }

func ParseAddons(names Addons) (Addons, error) {
	if names == nil {
		return nil, nil
	}
	out := make(Addons, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		switch name {
		case AddonRawOutput, AddonLSP, AddonMCP, AddonNotebook, AddonMemory, AddonSubagents, AddonWeb, AddonSkills:
		default:
			return nil, fmt.Errorf("unknown tool add-on %q", name)
		}
		if !out.Has(name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}

func ParseAddonList(value string) (Addons, error) {
	if value = strings.TrimSpace(value); value == "" || value == "none" {
		return Addons{}, nil
	}
	return ParseAddons(strings.Split(value, ","))
}

func (a Addons) CheckResume(requested Addons) error {
	if requested != nil && !slices.Equal(a, requested) {
		return fmt.Errorf("session tool add-ons are fixed on resume; fork the session to select different tools")
	}
	return nil
}
