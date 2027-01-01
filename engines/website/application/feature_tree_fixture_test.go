package application

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Zubrium/cdn/engines/website/domain/featuretree"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

// Exercise the actual fixture manifests through the Website save and inheritance
// paths. Storage is in memory; ZIP import and sandbox execution are separate gates.
func TestFixturePagesPinSharedButtonLibrary(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	service.store = &libraryTestStore{store}
	pins := map[string]wire.Pin{}
	for _, name := range []string{"document", "layout", "article", "button", "client-panel"} {
		dir := filepath.Join("..", "..", "..", "tests", "fixtures", "feature-trees", name)
		manifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		entry, err := os.ReadFile(filepath.Join(dir, "entry.mjs"))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(append(append([]byte(nil), manifest...), entry...))
		pin := wire.Pin{Key: "sample-" + name, Version: "1.0.0", Digest: hex.EncodeToString(sum[:])}
		build := featureVersionRecord{RecordType: "feature_version", FeatureID: pin.Key, Version: pin.Version,
			Manifest: manifest, FileSetID: "11111111-1111-4111-8111-111111111111",
			Files:  map[string]string{"entry.mjs": "22222222-2222-4222-8222-222222222222", "style.css": "33333333-3333-4333-8333-333333333333"},
			Digest: pin.Digest, ArtifactSize: int64(len(entry)), State: importStateReady, CreatedAt: time.Now().UTC()}
		payload, err := json.Marshal(build)
		if err != nil {
			t.Fatal(err)
		}
		index, err := json.Marshal(map[string]string{"record_type": "feature_version", "feature_id": pin.Key, "version": pin.Version, "state": importStateReady})
		if err != nil {
			t.Fatal(err)
		}
		store.records[websiterepo.FeatureVersionKey(pin.Key, pin.Version)] = recorddata.Record{Payload: payload, IndexData: index, PayloadVersion: importPayloadVersion, Revision: 1}
		pins[name] = pin
	}
	placement := func(id, feature, parent, slot string, mode wire.RenderMode, args string) wire.Placement {
		return wire.Placement{ID: id, Feature: pins[feature], ParentID: parent, Slot: slot, Mode: mode,
			Arguments: json.RawMessage(args), Bindings: json.RawMessage(`{}`),
			Policy: wire.Policy{InsertSlots: []string{}, ArgumentPaths: []string{}, BindingPaths: []string{}}}
	}
	root := placement("root", "document", "", "", wire.Prerender, `{}`)
	layout := placement("layout", "layout", "root", "content", wire.Prerender, `{}`)
	layout.Policy.InsertSlots = []string{"items"}
	article := placement("article", "article", "layout", "items", wire.Prerender, `{"title":"Base","body":"Text"}`)
	article.Policy.ArgumentPaths = []string{"/title"}
	config := wire.PageConfig{FormatVersion: wire.PageFormatVersion, Tree: wire.Tree{Placements: []wire.Placement{root, layout, article}}}
	config.Page.Name = "Base"
	base, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Base", TemplateEnabled: true, FeatureConfig: &config, IdempotencyKey: "fixture-base-page-0001"})
	if err != nil {
		t.Fatal(err)
	}
	config = savedFeatureConfig(t, service, ctx, base)
	for _, placement := range config.Tree.Placements {
		if _, err := uuid.Parse(placement.ID); err != nil {
			t.Fatalf("placement ID was not allocated by Website: %q", placement.ID)
		}
	}
	catalog := &pinnedTreeCatalog{ctx: ctx, store: service.store, cache: map[wire.Pin]wire.Capabilities{}}
	for _, test := range []struct {
		name, feature string
		mode          wire.RenderMode
		args          string
	}{
		{"First", "button", wire.Prerender, `{"label":"Continue","href":"/second"}`},
		{"Second", "client-panel", wire.Client, `{}`},
	} {
		insert := placement("local-"+test.feature, test.feature, config.Tree.Placements[1].ID, "items", test.mode, test.args)
		edits := wire.Edits{Inserts: []wire.Insert{{Placement: insert}}, Overrides: []wire.Override{{PlacementID: config.Tree.Placements[2].ID, Area: "arguments", Path: "/title", Value: json.RawMessage(`"` + test.name + `"`)}}}
		tree, err := featuretree.Materialize(config.Tree, edits, catalog, featuretree.Limits{MaxNodes: wire.MaxPlacements, MaxDepth: wire.MaxDepth})
		if err != nil {
			t.Fatal(err)
		}
		child := wire.PageConfig{FormatVersion: wire.PageFormatVersion, Tree: tree, Inheritance: &wire.Inheritance{
			Parent: wire.ParentPin{PageID: base.ID, SnapshotID: base.LatestSnapshotID, Revision: 1}, Edits: edits}}
		child.Page.Name = test.name
		page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: test.name, FeatureConfig: &child, IdempotencyKey: "fixture-child-" + test.feature + "-0001"})
		if err != nil {
			t.Fatal(err)
		}
		snapshot, _, err := service.snapshotInPage(ctx, page.ID, page.LatestSnapshotID)
		if err != nil {
			t.Fatal(err)
		}
		saved, ok, err := decodeFeaturePage(snapshot.Payload.Config)
		if err != nil || !ok || len(saved.Tree.Placements) != 4 || saved.Inheritance.Parent.PageID != base.ID ||
			len(saved.DependencyLock) != 1 || saved.DependencyLock[0].Digest != pins["button"].Digest {
			t.Fatalf("invalid saved %s tree or library lock: %+v, %v", test.name, saved, err)
		}
		if err := validatePinnedFeatureLibraries(ctx, service.store, saved); err != nil {
			t.Fatal(err)
		}
	}
}
