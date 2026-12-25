package tui

import (
	"fmt"

	"larik/internal/config"
	"larik/internal/setup"
)

// persistSelection saves only an explicit, successful switch, never a launch flag,
// resume, or catalog fallback. Embeddings without a config editor remain session-only.
func (m *model) persistSelection(r *setup.Result, newProvider bool) {
	if m.opt.Config == nil {
		return
	}
	if err := m.saveSelection(r, newProvider); err != nil {
		m.add(kError, fmt.Sprintf("Switched to %s, but could not save the startup default: %v. This selection is session-only.", m.opt.Title, err))
		return
	}
	m.add(kInfo, "Startup default saved: "+m.opt.Title)
}

func (m *model) saveSelection(r *setup.Result, newProvider bool) error {
	snap, home, err := m.savedDocument()
	if err != nil {
		return err
	}
	doc := snap.Document.Clone()
	doc.Set("provider", r.Target.ProviderID)
	if r.Target.Model.ID == "" {
		doc.Remove("model") // delegated agents may choose their own model
	} else {
		doc.Set("model", r.Target.Model.ID)
	}
	applied := []string{"provider", "model", "context_window"}
	doc.Remove("context_window") // the switch uses the new model's capacity
	if newProvider {
		// /provider builds without the previous provider's connection overrides.
		for _, path := range []string{"api_type", "api_base", "api_key_env"} {
			doc.Remove(path)
			applied = append(applied, path)
		}
	}
	if _, err := config.Save(home, snap, doc); err != nil {
		return err
	}
	// These changes already took effect. Preserve restart reminders for other edits.
	if m.configBase == nil {
		m.configBase = config.Document{}
	}
	for _, path := range applied {
		if value, ok := doc.Get(path); ok {
			m.configBase.Set(path, value)
		} else {
			m.configBase.Remove(path)
		}
	}
	m.updateConfigRestart(doc)
	return nil
}
