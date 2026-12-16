package application

import (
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
