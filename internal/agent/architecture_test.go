package agent

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Core packages must not acquire a presentation dependency as they evolve.
func TestCoreHasNoFrontendImports(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	for _, name := range []string{"agent", "app", "llm", "tools", "session", "permission", "checkpoint", "config"} {
		dir := filepath.Join(root, name)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, spec := range file.Imports {
				importPath, _ := strconv.Unquote(spec.Path.Value)
				if strings.HasPrefix(importPath, "larik/internal/tui") || strings.HasPrefix(importPath, "larik/internal/desktop") || strings.HasPrefix(importPath, "github.com/egoist/mygo") || strings.HasPrefix(importPath, "charm.land/bubbletea") {
					t.Errorf("%s imports frontend %s", path, importPath)
				}
			}
		}
	}
}
