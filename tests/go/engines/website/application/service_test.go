package application_test

import (
	"context"
	"encoding/json"
	"errors"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"sort"
	"strings"
	"testing"
	"time"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

const (
	pageA     = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	pageB     = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	snapshotA = "33333333-3333-4333-8333-333333333333"
	snapshotB = "44444444-4444-4444-8444-444444444444"
)

func TestBuildRejectsProvisioningSnapshot(t *testing.T) {
	store := newMemoryStore()
	putSnapshotWithState(t, store, snapshotA, 3, "provisioning")
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.BuildSnapshot(ctx, websiteapi.BuildSnapshotRequest{SnapshotID: snapshotA})
	if !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("provisioning snapshot build error = %v, want conflict", err)
	}
}

func TestMarkSnapshotReadyFinalizesProvisioningChild(t *testing.T) {
	store := newMemoryStore()
	rootID := "66666666-6666-4666-8666-666666666666"
	putSnapshot(t, store, rootID, 1)
	putSnapshotWithState(t, store, snapshotA, 3, "provisioning")
	setSnapshotParent(t, store, snapshotA, rootID, "Home", 7)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := service.MarkSnapshotReady(ctx, snapshotA, 3)
	if err != nil {
		t.Fatalf("MarkSnapshotReady: %v", err)
	}
	if snapshot.State != "ready" || snapshot.Revision != 4 {
		t.Fatalf("snapshot = %#v, want ready revision 4", snapshot)
	}
	stored, err := service.GetSnapshot(ctx, snapshotA)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "ready" || stored.Revision != 4 {
		t.Fatalf("stored snapshot = %#v", stored)
	}
	replayed, err := service.MarkSnapshotReady(ctx, snapshotA, 3)
	if err != nil {
		t.Fatalf("idempotent MarkSnapshotReady: %v", err)
	}
	if replayed.State != "ready" || replayed.Revision != 4 {
		t.Fatalf("replayed = %#v, want ready revision 4", replayed)
	}
}

func TestMarkSnapshotReadyRejectsStaleRevisionWithoutMutation(t *testing.T) {
	store := newMemoryStore()
	rootID := "66666666-6666-4666-8666-666666666666"
	putSnapshot(t, store, rootID, 1)
	putSnapshotWithState(t, store, snapshotA, 3, "provisioning")
	setSnapshotParent(t, store, snapshotA, rootID, "Home", 7)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.MarkSnapshotReady(ctx, snapshotA, 2)
	if !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale finalization error = %v, want conflict", err)
	}
	if store.records[snapshotRecordKey(snapshotA)].Revision != 3 {
		t.Fatalf("stale finalization changed revision to %d", store.records[snapshotRecordKey(snapshotA)].Revision)
	}
}

func TestDeleteSnapshotReparentsChildrenInOneAtomicRevisionBatch(t *testing.T) {
	store := newMemoryStore()
	rootID := "66666666-6666-4666-8666-666666666666"
	targetID := "77777777-7777-4777-8777-777777777777"
	childID := "88888888-8888-4888-8888-888888888888"
	putSnapshot(t, store, rootID, 1)
	putSnapshot(t, store, targetID, 1)
	putSnapshot(t, store, childID, 1)
	setSnapshotParent(t, store, targetID, rootID, "Home", 7)
	setSnapshotParent(t, store, childID, targetID, "Home", 7)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetSnapshot(ctx, rootID); err != nil {
		t.Fatalf("root snapshot fixture is not readable: %v", err)
	}

	if err := service.DeleteSnapshot(ctx, websiteapi.DeleteSnapshotRequest{SnapshotID: targetID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, exists := store.records[snapshotRecordKey(targetID)]; exists {
		t.Fatal("target snapshot still exists after deletion")
	}
	child, err := service.GetSnapshot(ctx, childID)
	if err != nil {
		t.Fatal(err)
	}
	if child.ParentID != rootID || child.ParentName != "Home" || child.ParentSequence != 7 || child.Revision != 2 {
		t.Fatalf("child after reparenting = %#v", child)
	}
	var index map[string]any
	if err := json.Unmarshal(store.records[snapshotRecordKey(childID)].IndexData, &index); err != nil {
		t.Fatal(err)
	}
	if index["parent_id"] != rootID || index["revision"] != float64(2) {
		t.Fatalf("child index after reparenting = %#v", index)
	}
}

func TestDeleteSnapshotRejectsStaleRevisionWithoutMutation(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 3)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteSnapshot(ctx, websiteapi.DeleteSnapshotRequest{SnapshotID: snapshotA, ExpectedRevision: 2}); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale deletion error = %v, want conflict", err)
	}
	if store.records[snapshotRecordKey(snapshotA)].Revision != 3 {
		t.Fatal("stale deletion changed snapshot revision")
	}
}

func TestDeleteSnapshotRejectsCurrentLatestPageSnapshot(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 1)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteSnapshot(ctx, websiteapi.DeleteSnapshotRequest{SnapshotID: snapshotA, ExpectedRevision: 1}); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("deleting the page's latest snapshot = %v, want conflict", err)
	}
	if page, err := service.GetPage(ctx, pageA); err != nil || page.LatestSnapshotID != snapshotA {
		t.Fatalf("page registry after rejected deletion = %#v, %v", page, err)
	}
}

