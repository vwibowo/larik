package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"larik-rook/internal/subagents"
)

func fixtureWorkspace(t *testing.T, names ...string) (string, *subagents.Workspace) {
	t.Helper()
	root := t.TempDir()
	for _, name := range names {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := subagents.NewWorkspace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return root, w
}
func TestDiscoverFilters(t *testing.T) {
	_, w := fixtureWorkspace(t, "pkg/session.go", "pkg/session.txt", "pkg/ordinary.go", "generated/session.go", ".env/session.go", ".git/session.go")
	o := discoveryDefaults()
	o.Exclude = []string{"generated"}
	got := discover(context.Background(), w, o)
	if !got.Complete || !reflect.DeepEqual(got.Paths, []string{"pkg/session.go"}) {
		t.Fatalf("got %+v", got)
	}
	o.Scope = "pkg"
	o.Extension = ".txt"
	got = discover(context.Background(), w, o)
	if !got.Complete || !reflect.DeepEqual(got.Paths, []string{"pkg/session.txt"}) {
		t.Fatalf("got %+v", got)
	}
	o.Name = "absent"
	got = discover(context.Background(), w, o)
	if !got.Complete || len(got.Paths) != 0 {
		t.Fatalf("got %+v", got)
	}
}
func TestDiscoverLimits(t *testing.T) {
	_, w := fixtureWorkspace(t, "a/session.go", "b/session.go")
	for _, tc := range []struct {
		name, reason string
		change       func(*discoveryOptions)
	}{
		{"matches", "match_limit", func(o *discoveryOptions) { o.MaxMatches = 1 }},
		{"listings", "listing_limit", func(o *discoveryOptions) { o.MaxListings = 1 }},
		{"depth", "depth_limit", func(o *discoveryOptions) { o.MaxDepth = 0 }},
		{"output", "output_limit", func(o *discoveryOptions) { o.MaxBytes = 128 }},
		{"invalid", "invalid_limits", func(o *discoveryOptions) { o.MaxMatches = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := discoveryDefaults()
			tc.change(&o)
			got := discover(context.Background(), w, o)
			if got.Complete || got.StopReason != tc.reason {
				t.Fatalf("got %+v", got)
			}
		})
	}
}
func TestDiscoverCancellationAndInvalidScope(t *testing.T) {
	_, w := fixtureWorkspace(t, "session.go")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := discover(ctx, w, discoveryDefaults())
	if got.Complete || got.StopReason != "cancelled" {
		t.Fatalf("got %+v", got)
	}
	for _, scope := range []string{"../", "/", ".env", "does-not-exist"} {
		o := discoveryDefaults()
		o.Scope = scope
		got = discover(context.Background(), w, o)
		if got.Complete || got.StopReason != "listing_error" {
			t.Fatalf("scope %q: %+v", scope, got)
		}
	}
}
func TestDiscoverUnderlyingTruncation(t *testing.T) {
	var names []string
	for i := 0; i < 205; i++ {
		names = append(names, fmt.Sprintf("session%03d.go", i))
	}
	_, w := fixtureWorkspace(t, names...)
	got := discover(context.Background(), w, discoveryDefaults())
	if got.Complete || got.StopReason != "underlying_listing_limit" {
		t.Fatalf("got %+v", got)
	}
}
func TestDiscoverSkipsLinksAndProtectedNames(t *testing.T) {
	root, w := fixtureWorkspace(t, "pkg/session.go", ".env-secret", "credentials.json")
	if err := os.Symlink(filepath.Join(root, "pkg"), filepath.Join(root, "session-link")); err != nil {
		t.Fatal(err)
	}
	o := discoveryDefaults()
	o.Name = ""
	o.Extension = ""
	got := discover(context.Background(), w, o)
	if !got.Complete || !reflect.DeepEqual(got.Paths, []string{"pkg/session.go"}) {
		t.Fatalf("got %+v", got)
	}
}

// The line-oriented list_files transport cannot faithfully represent arbitrary
// filenames. The prototype must not be promoted without a structured listing API.
func TestDiscoverOrdinarySpaces(t *testing.T) {
	_, w := fixtureWorkspace(t, "some dir/session file.go")
	got := discover(context.Background(), w, discoveryDefaults())
	if !got.Complete || strings.Join(got.Paths, "") != "some dir/session file.go" {
		t.Fatalf("got %+v", got)
	}
}

func TestDiscoverPartialResultBounds(t *testing.T) {
	_, w := fixtureWorkspace(t, "a/session.go", "b/session.go")
	o := discoveryDefaults()
	o.MaxMatches = 1
	got := discover(context.Background(), w, o)
	if got.Complete || len(got.Paths) != 1 || got.Listings > o.MaxListings {
		t.Fatalf("invalid partial result: %+v", got)
	}
	o = discoveryDefaults()
	o.MaxBytes = 128
	got = discover(context.Background(), w, o)
	data, err := json.Marshal(got)
	if err != nil || len(data) > o.MaxBytes || got.Complete {
		t.Fatalf("bytes=%d, err=%v, result=%+v", len(data), err, got)
	}
	o = discoveryDefaults()
	o.MaxListings = 1
	got = discover(context.Background(), w, o)
	if got.Complete || got.Listings != 1 {
		t.Fatalf("listing bound failed: %+v", got)
	}
}
