package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik-rook/internal/agentsmd"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHeaderFormats(t *testing.T) {
	home, wd := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "skills", "plain", "SKILL.md"), "---\nname: plain\ndescription: \"Does a thing\"\n---\nbody")
	write(t, filepath.Join(home, "skills", "folded", "SKILL.md"), "---\ndescription: >\n  line one\n  line two\n---\nbody")
	write(t, filepath.Join(home, "skills", "bare", "SKILL.md"), "# Bare skill\n\nmore")
	write(t, filepath.Join(home, "skills", "Bad Name", "SKILL.md"), "---\ndescription: x\n---")
	write(t, filepath.Join(home, "skills", "nofile", "other.txt"), "x")
	got := map[string]string{}
	for _, s := range Load(home, wd).Skills {
		got[s.Name] = s.Description
	}
	want := map[string]string{"plain": "Does a thing", "folded": "line one line two", "bare": "Bare skill"}
	if len(got) != 3 {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q want %q", k, got[k], v)
		}
	}
}

func TestProjectSkillsNeedTrust(t *testing.T) {
	home, wd := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "skills", "mine", "SKILL.md"), "---\ndescription: mine\n---")
	write(t, filepath.Join(ProjectDir(wd), "theirs", "SKILL.md"), "---\ndescription: theirs\n---")
	r := Load(home, wd)
	if len(r.Skills) != 1 || r.Pending == "" {
		t.Fatalf("untrusted: %+v", r)
	}
	if err := agentsmd.Trust(home, wd); err != nil {
		t.Fatal(err)
	}
	r = Load(home, wd)
	if len(r.Skills) != 2 || r.Pending != "" {
		t.Fatalf("trusted: %+v", r)
	}
}

func TestProjectOverridesPersonalAndNoteListsPaths(t *testing.T) {
	home, wd := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, "skills", "x", "SKILL.md"), "---\ndescription: old\n---")
	write(t, filepath.Join(ProjectDir(wd), "x", "SKILL.md"), "---\ndescription: new\n---")
	_ = agentsmd.Trust(home, wd)
	r := Load(home, wd)
	if len(r.Skills) != 1 || r.Skills[0].Description != "new" || r.Skills[0].Owner != "project" {
		t.Fatalf("%+v", r.Skills)
	}
	if n := Note(r.Skills); !strings.Contains(n, "x: new (") || !strings.Contains(n, "SKILL.md") {
		t.Fatal(n)
	}
	if Note(nil) != "" {
		t.Fatal("no skills, no note")
	}
}
