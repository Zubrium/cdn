package application_test

import (
	"context"
	"errors"
	"testing"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
)

func TestSnapshotChildPersistsDesignAndInheritsItOnStructuralSave(t *testing.T) {
	store := newMemoryStore()
	seedTreeDocumentRecord(t, store)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.CreatePage(ctx, treePageRequest("Root", "theme-page-create"))
	if err != nil {
		t.Fatal(err)
	}
	request := createSnapshotRequest("Design", "theme-snapshot-create")
	request.PageID, request.ParentID, request.ExpectedRevision = page.ID, page.LatestSnapshotID, 1
	root, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	request.Payload = *root.Payload
	badTheme := designtokens.EmptyTheme()
	badTheme.FeatureValues["unknown/token"] = designtokens.Value{Font: "serif"}
	request.Payload.DesignSystem = &badTheme
	if _, err := service.CreateSnapshot(ctx, request); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("save with an unknown token: %v", err)
	}

	theme := designtokens.EmptyTheme()
	theme.Groups = append(theme.Groups, designtokens.Group{ID: "aabfab16-fbd0-4fee-a7ef-b1dd5c7584df", Name: "Spacing"})
	request.Payload.DesignSystem = &theme
	child, err := service.CreateSnapshot(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if child.Payload.DesignSystem == nil || child.Payload.DesignSystem.Groups[0].Name != "Spacing" {
		t.Fatalf("child theme = %+v", child.Payload.DesignSystem)
	}
	root, err = service.GetSnapshot(ctx, page.LatestSnapshotID)
	if err != nil || root.Payload == nil || root.Payload.DesignSystem != nil {
		t.Fatalf("root changed: %+v, %v", root, err)
	}
	ready, err := service.MarkSnapshotReady(ctx, child.ID, child.Revision)
	if err != nil {
		t.Fatal(err)
	}
	request.ParentID, request.ExpectedRevision = ready.ID, ready.Revision
	request.IdempotencyKey = "theme-structure-save"
	request.Payload.DesignSystem = nil
	grandchild, err := service.CreateSnapshot(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if grandchild.Payload.DesignSystem == nil || grandchild.Payload.DesignSystem.Groups[0].Name != "Spacing" {
		t.Fatalf("structural save lost the theme: %+v", grandchild.Payload.DesignSystem)
	}
}
