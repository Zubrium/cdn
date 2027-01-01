package application

import (
	"encoding/json"
	"errors"
	"testing"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

func TestFeaturePageReferencedTemplateCannotBeDisabledOrRetired(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	service.store = &libraryTestStore{store}
	doc := seedTreeDocument(t, store)
	config := wire.PageConfig{FormatVersion: 4, Tree: wire.Tree{Placements: []wire.Placement{{
		ID: "root", Feature: doc, Mode: wire.Prerender, Policy: wire.Policy{InsertSlots: []string{}, ArgumentPaths: []string{}, BindingPaths: []string{}}, Arguments: json.RawMessage(`{}`), Bindings: json.RawMessage(`{}`),
	}}}}
	config.Page.Name = "Base"
	base, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Base", TemplateEnabled: true, FeatureConfig: &config, IdempotencyKey: "template-base-0001"})
	if err != nil {
		t.Fatal(err)
	}
	config = savedFeatureConfig(t, service, ctx, base)
	config.Page.ID = ""
	config.Page.Name = "Child"
	config.Inheritance = &wire.Inheritance{Parent: wire.ParentPin{PageID: base.ID, SnapshotID: base.LatestSnapshotID, Revision: 1},
		Edits: wire.Edits{Inserts: []wire.Insert{}, Overrides: []wire.Override{}}}
	child, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Child", FeatureConfig: &config, IdempotencyKey: "template-child-0001"})
	if err != nil {
		t.Fatal(err)
	}
	base, err = service.GetPage(ctx, base.ID)
	if err != nil || base.Revision != 2 {
		t.Fatalf("parent fence: %+v %v", base, err)
	}
	root, _, err := service.snapshotInPage(ctx, base.ID, base.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	_, err = service.CreateSnapshot(ctx, websiteapi.CreateSnapshotRequest{PageID: base.ID, ParentID: root.ID, Name: "Base",
		ExpectedRevision: root.Revision, TemplateEnabled: &disabled, Payload: *root.Payload, IdempotencyKey: "template-disable-0001"})
	if !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("disable referenced: %v", err)
	}
	_, err = service.RetirePage(ctx, websiteapi.RetirePageRequest{PageID: base.ID, ExpectedRevision: base.Revision,
		LifecycleState: "retiring", RetirementJobID: "11111111-1111-4111-8111-111111111111", IdempotencyKey: "template-retire-0001"})
	if !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("retire referenced: %v", err)
	}
	childSnapshot, _, err := service.snapshotInPage(ctx, child.ID, child.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	var detached wire.PageConfig
	if json.Unmarshal(childSnapshot.Payload.Config, &detached) != nil {
		t.Fatal("decode child")
	}
	detached.Inheritance = nil
	payload := *childSnapshot.Payload
	payload.Config, _ = json.Marshal(detached)
	_, err = service.CreateSnapshot(ctx, websiteapi.CreateSnapshotRequest{PageID: child.ID, ParentID: childSnapshot.ID,
		Name: "Child", ExpectedRevision: childSnapshot.Revision, DetachFromTemplate: true, Payload: payload, IdempotencyKey: "template-detach-0001"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.CreateSnapshot(ctx, websiteapi.CreateSnapshotRequest{PageID: base.ID, ParentID: root.ID, Name: "Base",
		ExpectedRevision: root.Revision, TemplateEnabled: &disabled, Payload: *root.Payload, IdempotencyKey: "template-disable-0002"})
	if err != nil {
		t.Fatalf("disable detached template: %v", err)
	}
}
