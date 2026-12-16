package runtime

import (
	"encoding/json"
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
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(manifest, &fields); err != nil {
				t.Fatal(err)
			}
			fields["slots"] = json.RawMessage(`[]`)
			legacy, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ValidateManifest(legacy, files); err == nil {
				t.Fatal("legacy top-level slots accepted")
			}
		})
	}
}
