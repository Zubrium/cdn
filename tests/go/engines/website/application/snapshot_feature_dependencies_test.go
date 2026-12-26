package application_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

func TestSnapshotLocksProviderClosureAndRetainsCompatibleVersions(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Provider test", IdempotencyKey: "provider-page-create-001"})
	if err != nil {
		t.Fatal(err)
	}
	putFeatureProvider(t, store, "ui-core", "2.4.0", providerManifest("ui-core", "2.4.0", nil, []string{"createNode"}))
	putFeatureProvider(t, store, "ui-kit", "1.2.0", providerManifest("ui-kit", "1.2.0", []map[string]any{providerDependency("ui-core", "^2.0.0", "1.0.0", "createNode")}, []string{"mountButton", "hydrateButton"}))
	putFeatureProvider(t, store, "ui-kit", "1.3.0", providerManifest("ui-kit", "1.3.0", []map[string]any{providerDependency("ui-core", "^2.0.0", "1.0.0", "createNode")}, []string{"mountButton", "hydrateButton"}))
	putFeatureProvider(t, store, "public-api", "1.1.0", providerManifestWithOrigins("public-api", "1.1.0", nil, []string{"getProducts"}, []string{"https://api.example.test"}))
	putFeaturePlacement(t, store, "landing-feature", "1.0.0", placementManifest("landing-feature", "1.0.0", []map[string]any{
		providerDependency("ui-kit", "^1.0.0", "1.0.0", "mountButton"),
		providerDependency("public-api", "^1.0.0", "1.0.0", "getProducts"),
	}))

	first := createProviderSnapshotRequest(page.ID, page.LatestSnapshotID, 1, "provider-snapshot-create-001")
	snapshot, err := service.CreateSnapshot(ctx, first)
	if err != nil {
		t.Fatalf("CreateSnapshot(): %v", err)
	}
	if len(snapshot.DependencyLock) != 3 || snapshot.DependencyLock[0].FeatureID != "public-api" || snapshot.DependencyLock[0].Version != "1.1.0" ||
		snapshot.DependencyLock[1].FeatureID != "ui-core" || snapshot.DependencyLock[1].Version != "2.4.0" ||
		snapshot.DependencyLock[2].FeatureID != "ui-kit" || snapshot.DependencyLock[2].Version != "1.3.0" ||
		snapshot.DependencyLock[2].APIVersion != "1.0.0" || len(snapshot.DependencyLock[2].Digest) != 64 {
		t.Fatalf("snapshot did not pin transitive provider closure: %+v", snapshot.DependencyLock)
	}
	if snapshot.State != "provisioning" {
		t.Fatalf("child snapshot state = %q, want provisioning", snapshot.State)
	}
	ready, err := service.MarkSnapshotReady(ctx, snapshot.ID, snapshot.Revision)
	if err != nil {
		t.Fatalf("MarkSnapshotReady(): %v", err)
	}
	putFeatureProvider(t, store, "ui-kit", "1.4.0", providerManifest("ui-kit", "1.4.0", []map[string]any{providerDependency("ui-core", "^2.0.0", "1.0.0", "createNode")}, []string{"mountButton", "hydrateButton"}))
	second := createProviderSnapshotRequest(page.ID, ready.ID, ready.Revision, "provider-snapshot-create-002")
	child, err := service.CreateSnapshot(ctx, second)
	if err != nil {
		t.Fatalf("CreateSnapshot() after catalog update: %v", err)
	}
	if len(child.DependencyLock) != 3 || child.DependencyLock[0].Version != "1.1.0" || child.DependencyLock[1].Version != "2.4.0" || child.DependencyLock[2].Version != "1.3.0" {
		t.Fatalf("compatible parent lock was not retained: %+v", child.DependencyLock)
	}
	if child.Digest == ready.Digest {
		t.Fatal("snapshot content digest did not bind the provider lock")
	}
}

func TestSnapshotRejectsUnresolvedProviderBeforeWritingSnapshot(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Missing provider", IdempotencyKey: "provider-missing-page-01"})
	if err != nil {
		t.Fatal(err)
	}
	putFeaturePlacement(t, store, "landing-feature", "1.0.0", placementManifest("landing-feature", "1.0.0", []map[string]any{providerDependency("absent-kit", "^1.0.0", "1.0.0", "mountButton")}))
	request := createProviderSnapshotRequest(page.ID, page.LatestSnapshotID, 1, "provider-missing-snapshot-01")
	if _, err := service.CreateSnapshot(ctx, request); !errors.Is(err, websiteapi.ErrInvalid) {
		t.Fatalf("unresolved provider error = %v, want invalid", err)
	}
	for key := range store.records {
		if key.Namespace == "website/snapshots" && strings.Contains(key.RecordKey, "/"+page.ID+"/") && strings.HasPrefix(key.RecordKey, "snapshot/") && key.RecordKey != "snapshot/"+page.ID+"/"+page.LatestSnapshotID {
			t.Fatalf("failed provider resolution wrote child snapshot %q", key.RecordKey)
		}
	}
}

