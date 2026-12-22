package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCanonicalReplyPreservesArrayOrder(t *testing.T) {
	a, err := canonicalReply(`["b","a"]`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalReply(`["a","b"]`)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("sorting contract must not be erased during validation")
	}
}
func TestCanonicalReplyJSONFormatting(t *testing.T) {
	a, err := canonicalReply("```json\n{\"value\":37,\"path\":\"p.go\"}\n```")
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalReply(`{"path":"p.go","value":37}`)
	if err != nil || a != b {
		t.Fatalf("a=%q b=%q err=%v", a, b, err)
	}
	if _, err = canonicalReply("not JSON"); err == nil {
		t.Fatal("accepted non-JSON reply")
	}
}

func TestConfidenceScheduleBalancedAndReproducible(t *testing.T) {
	a := liveSchedule(6, 6, true, 20261222)
	b := liveSchedule(6, 6, true, 20261222)
	if !reflect.DeepEqual(a, b) || len(a) != 36 {
		t.Fatal("non-reproducible or incomplete schedule")
	}
	seen := map[[2]int]bool{}
	first := make([]int, 6)
	for _, p := range a {
		k := [2]int{p.task, p.rep}
		if seen[k] {
			t.Fatal("duplicate pair")
		}
		seen[k] = true
		first[p.task] += p.firstArm
	}
	for i, n := range first {
		if n != 3 {
			t.Fatalf("task %d: %d B-first pairs", i, n)
		}
	}
	if reflect.DeepEqual(a, liveSchedule(6, 6, false, 20261222)) {
		t.Fatal("expected shuffled pair order")
	}
}
func TestLiveFingerprintDetectsContentAndPathChanges(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file.go")
	if err := os.WriteFile(file, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := liveFingerprint(root)
	if err != nil {
		t.Fatal(err)
	}
	same, err := liveFingerprint(root)
	if err != nil || same != a {
		t.Fatal("unstable fingerprint")
	}
	if err := os.WriteFile(file, []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := liveFingerprint(root)
	if err != nil || b == a {
		t.Fatal("missed content mutation")
	}
	if err := os.Rename(file, filepath.Join(root, "renamed.go")); err != nil {
		t.Fatal(err)
	}
	c, err := liveFingerprint(root)
	if err != nil || c == b {
		t.Fatal("missed path mutation")
	}
}
