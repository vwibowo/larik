package config

import (
	"encoding/json"
	"strings"
)

// NextTaskConfig overlays only idle-safe fields. Connection and security settings
// must stay pinned until restart, even when a later /model rebuilds a provider.
func NextTaskConfig(current Config, saved Document) (Config, error) {
	desired, e := saved.Config()
	if e != nil {
		return current, e
	}
	b, e := json.Marshal(desired)
	if e != nil {
		return current, e
	}
	source := Document{}
	if e = DecodeDocument(b, &source); e != nil {
		return current, e
	}
	b, e = json.Marshal(current)
	if e != nil {
		return current, e
	}
	target := Document{}
	if e = DecodeDocument(b, &target); e != nil {
		return current, e
	}
	for _, f := range Fields {
		if f.Effect == NextTask {
			v, _ := source.Get(f.Path)
			target.Set(f.Path, v)
		}
	}
	next, err := target.Config()
	next.explicit = current.WithoutOverrides().explicit
	roots := map[string]bool{}
	for _, f := range Fields {
		if f.Effect == NextTask {
			roots[strings.Split(f.Path, ".")[0]] = true
		}
	}
	for root := range roots {
		if _, ok := saved[root]; ok {
			next.explicit[root] = true
		} else {
			delete(next.explicit, root)
		}
	}
	return next, err
}

// NeedsRestart compares explicit saved defaults, never catalog-resolved values.
func NeedsRestart(atLaunch, saved Document) bool {
	for _, p := range Changed(atLaunch, saved) {
		if f, ok := Find(p); ok && f.Effect == Restart {
			return true
		}
	}
	return false
}