func createProviderSnapshotRequest(pageID, parentID string, expectedRevision int64, idempotencyKey string) websiteapi.CreateSnapshotRequest {
	config := json.RawMessage(fmt.Sprintf(`{"format_version":1,"pages":[{"id":%q,"name":"Provider page","placements":[{"id":"consumer","slot":"main","build":{"featureKey":"landing-feature","version":"1.0.0"}}]}]}`, pageID))
	return websiteapi.CreateSnapshotRequest{PageID: pageID, ParentID: parentID, ExpectedRevision: expectedRevision,
		Name: "Provider page", IdempotencyKey: idempotencyKey,
		Payload: websiteapi.SnapshotPayload{Config: config, Metadata: json.RawMessage(`{}`)}}
}

func providerManifest(key, version string, dependencies []map[string]any, exports []string) []byte {
	return providerManifestWithOrigins(key, version, dependencies, exports, []string{})
}

func providerManifestWithOrigins(key, version string, dependencies []map[string]any, exports []string, origins []string) []byte {
	if dependencies == nil {
		dependencies = []map[string]any{}
	}
	return manifestBytes(map[string]any{"formatVersion": 1, "kind": "provider", "key": key, "name": key, "version": version,
		"engineApi": "website-runtime-api/v1", "apiVersion": "1.0.0", "exports": exports, "dependencies": dependencies,
		"slots": []string{}, "arguments": map[string]any{}, "dataInputs": []any{},
		"runtime": map[string]any{"abi": "static-lifecycle", "entry": "assets/app.js", "styles": []any{}, "sharedStyles": []any{}, "origins": origins, "sdk": []any{}}})
}

func placementManifest(key, version string, dependencies []map[string]any) []byte {
	return manifestBytes(map[string]any{"formatVersion": 1, "kind": "placement", "key": key, "name": key, "version": version,
		"engineApi": "website-runtime-api/v1", "dependencies": dependencies,
		"slots": []string{"main"}, "arguments": map[string]any{}, "dataInputs": []any{},
		"runtime": map[string]any{"abi": "static-lifecycle", "entry": "assets/app.js", "styles": []any{}, "sharedStyles": []any{}, "origins": []any{}, "sdk": []any{}}})
}

func providerDependency(featureKey, versionRange, apiVersion string, exports ...string) map[string]any {
	return map[string]any{"featureKey": featureKey, "range": versionRange, "apiVersion": apiVersion, "exports": exports}
}

func putFeatureProvider(t *testing.T, store *memoryStore, key, version string, manifest []byte) {
	t.Helper()
	putFeaturePackage(t, store, key, version, manifest)
}

func putFeaturePlacement(t *testing.T, store *memoryStore, key, version string, manifest []byte) {
	t.Helper()
	putFeaturePackage(t, store, key, version, manifest)
}

func putFeaturePackage(t *testing.T, store *memoryStore, key, version string, manifest []byte) {
	t.Helper()
	fileID := uuid.NewString()
	fileSetID := uuid.NewString()
	sum := sha256.Sum256(append(append([]byte(nil), manifest...), []byte(version)...))
	digest := hex.EncodeToString(sum[:])
	payload, err := json.Marshal(map[string]any{"record_type": "feature_version", "feature_id": key, "version": version,
		"manifest": manifest, "file_set_id": fileSetID, "files": map[string]string{"assets/app.js": fileID},
		"digest": digest, "artifact_size": len(manifest), "state": "ready", "created_at": time.Unix(1, 0).UTC()})
	if err != nil {
		t.Fatal(err)
	}
	index, err := json.Marshal(map[string]any{"record_type": "feature_version", "feature_id": key, "version": version, "state": "ready"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Batch(context.Background(), []recorddata.RecordMutation{{Key: websiterepo.FeatureVersionKey(key, version), ExpectedRevision: 0,
		Value: &recorddata.RecordValue{Payload: payload, PayloadVersion: 1, IndexData: index}}}); err != nil {
		t.Fatal(err)
	}
}

func manifestBytes(value map[string]any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}
