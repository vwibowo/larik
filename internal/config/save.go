package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func decode(b []byte) (Config, error) {
	cfg := Default()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config.json: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return cfg, errors.New("config.json: expected a single JSON object")
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil || doc == nil {
		return cfg, errors.New("config.json: expected an object")
	}
	cfg.Sandbox.Mode = canonicalString("sandbox.mode", cfg.Sandbox.Mode)
	cfg.Claude.Permission = canonicalString("claude.permission", cfg.Claude.Permission)
	if err := ValidateMode(cfg.Mode); err != nil {
		return cfg, err
	}
	cfg.explicit = map[string]bool{}
	for p := range doc {
		cfg.explicit[p] = true
	}
	return cfg, nil
}

// Snapshot includes original bytes to detect even formatting-only external edits.
type Snapshot struct {
	Document Document
	Bytes    []byte
	Exists   bool
}

func Read(home string) (Snapshot, error) {
	s := Snapshot{Document: Document{}}
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Bytes, s.Exists = b, true
	if _, err := decode(b); err != nil {
		return s, err
	}
	if err := DecodeDocument(b, &s.Document); err != nil {
		return s, err
	}
	return s, nil
}

var ErrConflict = errors.New("config.json changed elsewhere; reload before saving (your draft has been kept)")

// Save serializes cooperating writers, checks the exact baseline, and atomically
// replaces a private file. Errors never modify the active runtime configuration.
func Save(home string, baseline Snapshot, draft Document) (Snapshot, error) {
	if err := Validate(draft, home); err != nil {
		return baseline, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return baseline, err
	}
	lock, err := os.OpenFile(filepath.Join(home, "config.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return baseline, err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return baseline, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	path := filepath.Join(home, "config.json")
	if st, e := os.Lstat(path); e == nil && st.Mode()&os.ModeSymlink != 0 {
		return baseline, errors.New("config.json is a symlink; edit its target explicitly instead of replacing it")
	}
	current, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return baseline, err
	}
	if exists != baseline.Exists || !bytes.Equal(current, baseline.Bytes) {
		return baseline, ErrConflict
	}
	b, err := json.MarshalIndent(draft, "", "  ")
	if err != nil {
		return baseline, err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(home, ".config-*.tmp")
	if err != nil {
		return baseline, err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(b)
	}
	if err == nil {
		err = tmp.Sync()
	}
	ce := tmp.Close()
	if err == nil {
		err = ce
	}
	if err != nil {
		return baseline, err
	}
	// Recheck for noncooperating editors before rename, too.
	latest, e := os.ReadFile(path)
	if (e == nil) != exists || (e != nil && !errors.Is(e, os.ErrNotExist)) || !bytes.Equal(latest, current) {
		return baseline, ErrConflict
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return baseline, err
	}
	return Snapshot{Document: draft.Clone(), Bytes: b, Exists: true}, nil
}