func TestListSnapshotsPaginatesDeterministicallyWithinPage(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 2)
	putSnapshot(t, store, "55555555-5555-4555-8555-555555555555", 1)
	service := newService(t, store, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	cursor := ""
	for pages := 0; pages < 4; pages++ {
		page, err := service.ListSnapshots(ctx, pageA, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 0 {
			break
		}
		got = append(got, page.Items[0].ID)
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	want := []string{"33333333-3333-4333-8333-333333333333", "55555555-5555-4555-8555-555555555555"}
	if len(got) != len(want) {
		t.Fatalf("snapshot IDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("snapshot IDs = %v, want %v", got, want)
		}
	}
}

func TestCreatePageSurvivesCoreGlobalRevisionSequence(t *testing.T) {
	store := newGlobalRevisionMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{
		Name: "Глобальная ревизия", IdempotencyKey: "global-revision-page-001",
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.LatestSnapshotID == "" {
		t.Fatalf("created page has no root snapshot: %#v", page)
	}
	loaded, err := service.GetPage(ctx, page.ID)
	if err != nil {
		t.Fatalf("reading created page with global Core revisions: %v", err)
	}
	if loaded.ID != page.ID || loaded.LatestSnapshotID != page.LatestSnapshotID {
		t.Fatalf("loaded page = %#v, want %#v", loaded, page)
	}
	snapshots, err := service.ListSnapshots(ctx, page.ID, "", 10)
	if err != nil {
		t.Fatalf("listing created page snapshots with global Core revisions: %v", err)
	}
	if len(snapshots.Items) != 1 || snapshots.Items[0].ID != page.LatestSnapshotID {
		t.Fatalf("snapshots for created page = %#v", snapshots)
	}
	snapshot, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
	if err != nil {
		t.Fatalf("reading created snapshot payload: %v", err)
	}
	if len(snapshot.Digest) != 64 {
		t.Fatalf("created snapshot digest = %q, want a SHA-256 hex digest", snapshot.Digest)
	}
	loadedAgain, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
	if err != nil || loadedAgain.Digest != snapshot.Digest {
		t.Fatalf("snapshot digest is not stable across reads: first=%q second=%q err=%v", snapshot.Digest, loadedAgain.Digest, err)
	}
	var metadata struct {
		FormatVersion int    `json:"formatVersion"`
		SiteName      string `json:"siteName"`
	}
	if json.Unmarshal(snapshot.Payload.Metadata, &metadata) != nil || metadata.FormatVersion != 1 || metadata.SiteName == "" {
		t.Fatalf("created snapshot metadata = %s", snapshot.Payload.Metadata)
	}
	model, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{
		ExpectedRevision: 0, DataModel: json.RawMessage(`{"formatVersion":1,"entities":[]}`),
	})
	if err != nil {
		t.Fatalf("saving content model with global Core revisions: %v", err)
	}
	if model.ModelRevision < 1 || !model.VerifyDigest() {
		t.Fatalf("saved content model = %#v", model)
	}
}

func TestGetSnapshotRejectsPayloadThatDoesNotMatchItsDigest(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Digest check", IdempotencyKey: "snapshot-digest-page-0001"})
	if err != nil {
		t.Fatal(err)
	}
	key := snapshotRecordKeyForPage(page.ID, page.LatestSnapshotID)
	record := store.records[key]
	var snapshot websiteapi.Snapshot
	if err := json.Unmarshal(record.Payload, &snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.Payload.Config = json.RawMessage(`{"formatVersion":1,"tampered":true}`)
	record.Payload, err = json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	store.records[key] = record

	if _, err := service.GetSnapshot(ctx, page.LatestSnapshotID); !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("tampered snapshot payload error = %v, want unavailable", err)
	}
}

func TestCreateSnapshotReturnsCoreIssuedRevisionForForkFinalization(t *testing.T) {
	store := newGlobalRevisionMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Snapshot revision", IdempotencyKey: "global-revision-snapshot-001"})
	if err != nil {
		t.Fatalf("CreatePage(): %v", err)
	}
	parent, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
	if err != nil {
		t.Fatalf("GetSnapshot(parent): %v", err)
	}
	child, err := service.CreateSnapshot(ctx, websiteapi.CreateSnapshotRequest{
		PageID: page.ID, ParentID: parent.ID, Name: "Revision child", ExpectedRevision: parent.Revision,
		Payload: *parent.Payload, IdempotencyKey: "global-revision-child-001",
	})
	if err != nil {
		t.Fatalf("CreateSnapshot(): %v", err)
	}
	ready, err := service.MarkSnapshotReady(ctx, child.ID, child.Revision)
	if err != nil {
		t.Fatalf("MarkSnapshotReady() with CreateSnapshot revision %d: %v", child.Revision, err)
	}
	if ready.State != "ready" || ready.Revision <= child.Revision {
		t.Fatalf("finalized child = %#v; expected ready with a newer Core-issued revision", ready)
	}
}

func TestListSnapshotsWithoutPageFilterListsEveryPageTree(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 1)
	putSnapshotForPageWithState(t, store, pageB, snapshotB, 1, "ready")
	service := newService(t, store, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	first, err := service.ListSnapshots(ctx, "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 1 || first.Items[0].ID != snapshotA || first.NextCursor == "" {
		t.Fatalf("first unfiltered page = %#v", first)
	}
	second, err := service.ListSnapshots(ctx, "", first.NextCursor, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 1 || second.Items[0].ID != snapshotB {
		t.Fatalf("second unfiltered page = %#v", second)
	}
}

func TestListSnapshotsFailsClosedForUnknownLifecycleState(t *testing.T) {
	store := newMemoryStore()
	putSnapshotWithState(t, store, snapshotA, 3, "draft")
	service := newService(t, store, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListSnapshots(ctx, pageA, "", 10); !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("unknown lifecycle state error = %v, want unavailable", err)
	}
}

func TestContentModelUsesIndependentRevisionAndDigest(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{ExpectedRevision: 0, DataModel: json.RawMessage(`{"formatVersion":1,"entities":[]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if first.ModelRevision != 1 || !first.VerifyDigest() {
		t.Fatalf("content model projection = %#v", first)
	}
	readCtx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	read, err := service.GetContentModel(readCtx)
	if err != nil || read.ModelRevision != first.ModelRevision || read.Digest != first.Digest || string(read.DataModel) != string(first.DataModel) {
		t.Fatalf("read content model = %#v, %v", read, err)
	}
	second, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{ExpectedRevision: 1, DataModel: json.RawMessage(`{"formatVersion":1,"entities":[],"positions":{}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if second.ModelRevision != 2 || second.Digest == first.Digest {
		t.Fatalf("content model revision/digest did not advance independently: first=%#v second=%#v", first, second)
	}
	if _, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{ExpectedRevision: 1, DataModel: json.RawMessage(`{"formatVersion":1,"entities":[]}`)}); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale content model revision error = %v, want conflict", err)
	}
}

func TestContentModelSaveUsesLogicalRevisionWhenCoreRevisionHasAdvanced(t *testing.T) {
	store := newGlobalRevisionMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{
		ExpectedRevision: 0,
		DataModel:        json.RawMessage(`{"entities":[],"formatVersion":1}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	key := recorddata.RecordKey{Namespace: "website/content-models", ScopeType: "global", ScopeID: "global", RecordKey: "model"}
	if first.ModelRevision != 1 || store.records[key].Revision != 8 {
		t.Fatalf("initial logical/core revisions = %d/%d, want 1/8", first.ModelRevision, store.records[key].Revision)
	}

	second, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{
		ExpectedRevision: first.ModelRevision,
		DataModel:        json.RawMessage(`{"entities":[],"formatVersion":1,"positions":{}}`),
	})
	if err != nil {
		t.Fatalf("save with current logical revision after Core-assigned revision diverged: %v", err)
	}
	if second.ModelRevision != 2 || store.records[key].Revision != 9 {
		t.Fatalf("updated logical/core revisions = %d/%d, want 2/9", second.ModelRevision, store.records[key].Revision)
	}
}

func TestContentModelDigestSurvivesJSONBKeyOrdering(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{
		ExpectedRevision: 0,
		DataModel:        json.RawMessage(`{"formatVersion":1,"entities":[],"positions":{}}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	key := recorddata.RecordKey{Namespace: "website/content-models", ScopeType: "global", ScopeID: "global", RecordKey: "model"}
	record := store.records[key]
	databasePayload, err := json.Marshal(struct {
		Digest    string          `json:"digest"`
		DataModel json.RawMessage `json:"data_model"`
	}{Digest: saved.Digest, DataModel: json.RawMessage(`{"entities":[],"positions":{},"formatVersion":1}`)})
	if err != nil {
		t.Fatal(err)
	}
	record.Payload = databasePayload
	store.records[key] = record

	readCtx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := service.GetContentModel(readCtx)
	if err != nil {
		t.Fatalf("GetContentModel after a JSONB key-order round trip: %v", err)
	}
	if loaded.ModelRevision != saved.ModelRevision || !loaded.VerifyDigest() {
		t.Fatalf("loaded content model = %#v, want revision %d with a valid digest", loaded, saved.ModelRevision)
	}
}

func TestPagePlacementProjectionIsScopedToExactPage(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	model := json.RawMessage(`{"formatVersion":1,"entities":[{"id":"66666666-6666-4666-8666-666666666666","key":"product","name":"Product","cardinality":"many","fields":[{"id":"77777777-7777-4777-8777-777777777777","key":"title","name":"Title","type":"text"}]}]}`)
	if _, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{DataModel: model}); err != nil {
		t.Fatal(err)
	}
	snapshot := websiteapi.Snapshot{ID: snapshotA, PageID: pageA, Name: "Home", Sequence: 1, FeaturePins: map[string]string{"hero": "1.2.0"}, DependencyLock: []recorddata.AdminWebsiteFeatureDependencyLockEntry{}, State: "ready",
		Payload: &websiteapi.SnapshotPayload{Config: json.RawMessage(`{"format_version":1,"pages":[{"id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","name":"Home","placements":[{"id":"placement-1","build":{"featureKey":"hero","version":"1.2.0"},"dataBindings":[{"inputKey":"items","entityId":"66666666-6666-4666-8666-666666666666","fields":[{"inputPath":"/title","fieldId":"77777777-7777-4777-8777-777777777777"}]}]}]}]}`), Metadata: json.RawMessage(`{}`)}}
	snapshot.Digest, err = websiteapp.SnapshotDigestForTest(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	key := snapshotRecordKey(snapshotA)
	store.records[key] = recorddata.Record{Payload: payload, PayloadVersion: 1, IndexData: mustJSON(map[string]any{"record_type": "snapshot", "snapshot_id": snapshotA, "page_id": pageA, "state": "ready", "revision": float64(1), "parent_id": "", "digest": snapshot.Digest}), Revision: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	putPageRecord(t, store, websiteapi.Page{ID: pageA, Name: "Home", LatestSnapshotID: snapshotA, LatestSnapshotState: "ready", CreatedAt: snapshot.CreatedAt})
	readCtx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	projection, err := service.GetPagePlacementProjection(readCtx, pageA, snapshotA)
	if err != nil {
		t.Fatal(err)
	}
	if !projection.VerifyDigest() || projection.Revision != 1 || len(projection.Placements) != 1 || projection.Placements[0].Bindings[0].Fields[0].FieldID != "77777777-7777-4777-8777-777777777777" {
		t.Fatalf("page placement projection = %#v", projection)
	}
	if _, err := service.GetPagePlacementProjection(readCtx, pageB, snapshotA); !errors.Is(err, websiteapi.ErrNotFound) {
		t.Fatalf("cross-page projection error = %v, want not found", err)
	}
}

func TestGetSnapshotConfigDoesNotContainContentModel(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 3)
	service := newService(t, store, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := service.GetSnapshot(ctx, snapshotA)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Revision != 3 || snapshot.Payload == nil {
		t.Fatalf("snapshot revision or payload missing: %#v", snapshot)
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(snapshot.Payload.Config, &config); err != nil {
		t.Fatal(err)
	}
	if _, exists := config["dataModel"]; exists {
		t.Fatalf("page snapshot contains global dataModel: %s", snapshot.Payload.Config)
	}
}

func TestSnapshotReadRequiresReadAccessBeforeLookingUpTarget(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelDenied, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	_, err = service.GetSnapshot(ctx, snapshotA)
	if !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("snapshot read without level 1 error = %v, want forbidden", err)
	}
}

func TestSnapshotListRejectsMalformedCursor(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ListSnapshots(ctx, pageA, "not-a-cursor", 10); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("malformed cursor error = %v, want invalid", err)
	}
}

func TestCreateSnapshotTreesAreIndependentPerPage(t *testing.T) {
	store := newMemoryStore()
	homeRoot := "99999999-9999-4999-8999-999999999999"
	contactRoot := "aaaaaaaa-1111-4111-8111-111111111111"
	putSnapshotForPageWithState(t, store, pageA, homeRoot, 1, "ready")
	putSnapshotForPageWithState(t, store, pageB, contactRoot, 1, "ready")
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	homeRequest := createSnapshotRequest("Home child", "idempotency-page-tree-home-001")
	homeRequest.ParentID, homeRequest.ExpectedRevision = homeRoot, 1
	home, err := service.CreateSnapshot(ctx, homeRequest)
	if err != nil {
		t.Fatal(err)
	}
	contactRequest := createSnapshotRequest("Contact child", "idempotency-page-tree-contact-01")
	contactRequest.PageID, contactRequest.ParentID, contactRequest.ExpectedRevision = pageB, contactRoot, 1
	contact, err := service.CreateSnapshot(ctx, contactRequest)
	if err != nil {
		t.Fatal(err)
	}
	if home.Sequence != 8 || contact.Sequence != 8 || home.PageID != pageA || contact.PageID != pageB {
		t.Fatalf("page snapshots were not independent: home=%#v contact=%#v", home, contact)
	}
	crossPageChild := createSnapshotRequest("Invalid cross-page child", "idempotency-cross-page-child-001")
	crossPageChild.PageID = pageB
	crossPageChild.ParentID = home.ID
	crossPageChild.ExpectedRevision = home.Revision
	if _, err := service.CreateSnapshot(ctx, crossPageChild); !errors.Is(err, websiteapi.ErrNotFound) {
		t.Fatalf("cross-page parent error = %v, want not found", err)
	}
	if _, exists := store.records[snapshotRecordKeyForPage(pageA, home.ID)]; !exists {
		t.Fatal("home snapshot was not stored in its page-specific key")
	}
	contactKey := snapshotRecordKeyForPage(pageB, contact.ID)
	if _, exists := store.records[contactKey]; !exists {
		t.Fatal("contact snapshot was not stored in its page-specific key")
	}

	readCtx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	homePage, err := service.ListSnapshots(readCtx, pageA, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	contactPage, err := service.ListSnapshots(readCtx, pageB, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(homePage.Items) != 2 || len(contactPage.Items) != 2 || !snapshotPageContains(homePage.Items, home.ID) || !snapshotPageContains(contactPage.Items, contact.ID) {
		t.Fatalf("page-scoped snapshot lists leaked across trees: home=%#v contact=%#v", homePage.Items, contactPage.Items)
	}
}

func snapshotPageContains(items []websiteapi.Snapshot, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func TestCreatePageRootAndSnapshotChildUseSequenceAndLifecycle(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	root, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Root", IdempotencyKey: "idempotency-root-page-001"})
	if err != nil {
		t.Fatal(err)
	}
	rootSnapshot, err := service.GetSnapshot(ctx, root.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if root.LatestSnapshotState != "ready" || rootSnapshot.Sequence != 1 || rootSnapshot.Revision != 1 || rootSnapshot.ParentID != "" {
		t.Fatalf("root snapshot = %#v", rootSnapshot)
	}
	if rootSnapshot.Name != root.Name || len(rootSnapshot.FeaturePins) != 0 {
		t.Fatalf("root snapshot identity/pins = %#v", rootSnapshot)
	}

	childRequest := createSnapshotRequest("Child", "idempotency-child-001")
	childRequest.PageID = root.ID
	childRequest.ParentID = root.LatestSnapshotID
	childRequest.ExpectedRevision = rootSnapshot.Revision
	child, err := service.CreateSnapshot(ctx, childRequest)
	if err != nil {
		t.Fatal(err)
	}
	initiator, exists := store.records[websiterepo.SnapshotInitiatorKey(child.ID)]
	if !exists || !json.Valid(initiator.IndexData) || string(initiator.IndexData) != `{}` {
		t.Fatalf("snapshot initiator index projection = %s, exists=%v; want explicit empty JSON object", initiator.IndexData, exists)
	}
	if child.State != "provisioning" || child.Sequence != 2 || child.ParentID != root.LatestSnapshotID || child.ParentName != root.Name || child.ParentSequence != rootSnapshot.Sequence {
		t.Fatalf("child snapshot = %#v", child)
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(child.Payload.Config, &config); err != nil {
		t.Fatal(err)
	}
	if _, exists := config["dataModel"]; exists {
		t.Fatalf("child page snapshot contains global dataModel: %s", child.Payload.Config)
	}
	ready, err := service.MarkSnapshotReady(ctx, child.ID, child.Revision)
	if err != nil {
		t.Fatalf("MarkSnapshotReady: %v", err)
	}
	if ready.State != "ready" || ready.Revision != child.Revision+1 {
		t.Fatalf("ready child = %#v", ready)
	}
}

func TestCreateChildSnapshotAcceptsUntouchedContentRevisionZero(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Root", IdempotencyKey: "idempotency-zero-root-page-001"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	request := createSnapshotRequest("Child", "idempotency-zero-child-001")
	request.PageID = page.ID
	request.ParentID = root.ID
	request.ExpectedRevision = root.Revision
	child, err := service.CreateSnapshot(ctx, request)
	if err != nil {
		t.Fatalf("create child from untouched Content workspace: %v", err)
	}
	if child.State != "provisioning" || child.ParentID != root.ID {
		t.Fatalf("child snapshot = %#v, want provisioning child", child)
	}
}

func TestCreatePageReplaysIdempotencyAndConflictsOnDifferentInput(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	request := websiteapi.CreatePageRequest{Name: "Root", IdempotencyKey: "idempotency-page-replay-001"}
	first, err := service.CreatePage(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.CreatePage(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || first.LatestSnapshotID != second.LatestSnapshotID || len(store.records) != 4 {
		t.Fatalf("replay created another page: first=%#v second=%#v record_count=%d", first, second, len(store.records))
	}

	request.Name = "Different root"
	if _, err := service.CreatePage(ctx, request); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("reused idempotency key error = %v, want conflict", err)
	}
	if len(store.records) != 4 {
		t.Fatalf("conflicting idempotency input wrote records: %d", len(store.records))
	}
}

func TestCreateSnapshotRejectsConflictingPlacementVersionsWithoutWrites(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 1)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	request := createSnapshotRequest("Invalid root", "idempotency-conflict-001")
	request.ParentID, request.ExpectedRevision = snapshotA, 1
	request.Payload.Config = json.RawMessage(`{"format_version":1,"pages":[{"placements":[{"id":"p1","build":{"featureKey":"hero","version":"1.0.0"}},{"id":"p2","build":{"featureKey":"hero","version":"2.0.0"}}]}]}`)
	if _, err := service.CreateSnapshot(ctx, request); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("conflicting placement versions error = %v, want invalid", err)
	}
	if len(store.records) != 2 {
		t.Fatalf("invalid config wrote records beyond its page fixture: %d", len(store.records))
	}
}

func TestCreateSnapshotRejectsContentModelInsidePageConfig(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 1)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	request := createSnapshotRequest("Invalid model placement", "idempotency-invalid-model-page-01")
	request.ParentID, request.ExpectedRevision = snapshotA, 1
	request.Payload.Config = json.RawMessage(`{"format_version":1,"dataModel":{"formatVersion":1,"entities":[]},"pages":[{"placements":[]}]}`)
	if _, err := service.CreateSnapshot(ctx, request); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("page config with content model error = %v, want invalid", err)
	}
	if len(store.records) != 2 {
		t.Fatalf("invalid config wrote records beyond its page fixture: %d", len(store.records))
	}
}

func TestCreateSnapshotRejectsStaleOrProvisioningParent(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 2)
	provisioningID := "55555555-5555-4555-8555-555555555555"
	putSnapshotWithState(t, store, provisioningID, 1, "provisioning")
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	initialRecordCount := len(store.records)
	stale := createSnapshotRequest("Stale child", "idempotency-stale-child-001")
	stale.ParentID, stale.ExpectedRevision = snapshotA, 1
	if _, err := service.CreateSnapshot(ctx, stale); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale parent revision error = %v, want conflict", err)
	}
	notReady := createSnapshotRequest("Blocked child", "idempotency-blocked-child-01")
	notReady.ParentID, notReady.ExpectedRevision = provisioningID, 1
	if _, err := service.CreateSnapshot(ctx, notReady); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("provisioning parent error = %v, want conflict", err)
	}
	if len(store.records) != initialRecordCount {
		t.Fatalf("rejected child requests wrote %d records", len(store.records)-initialRecordCount)
	}
}

func TestCreateSnapshotRequiresParentRevisionAndCannotCreateRoot(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 1)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	root := createSnapshotRequest("Root", "idempotency-root-content-revision")
	if _, err := service.CreateSnapshot(ctx, root); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("direct root creation error = %v, want invalid", err)
	}
	child := createSnapshotRequest("Child", "idempotency-child-content-revision")
	child.ParentID, child.ExpectedRevision = snapshotA, 0
	if _, err := service.CreateSnapshot(ctx, child); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("child without a positive parent revision error = %v, want invalid", err)
	}
	if len(store.records) != 2 {
		t.Fatalf("invalid revisions wrote records beyond their page fixture: %d", len(store.records))
	}
}

func TestSnapshotOperationsRequireConfiguredSitePagePair(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	request := createSnapshotRequest("Unconfigured page", "idempotency-unconfigured-page-001")
	request.PageID = "unknown-page"
	if _, err := service.CreateSnapshot(ctx, request); !errors.Is(err, websiteapi.ErrNotFound) {
		t.Fatalf("unconfigured page create error = %v, want not found", err)
	}
	if _, err := service.ListSnapshots(ctx, "unknown-page", "", 10); !errors.Is(err, websiteapi.ErrNotFound) {
		t.Fatalf("unconfigured page list error = %v, want not found", err)
	}
	if len(store.records) != 0 {
		t.Fatalf("unconfigured page operations wrote %d records", len(store.records))
	}
}

func TestCreatePageRegistersReadyRootAndSupportsIdempotentReplay(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	request := websiteapi.CreatePageRequest{Name: "Landing", IdempotencyKey: "idempotency-create-page-001"}
	created, err := service.CreatePage(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.GetSnapshot(ctx, created.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Name != "Landing" || root.PageID != created.ID || root.State != "ready" || root.Sequence != 1 || root.ParentID != "" {
		t.Fatalf("created page/root = %#v / %#v", created, root)
	}
	if page, err := service.GetPage(ctx, created.ID); err != nil || page.ID != created.ID {
		t.Fatalf("GetPage = %#v, %v", page, err)
	}
	listed, err := service.ListPages(ctx, "", 1)
	if err != nil || len(listed.Items) != 1 || listed.Items[0].ID != created.ID {
		t.Fatalf("ListPages = %#v, %v", listed, err)
	}
	replayed, err := service.CreatePage(ctx, request)
	if err != nil || replayed.ID != created.ID || replayed.LatestSnapshotID != created.LatestSnapshotID {
		t.Fatalf("CreatePage replay = %#v, %v", replayed, err)
	}
	if len(store.records) != 4 {
		t.Fatalf("page create/replay stored %d records, want atomic root/page/tree/receipt set", len(store.records))
	}
}

func TestPageTemplatesCRUDAndApplyMaterializesExactRevision(t *testing.T) {
	t.Run("WEB-044", pageTemplatesCRUDAndApplyMaterializesExactRevision)
	t.Run("TEMPLATE-SHELL-004", pageTemplatesCRUDAndApplyMaterializesExactRevision)
}

func pageTemplatesCRUDAndApplyMaterializesExactRevision(t *testing.T) {
	// acceptance-scenario: WEB-044
	store := newGlobalRevisionMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	shellBefore, err := service.GetDocumentShell(ctx)
	if err != nil {
		t.Fatal(err)
	}
	templateFields := &websiteapi.PageCustomFields{
		Schema: []websiteapi.PageCustomField{
			{Key: "eyebrow", Label: "Надзаголовок", Type: "text"},
			{Key: "body", Label: "Текст", Type: "textarea"},
			{Key: "rank", Label: "Порядок", Type: "number"},
			{Key: "enabled", Label: "Включено", Type: "boolean", Required: true},
			{Key: "theme", Label: "Тема", Type: "select", Options: &[]websiteapi.PageCustomFieldOption{{Value: "light", Label: "Светлая"}}},
			{Key: "link", Label: "Ссылка", Type: "url"},
		},
		Values: map[string]json.RawMessage{
			"eyebrow": json.RawMessage(`"Лето"`), "body": json.RawMessage(`"Специальное предложение"`),
			"rank": json.RawMessage(`0`), "enabled": json.RawMessage(`false`),
			"theme": json.RawMessage(`"light"`), "link": json.RawMessage(`"https://example.test/offer"`),
		},
	}
	documentShell := documentshell.Standard()
	documentShell.Head = append(documentShell.Head, documentshell.HeadNode{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#123456"})
	configuration := websiteapi.PageTemplateConfiguration{SchemaVersion: 1, DocumentShell: &documentShell, FeaturePins: map[string]string{}, PlacementSlots: []websiteapi.PlacementSlot{}, CustomFields: templateFields,
		Payload: websiteapi.SnapshotPayload{Config: json.RawMessage(`{"format_version":1,"pages":[{"name":"Starter","placements":[]}]}`), Metadata: json.RawMessage(`{}`)}}
	createdTemplate, err := service.CreatePageTemplate(ctx, websiteapi.CreatePageTemplateRequest{Name: "Starter template", Description: "Reusable layout", Configuration: configuration, IdempotencyKey: "idempotency-template-create-001"})
	if err != nil {
		t.Fatal(err)
	}
	if createdTemplate.Revision != 1 || len(createdTemplate.Digest) != 64 {
		t.Fatalf("created template = %#v", createdTemplate)
	}
	if recordRevision := store.records[websiterepo.PageTemplateKey(createdTemplate.ID)].Revision; recordRevision <= createdTemplate.Revision {
		t.Fatalf("test requires independent Core and template revisions, got Core=%d template=%d", recordRevision, createdTemplate.Revision)
	}
	listed, err := service.ListPageTemplates(ctx, "", 10)
	if err != nil || len(listed.Items) != 1 || listed.Items[0].ID != createdTemplate.ID || listed.Items[0].Revision != createdTemplate.Revision {
		t.Fatalf("ListPageTemplates = %#v, %v", listed, err)
	}
	loaded, err := service.GetPageTemplate(ctx, createdTemplate.ID)
	if err != nil || loaded.Digest != createdTemplate.Digest || loaded.Revision != createdTemplate.Revision {
		t.Fatalf("GetPageTemplate = %#v, %v", loaded, err)
	}
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Custom landing", TemplateID: createdTemplate.ID, TemplateRevision: 1, IdempotencyKey: "idempotency-page-from-template-01"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	var rootConfig struct {
		Pages []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"pages"`
	}
	if json.Unmarshal(root.Payload.Config, &rootConfig) != nil || len(rootConfig.Pages) != 1 || rootConfig.Pages[0].ID != page.ID || rootConfig.Pages[0].Name != "Custom landing" {
		t.Fatalf("template root did not preserve generated page identity/name override: %s", root.Payload.Config)
	}
	var rootMetadata struct {
		Pages map[string]struct {
			CustomFields websiteapi.PageCustomFields `json:"customFields"`
		} `json:"pages"`
	}
	if json.Unmarshal(root.Payload.Metadata, &rootMetadata) != nil {
		t.Fatalf("template root metadata did not decode: %s", root.Payload.Metadata)
	}
	rootFields, ok := rootMetadata.Pages[page.ID]
	if !ok || len(rootFields.CustomFields.Schema) != len(templateFields.Schema) || string(rootFields.CustomFields.Values["enabled"]) != "false" || string(rootFields.CustomFields.Values["rank"]) != "0" {
		t.Fatalf("template fields were not copied under the generated page ID: %#v", rootMetadata.Pages)
	}
	var provenance map[string]map[string]any
	if json.Unmarshal(root.Payload.Metadata, &provenance) != nil || provenance["template_source"]["template_id"] != createdTemplate.ID || provenance["template_source"]["template_revision"] != float64(1) {
		t.Fatalf("template source provenance = %#v", provenance)
	}
	if _, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Stale template", TemplateID: createdTemplate.ID, TemplateRevision: 2, IdempotencyKey: "idempotency-stale-template-page-01"}); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("non-current template revision create error = %v, want conflict", err)
	}

	configuration.Payload.Config = json.RawMessage(`{"format_version":1,"pages":[{"name":"Updated starter","placements":[]}]}`)
	configuration.CustomFields.Values["eyebrow"] = json.RawMessage(`"Updated template"`)
	updated, err := service.UpdatePageTemplate(ctx, websiteapi.UpdatePageTemplateRequest{TemplateID: createdTemplate.ID, ExpectedRevision: 1, Name: "Updated template", Description: "Updated layout", Configuration: configuration})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || updated.Digest == createdTemplate.Digest || len(updated.Digest) != 64 {
		t.Fatalf("updated template revision/digest = %#v", updated)
	}
	if _, err := service.UpdatePageTemplate(ctx, websiteapi.UpdatePageTemplateRequest{TemplateID: createdTemplate.ID, ExpectedRevision: 1, Name: "Stale", Configuration: configuration}); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale template update = %v, want conflict", err)
	}

	apply := websiteapi.ApplyPageTemplateRequest{PageID: page.ID, TemplateID: updated.ID, TemplateRevision: updated.Revision,
		ExpectedSnapshotID: root.ID, ExpectedSnapshotRevision: root.Revision, Confirmed: true,
		IdempotencyKey: "idempotency-template-apply-001"}
	if _, err := service.ApplyPageTemplate(ctx, websiteapi.ApplyPageTemplateRequest{PageID: page.ID, TemplateID: updated.ID, TemplateRevision: updated.Revision,
		ExpectedSnapshotID: root.ID, ExpectedSnapshotRevision: root.Revision, Confirmed: false, IdempotencyKey: "idempotency-unconfirmed-template-01"}); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("unconfirmed template application = %v, want invalid", err)
	}
	child, err := service.ApplyPageTemplate(ctx, apply)
	if err != nil {
		t.Fatal(err)
	}
	if child.State != "provisioning" || child.ParentID != root.ID || child.Sequence != 2 {
		t.Fatalf("template child snapshot = %#v", child)
	}
	var childPage struct {
		Pages []struct {
			Name string `json:"name"`
		} `json:"pages"`
	}
	if json.Unmarshal(child.Payload.Config, &childPage) != nil || len(childPage.Pages) != 1 || childPage.Pages[0].Name != "Updated starter" {
		t.Fatalf("applied template config = %s", child.Payload.Config)
	}
	var childMetadata map[string]map[string]any
	if json.Unmarshal(child.Payload.Metadata, &childMetadata) != nil || childMetadata["template_application"]["selection_policy"] != "preserve_stable_ids" || childMetadata["template_application"]["template_revision"] != float64(2) {
		t.Fatalf("template application provenance = %#v", childMetadata)
	}
	var appliedFields struct {
		Pages map[string]struct {
			CustomFields websiteapi.PageCustomFields `json:"customFields"`
		} `json:"pages"`
	}
	if json.Unmarshal(child.Payload.Metadata, &appliedFields) != nil {
		t.Fatalf("applied template custom fields did not decode: %s", child.Payload.Metadata)
	}
	if got := string(appliedFields.Pages[page.ID].CustomFields.Values["eyebrow"]); got != `"Updated template"` {
		t.Fatalf("applied child custom-field value = %s, want updated template value", got)
	}
	shellAfter, err := service.GetDocumentShell(ctx)
	if err != nil || shellAfter.DraftRevision != shellBefore.DraftRevision ||
		shellAfter.DraftDigest != shellBefore.DraftDigest ||
		shellAfter.PublishedRevision != shellBefore.PublishedRevision {
		t.Fatalf("template application changed global shell: before=%#v after=%#v err=%v", shellBefore, shellAfter, err)
	}
	parentAfter, err := service.GetSnapshot(ctx, root.ID)
	if err != nil || parentAfter.State != root.State || string(parentAfter.Payload.Config) != string(root.Payload.Config) || string(parentAfter.Payload.Metadata) != string(root.Payload.Metadata) {
		t.Fatalf("template application mutated parent: %#v, %v", parentAfter, err)
	}
	replayed, err := service.ApplyPageTemplate(ctx, apply)
	if err != nil || replayed.ID != child.ID {
		t.Fatalf("template application replay = %#v, %v", replayed, err)
	}
	if err := service.DeletePageTemplate(ctx, websiteapi.DeletePageTemplateRequest{TemplateID: updated.ID, ExpectedRevision: 1}); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale template deletion = %v, want conflict", err)
	}
	if err := service.DeletePageTemplate(ctx, websiteapi.DeletePageTemplateRequest{TemplateID: updated.ID, ExpectedRevision: updated.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetPageTemplate(ctx, updated.ID); !errors.Is(err, websiteapi.ErrNotFound) {
		t.Fatalf("deleted template lookup = %v, want not found", err)
	}
}

func createSnapshotRequest(name, idempotencyKey string) websiteapi.CreateSnapshotRequest {
	return websiteapi.CreateSnapshotRequest{
		PageID: pageA, Name: name, IdempotencyKey: idempotencyKey,
		Payload: websiteapi.SnapshotPayload{
			Config:   json.RawMessage(`{"format_version":1,"pages":[{"placements":[]}]}`),
			Metadata: json.RawMessage(`{}`),
		},
	}
}

func newService(t *testing.T, store *memoryStore, level platform.AccessLevel, config websiteapp.Config) *websiteapp.Service {
	return newServiceWithLevels(t, store, level, level, config)
}

func newServiceWithLevels(t *testing.T, store *memoryStore, level, coordinatorLevel platform.AccessLevel, config websiteapp.Config) *websiteapp.Service {
	t.Helper()
	authority := &fakeAuthority{level: level, coordinatorLevel: coordinatorLevel}
	service, err := websiteapp.NewService(config, store, authority, fakeSessions{})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestWorkerActionsRequireCoordinatorWriteAccess(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 1)
	service := newServiceWithLevels(t, store, platform.AccessLevelWrite, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := service.BeginFeatureImport(ctx, websiteapi.ImportFeatureRequest{}); !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("feature import with coordinator read access = %v, want forbidden", err)
	}
	if _, err := service.CreateMediaDerivative(ctx, websiteapi.CreateDerivativeRequest{}); !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("media derivative with coordinator read access = %v, want forbidden", err)
	}
	if _, err := service.BuildSnapshot(ctx, websiteapi.BuildSnapshotRequest{SnapshotID: snapshotA}); !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("snapshot build with coordinator read access = %v, want forbidden", err)
	}
}

func TestFeatureCatalogReadsImmutableReadyVersionsWithPagination(t *testing.T) {
	store := newMemoryStore()
	putFeatureVersionRecord(t, store, "e2e-page", "1.0.0", "ready")
	putFeatureVersionRecord(t, store, "e2e-page", "2.0.0", "ready")
	putFeatureVersionRecord(t, store, "other-page", "1.0.0", "processing")
	service := newService(t, store, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	first, err := service.ListFeatureCatalog(ctx, "", 1)
	if err != nil {
		t.Fatalf("ListFeatureCatalog first page: %v", err)
	}
	if len(first.Items) != 1 || first.Items[0].FeatureID != "e2e-page" || first.Items[0].Version != "1.0.0" || first.NextCursor == "" {
		t.Fatalf("first feature page = %#v", first)
	}
	second, err := service.ListFeatureCatalog(ctx, first.NextCursor, 1)
	if err != nil {
		t.Fatalf("ListFeatureCatalog second page: %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].FeatureID != "e2e-page" || second.Items[0].Version != "2.0.0" || second.NextCursor != "" {
		t.Fatalf("second feature page = %#v", second)
	}

	versions, err := service.ListFeatureVersions(ctx, "e2e-page", "", 10)
	if err != nil || len(versions.Items) != 2 {
		t.Fatalf("ListFeatureVersions = %#v, %v", versions, err)
	}
	if _, err := service.ListFeatureVersions(ctx, "invalid feature", "", 10); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("invalid feature ID error = %v, want invalid", err)
	}
}

func TestGetFeatureVersionReturnsStoredVersionAndMapsMissingRecord(t *testing.T) {
	store := newMemoryStore()
	putFeatureVersionRecord(t, store, "e2e-page", "1.0.0", "ready")
	service := newService(t, store, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	version, err := service.GetFeatureVersion(ctx, "e2e-page", "1.0.0")
	if err != nil {
		t.Fatalf("GetFeatureVersion: %v", err)
	}
	if version.FeatureID != "e2e-page" || version.Version != "1.0.0" || version.State != "ready" ||
		len(version.Manifest) == 0 || version.FileSetID == "" || version.Files["assets/app.js"] == "" || version.Digest == "" {
		t.Fatalf("feature version = %#v", version)
	}
	if _, err := service.GetFeatureVersion(ctx, "e2e-page", "9.9.9"); !errors.Is(err, websiteapi.ErrNotFound) {
		t.Fatalf("missing feature version error = %v, want not found", err)
	}
}

func putFeatureVersionRecord(t *testing.T, store *memoryStore, featureID, version, state string) {
	t.Helper()
	createdAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	manifest, err := json.Marshal(map[string]any{
		"formatVersion": 1, "kind": "placement", "dependencies": []any{}, "key": featureID, "name": "Test feature", "version": version,
		"engineApi": "website-runtime-api/v1", "slots": []string{"main"}, "arguments": map[string]any{}, "dataInputs": []any{},
		"runtime": map[string]any{"abi": "static-lifecycle", "entry": "assets/app.js", "styles": []any{}, "origins": []any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"record_type": "feature_version", "feature_id": featureID, "version": version,
		"manifest":    manifest,
		"file_set_id": "00000000-0000-4000-8000-000000000099",
		"files":       map[string]string{"assets/app.js": "00000000-0000-4000-8000-000000000098"},
		"digest":      strings.Repeat("a", 64), "artifact_size": 123, "state": state, "created_at": createdAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	index, err := json.Marshal(map[string]string{
		"record_type": "feature_version", "feature_id": featureID, "version": version, "state": state,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := websiterepo.FeatureVersionKey(featureID, version)
	if err := store.Batch(context.Background(), []recorddata.RecordMutation{{
		Key: key, ExpectedRevision: 0,
		Value: &recorddata.RecordValue{Payload: payload, PayloadVersion: 1, IndexData: index},
	}}); err != nil {
		t.Fatal(err)
	}
}

func websiteConfig() websiteapp.Config {
	return websiteapp.Config{AccessGroup: "features", CoordinatorAccessGroup: "coordinator_jobs"}
}

func putSnapshot(t *testing.T, store *memoryStore, id string, revision int64) {
	putSnapshotWithState(t, store, id, revision, "ready")
}

func putSnapshotWithState(t *testing.T, store *memoryStore, id string, revision int64, state string) {
	putSnapshotForPageWithState(t, store, pageA, id, revision, state)
}

func putSnapshotForPageWithState(t *testing.T, store *memoryStore, pageID, id string, revision int64, state string) {
	t.Helper()
	now := time.Now().UTC()
	snapshot := websiteapi.Snapshot{
		ID: id, PageID: pageID, Name: "Home", Sequence: 7, FeaturePins: map[string]string{}, DependencyLock: []recorddata.AdminWebsiteFeatureDependencyLockEntry{}, State: state, CreatedAt: now,
		Payload: &websiteapi.SnapshotPayload{Config: mustJSON(map[string]any{"format_version": 1, "pages": []any{map[string]any{"id": pageID, "name": "Home", "placements": []any{}}}}), Metadata: json.RawMessage(`{}`)},
	}
	var err error
	snapshot.Digest, err = websiteapp.SnapshotDigestForTest(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	key := snapshotRecordKeyForPage(pageID, id)
	store.records[key] = recorddata.Record{Payload: payload, PayloadVersion: 1, IndexData: mustJSON(map[string]any{"record_type": "snapshot", "snapshot_id": id, "page_id": pageID, "state": state, "revision": revision, "parent_id": "", "digest": snapshot.Digest}), Revision: revision, CreatedAt: now, UpdatedAt: now}
	putPageRecord(t, store, websiteapi.Page{ID: pageID, Name: snapshot.Name, LatestSnapshotID: id, LatestSnapshotState: state, CreatedAt: now})
}

func putPageRecord(t *testing.T, store *memoryStore, page websiteapi.Page) {
	t.Helper()
	key := websiterepo.PageKey(page.ID)
	revision := store.records[key].Revision + 1
	if revision == 1 && page.CreatedAt.IsZero() {
		page.CreatedAt = time.Now().UTC()
	}
	store.records[key] = recorddata.Record{Payload: mustJSON(map[string]any{"page": page}), PayloadVersion: 1,
		IndexData: mustJSON(map[string]any{"record_type": "page", "page_id": page.ID, "snapshot_id": page.LatestSnapshotID, "state": page.LatestSnapshotState, "revision": revision}),
		Revision:  revision, CreatedAt: page.CreatedAt, UpdatedAt: time.Now().UTC()}
}

func snapshotRecordKey(id string) recorddata.RecordKey {
	return snapshotRecordKeyForPage(pageA, id)
}

func snapshotRecordKeyForPage(pageID, id string) recorddata.RecordKey {
	return recorddata.RecordKey{Namespace: "website/snapshots", ScopeType: "global", ScopeID: "global", RecordKey: "snapshot/" + pageID + "/" + id}
}

func setSnapshotParent(t *testing.T, store *memoryStore, id, parentID, parentName string, parentSequence int64) {
	t.Helper()
	key := snapshotRecordKey(id)
	record := store.records[key]
	var snapshot websiteapi.Snapshot
	if err := json.Unmarshal(record.Payload, &snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.ParentID = parentID
	snapshot.ParentName = parentName
	snapshot.ParentSequence = parentSequence
	var err error
	snapshot.Digest, err = websiteapp.SnapshotDigestForTest(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	record.Payload = mustJSON(snapshot)
	var index map[string]any
	if err := json.Unmarshal(record.IndexData, &index); err != nil {
		t.Fatal(err)
	}
	index["parent_id"] = parentID
	index["digest"] = snapshot.Digest
	record.IndexData = mustJSON(index)
	store.records[key] = record
}

func putRecord(t *testing.T, store *memoryStore, key recorddata.RecordKey, payload, index map[string]any) {
	t.Helper()
	store.records[key] = recorddata.Record{Payload: mustJSON(payload), PayloadVersion: 1, IndexData: mustJSON(index), Revision: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
}

func mustJSON(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}

type fakeAuthority struct {
	level            platform.AccessLevel
	coordinatorLevel platform.AccessLevel
}

func (a *fakeAuthority) Authenticate(_ context.Context, credential string) (platform.Session, platform.Principal, error) {
	if credential != "credential" {
		return platform.Session{}, platform.Principal{}, platform.ErrUnauthorized
	}
	return platform.Session{}, platform.Principal{ID: "11111111-1111-4111-8111-111111111111", Active: true}, nil
}

func (a *fakeAuthority) RequireGroupLevel(_ context.Context, _ platform.Session, groups []string, minimum platform.AccessLevel) error {
	if len(groups) != 1 {
		return errors.New("unexpected access group")
	}
	var level platform.AccessLevel
	switch groups[0] {
	case "features":
		level = a.level
	case "coordinator_jobs":
		level = a.coordinatorLevel
	default:
		return errors.New("unexpected access group")
	}
	if level < minimum {
		return platform.ErrForbidden
	}
	return nil
}

type fakeSessions struct{}

func (fakeSessions) AuthenticateSession(_ context.Context, token string) (platform.Session, platform.Principal, error) {
	if token != "session" {
		return platform.Session{}, platform.Principal{}, platform.ErrUnauthorized
	}
	return platform.Session{}, platform.Principal{ID: "11111111-1111-4111-8111-111111111111", Active: true}, nil
}

func (fakeSessions) RevokeSession(context.Context, string) error { return nil }

type memoryStore struct {
	records         map[recorddata.RecordKey]recorddata.Record
	maxPageSize     int
	maxBatchSize    int
	maxPayload      int
	globalRevisions bool
	nextRevision    int64
}

func newMemoryStore() *memoryStore {
	return &memoryStore{records: map[recorddata.RecordKey]recorddata.Record{}, maxPageSize: 100, maxBatchSize: 100, maxPayload: 16 << 20}
}

// newGlobalRevisionMemoryStore mirrors Core's data.revision_seq: one
// monotonic sequence is shared by every record in the module, so a record's
// assigned revision cannot be predicted from its own previous revision.
func newGlobalRevisionMemoryStore() *memoryStore {
	return &memoryStore{records: map[recorddata.RecordKey]recorddata.Record{}, maxPageSize: 100, maxBatchSize: 100, maxPayload: 16 << 20, globalRevisions: true, nextRevision: 7}
}

func (s *memoryStore) MaxPageSize() int { return s.maxPageSize }

func (s *memoryStore) MaxBatchSize() int { return s.maxBatchSize }

func (s *memoryStore) MaxPayloadBytes() int { return s.maxPayload }

func (s *memoryStore) Get(_ context.Context, key recorddata.RecordKey) (recorddata.Record, error) {
	record, ok := s.records[key]
	if !ok {
		return recorddata.Record{}, recorddata.ErrRecordNotFound
	}
	return record, nil
}

func (s *memoryStore) Batch(_ context.Context, mutations []recorddata.RecordMutation) error {
	if len(mutations) == 0 {
		return recorddata.ErrRecordInvalid
	}
	first := mutations[0].Key
	seen := map[recorddata.RecordKey]struct{}{}
	for _, mutation := range mutations {
		if mutation.Key.Namespace != first.Namespace || mutation.Key.ScopeType != first.ScopeType || mutation.Key.ScopeID != first.ScopeID {
			return recorddata.ErrRecordInvalid
		}
		if _, exists := seen[mutation.Key]; exists {
			return recorddata.ErrRecordInvalid
		}
		seen[mutation.Key] = struct{}{}
		current := s.records[mutation.Key]
		if current.Revision != mutation.ExpectedRevision {
			return recorddata.ErrRecordConflict
		}
		if mutation.Value == nil && mutation.ExpectedRevision == 0 {
			return recorddata.ErrRecordInvalid
		}
	}
	for _, mutation := range mutations {
		if mutation.Value == nil {
			delete(s.records, mutation.Key)
			continue
		}
		current := s.records[mutation.Key]
		revision := current.Revision + 1
		createdAt := current.CreatedAt
		if current.Revision == 0 {
			revision = 1
			createdAt = time.Now().UTC()
		}
		if s.globalRevisions {
			s.nextRevision++
			revision = s.nextRevision
			if current.Revision == 0 {
				createdAt = time.Now().UTC()
			}
		}
		s.records[mutation.Key] = recorddata.Record{
			Payload: append(json.RawMessage(nil), mutation.Value.Payload...), PayloadVersion: mutation.Value.PayloadVersion,
			IndexData: append(json.RawMessage(nil), mutation.Value.IndexData...), Revision: revision,
			CreatedAt: createdAt, UpdatedAt: time.Now().UTC(),
		}
	}
	return nil
}

func (s *memoryStore) List(_ context.Context, namespace, scopeType, scopeID, after string, selectors []recorddata.RecordSelector, limit int) ([]recorddata.RecordKey, []recorddata.Record, string, error) {
	if limit > s.maxPageSize || limit < 1 {
		return nil, nil, "", recorddata.ErrRecordLimit
	}
	keys := make([]recorddata.RecordKey, 0)
	for key, record := range s.records {
		if key.Namespace != namespace || key.ScopeType != scopeType || key.ScopeID != scopeID || key.RecordKey <= after || !matchesSelectors(record.IndexData, selectors) {
			continue
		}
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].RecordKey < keys[j].RecordKey })
	if len(keys) <= limit {
		records := make([]recorddata.Record, len(keys))
		for i, key := range keys {
			records[i] = s.records[key]
		}
		return keys, records, "", nil
	}
	pageKeys := keys[:limit]
	records := make([]recorddata.Record, len(pageKeys))
	for i, key := range pageKeys {
		records[i] = s.records[key]
	}
	return pageKeys, records, pageKeys[len(pageKeys)-1].RecordKey, nil
}

func matchesSelectors(raw json.RawMessage, selectors []recorddata.RecordSelector) bool {
	var index map[string]any
	if json.Unmarshal(raw, &index) != nil {
		return false
	}
	for _, selector := range selectors {
		actual, ok := index[selector.Field]
		if !ok || selector.Operator != recorddata.RecordSelectorEqual || len(selector.Values) != 1 || actual != selector.Values[0] {
			return false
		}
	}
	return true
}

func TestMarkSnapshotReadyRequiresWriteAccess(t *testing.T) {
	store := newMemoryStore()
	putSnapshot(t, store, snapshotA, 1)
	putSnapshotWithState(t, store, snapshotB, 2, "provisioning")
	setSnapshotParent(t, store, snapshotB, snapshotA, "Home", 1)
	service := newServiceWithLevels(t, store, platform.AccessLevelRead, platform.AccessLevelRead, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.MarkSnapshotReady(ctx, snapshotB, 2)
	if !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("MarkSnapshotReady read-only = %v, want forbidden", err)
	}
}
