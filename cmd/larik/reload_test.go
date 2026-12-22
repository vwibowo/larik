package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

func TestReloadArgsKeepTheSessionAndNeverWidenAuthority(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "20261222-100000-abcdef")
	s, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Info.Provider, s.Info.Model = "claude-code", "sonnet"

	// No conversation yet: nothing to resume, so start fresh on the same provider and model.
	if got, want := reloadArgs(s, "build"), []string{"--provider", "claude-code", "--model", "sonnet"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v want %v", got, want)
	}
	// A conversation: resume it by id; the session keeps its own provider and model.
	s.Items = []provider.Item{provider.Item(`{"role":"user"}`)}
	if got, want := reloadArgs(s, "build"), []string{"-r", "20261222-100000-abcdef"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v want %v", got, want)
	}
	// Plan mode survives the restart: it must not come back as Build.
	if got, want := reloadArgs(s, "plan"), []string{"-r", "20261222-100000-abcdef", "-mode", "plan"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%v want %v", got, want)
	}
}
