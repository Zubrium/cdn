package application

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

func seedTreeDocument(t *testing.T, store *shellTestStore) wire.Pin {
	t.Helper()
	pin := wire.Pin{Key: "document", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	manifest := []byte(`{"formatVersion":3,"key":"document","name":"Document","version":"1.0.0","engineApi":"website-runtime-api/v2","slots":[],"composition":{"ui":true,"document":true,"modes":["prerender"],"slots":[],"exports":[]},"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	build := featureVersionRecord{RecordType: "feature_version", FeatureID: pin.Key, Version: pin.Version,
		Manifest: manifest, FileSetID: "11111111-1111-4111-8111-111111111111",
		Files:  map[string]string{"entry.mjs": "22222222-2222-4222-8222-222222222222"},
		Digest: pin.Digest, ArtifactSize: 100, State: importStateReady, CreatedAt: time.Now().UTC()}
	payload, err := json.Marshal(build)
	if err != nil {
		t.Fatal(err)
	}
	index, err := json.Marshal(map[string]string{"record_type": "feature_version", "feature_id": pin.Key, "version": pin.Version, "state": importStateReady})
	if err != nil {
		t.Fatal(err)
	}
	store.records[websiterepo.FeatureVersionKey(pin.Key, pin.Version)] = recorddata.Record{
		Payload: payload, IndexData: index, PayloadVersion: importPayloadVersion, Revision: 1}
	return pin
}

func savedFeatureConfig(t *testing.T, service *Service, ctx context.Context, page websiteapi.Page) wire.PageConfig {
	t.Helper()
	snapshot, _, err := service.snapshotInPage(ctx, page.ID, page.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	config, ok, err := decodeFeaturePage(snapshot.Payload.Config)
	if err != nil || !ok {
		t.Fatalf("decode saved feature page: %v", err)
	}
	return config
}

func TestFeaturePageCreateAndPinnedInheritance(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	pin := seedTreeDocument(t, store)
	config := wire.PageConfig{FormatVersion: wire.PageFormatVersion, Tree: wire.Tree{Placements: []wire.Placement{{
		ID: "root", Feature: pin, Mode: wire.Prerender, Policy: wire.Policy{InsertSlots: []string{}, ArgumentPaths: []string{}, BindingPaths: []string{}}, Arguments: json.RawMessage(`{}`), Bindings: json.RawMessage(`{}`),
	}}}}
	config.Page.Name = "Base"
	base, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Base", TemplateEnabled: true,
		FeatureConfig: &config, IdempotencyKey: "feature-tree-base-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if !base.TemplateEnabled {
		t.Fatal("template flag lost")
	}
	config = savedFeatureConfig(t, service, ctx, base)
	config.Page.ID = ""
	config.Page.Name = "Child"
	config.Inheritance = &wire.Inheritance{Parent: wire.ParentPin{PageID: base.ID, SnapshotID: base.LatestSnapshotID, Revision: 1}, Edits: wire.Edits{Inserts: []wire.Insert{}, Overrides: []wire.Override{}}}
	child, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Child",
		FeatureConfig: &config, IdempotencyKey: "feature-tree-child-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if child.ID == base.ID || child.TemplateEnabled {
		t.Fatal("invalid child identity")
	}
	config.Inheritance.Parent.Revision = 2
	if _, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Child",
		FeatureConfig: &config, IdempotencyKey: "feature-tree-stale-0001"}); err == nil {
		t.Fatal("stale parent accepted")
	}
}

func TestFeaturePageDetachRequiresExplicitUnchangedTree(t *testing.T) {
	before := wire.PageConfig{FormatVersion: wire.PageFormatVersion,
		Inheritance: &wire.Inheritance{Parent: wire.ParentPin{PageID: "parent"}}}
	after := before
	after.Inheritance = nil
	oldJSON, _ := json.Marshal(before)
	newJSON, _ := json.Marshal(after)
	parent := websiteapi.Snapshot{Payload: &websiteapi.SnapshotPayload{Config: oldJSON}}
	request := websiteapi.CreateSnapshotRequest{Payload: websiteapi.SnapshotPayload{Config: newJSON}}
	if validateFeaturePageTransition(parent, request) == nil {
		t.Fatal("implicit detach accepted")
	}
	request.DetachFromTemplate = true
	if err := validateFeaturePageTransition(parent, request); err != nil {
		t.Fatal(err)
	}
	after.Tree.Placements = []wire.Placement{{ID: "changed"}}
	request.Payload.Config, _ = json.Marshal(after)
	if validateFeaturePageTransition(parent, request) == nil {
		t.Fatal("detach changed tree")
	}
}

func TestFeaturePageThreeLevelInheritanceRejectsCycleAndMissingParent(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	service.store = &libraryTestStore{store}
	doc := seedTreeDocument(t, store)
	config := wire.PageConfig{FormatVersion: wire.PageFormatVersion, Tree: wire.Tree{Placements: []wire.Placement{{
		ID: "root", Feature: doc, Mode: wire.Prerender,
		Policy:    wire.Policy{InsertSlots: []string{}, ArgumentPaths: []string{}, BindingPaths: []string{}},
		Arguments: json.RawMessage(`{}`), Bindings: json.RawMessage(`{}`),
	}}}}
	create := func(name string, parent *websiteapi.Page) websiteapi.Page {
		t.Helper()
		value := config
		value.Page.Name = name
		if parent != nil {
			value.Inheritance = &wire.Inheritance{
				Parent: wire.ParentPin{PageID: parent.ID, SnapshotID: parent.LatestSnapshotID, Revision: 1},
				Edits:  wire.Edits{Inserts: []wire.Insert{}, Overrides: []wire.Override{}},
			}
		}
		page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{
			Name: name, TemplateEnabled: true, FeatureConfig: &value, IdempotencyKey: "tree-chain-" + name + "-0001",
		})
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	root := create("root", nil)
	config = savedFeatureConfig(t, service, ctx, root)
	config.Page.ID = ""
	middle := create("middle", &root)
	leaf := create("leaf", &middle)
	_ = create("child", &leaf)

	config.Page.ID, config.Page.Name = root.ID, "root"
	config.Inheritance = &wire.Inheritance{
		Parent: wire.ParentPin{PageID: leaf.ID, SnapshotID: leaf.LatestSnapshotID, Revision: 1},
		Edits:  wire.Edits{Inserts: []wire.Insert{}, Overrides: []wire.Override{}},
	}
	if err := service.validateFeaturePage(ctx, config); err == nil {
		t.Fatal("accepted a cycle through three pages")
	}
	config.Inheritance.Parent.PageID = "55555555-5555-4555-8555-555555555555"
	if err := service.validateFeaturePage(ctx, config); err == nil {
		t.Fatal("accepted a missing parent")
	}
}

func TestInvalidFeatureTreeDoesNotCreatePageRecords(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	doc := seedTreeDocument(t, store)
	root := wire.Placement{
		ID: "root", Feature: doc, Mode: wire.Prerender,
		Policy:    wire.Policy{InsertSlots: []string{}, ArgumentPaths: []string{}, BindingPaths: []string{}},
		Arguments: json.RawMessage(`{}`), Bindings: json.RawMessage(`{}`),
	}
	config := wire.PageConfig{FormatVersion: wire.PageFormatVersion, Tree: wire.Tree{Placements: []wire.Placement{root, root}}}
	config.Page.Name = "Invalid"
	count := len(store.records)
	_, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{
		Name: "Invalid", FeatureConfig: &config, IdempotencyKey: "invalid-tree-create-0001",
	})
	if err == nil || len(store.records) != count {
		t.Fatalf("invalid tree wrote records: err=%v before=%d after=%d", err, count, len(store.records))
	}
}

func TestAllocatePlacementIDsPreservesSavedAndInheritedReferences(t *testing.T) {
	previous := wire.PageConfig{Tree: wire.Tree{Placements: []wire.Placement{{ID: "inherited"}, {ID: "saved"}}}}
	draft := wire.PageConfig{Tree: wire.Tree{Placements: []wire.Placement{
		{ID: "inherited"}, {ID: "saved", ParentID: "inherited"}, {ID: "draft", ParentID: "saved"}, {ID: "nested", ParentID: "draft"},
	}}, Inheritance: &wire.Inheritance{Edits: wire.Edits{Inserts: []wire.Insert{
		{Placement: wire.Placement{ID: "saved", ParentID: "inherited"}},
		{Placement: wire.Placement{ID: "draft", ParentID: "saved"}, BeforeID: "nested"},
		{Placement: wire.Placement{ID: "nested", ParentID: "draft"}},
	}, Overrides: []wire.Override{{PlacementID: "inherited"}}}}}
	if err := allocatePlacementIDs(&draft, &previous); err != nil {
		t.Fatal(err)
	}
	p := draft.Tree.Placements
	if p[0].ID != "inherited" || p[1].ID != "saved" || p[2].ID == "draft" || p[3].ID == "nested" ||
		p[3].ParentID != p[2].ID || draft.Inheritance.Edits.Inserts[1].BeforeID != p[3].ID ||
		draft.Inheritance.Edits.Inserts[2].Placement.ParentID != p[2].ID || draft.Inheritance.Edits.Overrides[0].PlacementID != "inherited" {
		t.Fatalf("incorrect identity allocation: %+v", draft)
	}
	if err := allocatePlacementIDs(&draft, &draft); err != nil {
		t.Fatal(err)
	}
	if draft.Tree.Placements[2].ID != p[2].ID {
		t.Fatal("saved placement identity changed")
	}
}
