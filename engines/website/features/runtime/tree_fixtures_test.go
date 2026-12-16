package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFeatureTreeFixtureManifests(t *testing.T) {
	for _, name := range []string{"document", "layout", "button", "article", "client-panel"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "feature-trees", name)
			manifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			files := map[string]struct{}{}
			for _, file := range []string{"entry.mjs", "style.css"} {
				if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
					t.Fatal(err)
				}
				files[file] = struct{}{}
			}
			if _, err := ValidateManifest(manifest, files); err != nil {
				t.Fatal(err)
			}
		})
	}
}
