package composition

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestExternalPackagesUseOnlyPublicCoreFacade(t *testing.T) {
	root := websiteRepositoryRoot(t)
	for _, relative := range []string{"main", "engines", "workers", "presentation"} {
		base := filepath.Join(root, relative)
		err := filepath.WalkDir(base, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imported := range file.Imports {
				value := strings.Trim(imported.Path.Value, "\"")
				for _, forbidden := range []string{
					"github.com/Zubrium/core/application",
					"github.com/Zubrium/core/domain",
					"github.com/Zubrium/core/infrastructure",
					"github.com/Zubrium/core/internal",
				} {
					if value == forbidden || strings.HasPrefix(value, forbidden+"/") {
						t.Errorf("%s imports Core implementation package %s; use github.com/Zubrium/core/presentation", path, value)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("inspect %s: %v", relative, err)
		}
	}
}

func websiteRepositoryRoot(t *testing.T) string {
	t.Helper()
	current, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(current, "go.work")); err == nil {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			t.Fatal("cannot locate Website repository root")
		}
		current = parent
	}
}

// Product modules cannot create or change database schemas. The Core module
// owns migrations and the SQLite schema in its own repository.
func TestProductSourcesDoNotOwnSchemaDDL(t *testing.T) {
	root := websiteRepositoryRoot(t)
	ddl := regexp.MustCompile(`(?is)\b(create|alter|drop|truncate)\s+(?:or\s+replace\s+)?(?:(?:temporary|temp|unlogged)\s+)?(table|index|schema|database|role|type|domain|extension|sequence|view|materialized\s+view|trigger|function|policy|tablespace|publication|subscription)\b`)
	for _, dir := range []string{"main", "engines", "workers", "presentation", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if ddl.Match(data) {
				t.Errorf("%s contains schema DDL owned by Core", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
