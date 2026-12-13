// Package pane defines the built-in Desktop pane catalog.
package pane

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/ui"
)

// Plugin describes a pane kind exposed by the Desktop host.
type Plugin struct {
	Kind, Name, Detail, Glyph, Shortcut string
	Default                             bool
	Key                                 ui.Key
	Actions                             []string
	ControlLane                         ControlLane
	Settings                            SettingsSection
}

// SettingsSection is the plugin-owned navigation entry for Desktop Settings.
type SettingsSection struct {
	Order    int
	Group    string
	Keywords string
}

// Instance is the lifecycle owned by a concrete pane plugin. The host keeps
// only this handle while the plugin owns its mutable runtime state.
type Instance interface {
	Kind() string
	Save() json.RawMessage
	Close()
}

// ControlLane tells the host where an action must run. Browser page calls
// need the page thread; file and database reads can block the UI thread.
type ControlLane string

const (
	ControlUI     ControlLane = "ui"
	ControlPage   ControlLane = "page"
	ControlWorker ControlLane = "worker"
)

// Registry keeps pane plugins in their explicit registration order.
type Registry struct {
	plugins []Plugin
	byKind  map[string]Plugin
}

func NewRegistry(plugins ...Plugin) (*Registry, error) {
	r := &Registry{byKind: make(map[string]Plugin, len(plugins))}
	defaults := 0
	for _, p := range plugins {
		if p.Kind == "" || p.Name == "" {
			return nil, fmt.Errorf("pane plugin needs a kind and name")
		}
		if _, exists := r.byKind[p.Kind]; exists {
			return nil, fmt.Errorf("duplicate pane kind %q", p.Kind)
		}
		if p.ControlLane == "" {
			p.ControlLane = ControlUI
		}
		if p.ControlLane != ControlUI && p.ControlLane != ControlPage && p.ControlLane != ControlWorker {
			return nil, fmt.Errorf("pane %q has invalid control lane %q", p.Kind, p.ControlLane)
		}
		seenActions := map[string]bool{}
		for _, action := range p.Actions {
			if action == "" || seenActions[action] {
				return nil, fmt.Errorf("pane %q has invalid action %q", p.Kind, action)
			}
			seenActions[action] = true
		}
		if p.Default {
			defaults++
		}
		p.Actions = append([]string(nil), p.Actions...)
		r.plugins = append(r.plugins, p)
		r.byKind[p.Kind] = p
	}
	if defaults != 1 {
		return nil, fmt.Errorf("pane registry needs exactly one default plugin, got %d", defaults)
	}
	return r, nil
}

func (r *Registry) All() []Plugin {
	out := append([]Plugin(nil), r.plugins...)
	for i := range out {
		out[i].Actions = append([]string(nil), out[i].Actions...)
	}
	return out
}
func (r *Registry) Get(kind string) (Plugin, bool) {
	p, ok := r.byKind[kind]
	p.Actions = append([]string(nil), p.Actions...)
	return p, ok
}

func (r *Registry) Supports(kind, action string) bool {
	p, ok := r.byKind[kind]
	if !ok {
		return false
	}
	for _, candidate := range p.Actions {
		if candidate == action {
			return true
		}
	}
	return false
}

func (r *Registry) KnownAction(action string) bool {
	for _, p := range r.plugins {
		for _, candidate := range p.Actions {
			if candidate == action {
				return true
			}
		}
	}
	return false
}
