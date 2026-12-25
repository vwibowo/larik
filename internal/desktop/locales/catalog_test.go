package locales

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode"
)

// TestGeneratedCatalogIsCurrent fails when en.json has a message that
// catalog_gen.go has no function for: go build does not write them, so
// run go tool mygo generate after changing the catalog.
func TestGeneratedCatalogIsCurrent(t *testing.T) {
	data, err := os.ReadFile("en.json")
	if err != nil {
		t.Fatal(err)
	}
	var messages map[string]any
	if err := json.Unmarshal(data, &messages); err != nil {
		t.Fatal(err)
	}
	gen, err := os.ReadFile("catalog_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	for key := range messages {
		if strings.HasPrefix(key, "@") {
			continue
		}
		name := string(unicode.ToUpper(rune(key[0]))) + key[1:]
		if !strings.Contains(string(gen), "\nfunc "+name+"(") {
			t.Errorf("catalog_gen.go has no %s for %q: run go tool mygo generate", name, key)
		}
	}
}

func TestPseudoLocaleAccentsMessages(t *testing.T) {
	if got := In("en-XA").FilesEditing(); got == FilesEditing() || !strings.HasPrefix(got, "[") {
		t.Fatalf("en-XA said %q, want the accented, bracketed message", got)
	}
}

func TestMessagesPluralAndNumbers(t *testing.T) {
	if got := In("en").DbResultRows(1); got != "1 row" {
		t.Errorf("one row: %q", got)
	}
	if got := In("en").DbResultRange(1, 1200); got != "Rows 1–1,200" {
		t.Errorf("range: %q", got)
	}
}
