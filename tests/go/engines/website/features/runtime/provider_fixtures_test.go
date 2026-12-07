package runtime_test

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/Zubrium/cdn/engines/website/features/runtime"
)

func TestFeatureProviderFixturesAreValidPackages(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "feature-providers")
	for _, key := range []string{"ui-kit", "primary-button", "secondary-button", "public-api", "api-catalog", "api-featured-items"} {
		t.Run(key, func(t *testing.T) {
			packageRoot := filepath.Join(root, key)
			manifest, err := os.ReadFile(filepath.Join(packageRoot, "manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			files := make(map[string]struct{})
			archiveEntries := map[string][]byte{"manifest.json": manifest}
			if err := filepath.WalkDir(packageRoot, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.IsDir() || entry.Name() == "manifest.json" {
					return nil
				}
				relative, err := filepath.Rel(packageRoot, path)
				if err != nil {
					return err
				}
				files[filepath.ToSlash(relative)] = struct{}{}
				content, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				archiveEntries[filepath.ToSlash(relative)] = content
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			archive := new(bytes.Buffer)
			writer := zip.NewWriter(archive)
			paths := make([]string, 0, len(archiveEntries))
			for path := range archiveEntries {
				paths = append(paths, path)
			}
			sort.Strings(paths)
			for _, path := range paths {
				entry, err := writer.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.Copy(entry, bytes.NewReader(archiveEntries[path])); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			verified, _, err := runtime.PreflightArchive(archive.Bytes(), runtime.DefaultArchiveLimits())
			if err != nil {
				t.Fatalf("PreflightArchive(): %v", err)
			}
			if len(verified) != len(archiveEntries) {
				t.Fatalf("verified ZIP files = %d, want %d", len(verified), len(archiveEntries))
			}
			validated, err := runtime.ValidateManifest(manifest, files)
			if err != nil {
				t.Fatalf("ValidateManifest(): %v", err)
			}
			if key == "ui-kit" || key == "public-api" {
				if validated.Kind != runtime.ManifestKindProvider {
					t.Fatalf("kind = %q, want provider", validated.Kind)
				}
				return
			}
			if validated.Kind != runtime.ManifestKindPlacement || len(validated.Dependencies) != 1 {
				t.Fatalf("placement dependency metadata = %+v", validated)
			}
		})
	}
}
