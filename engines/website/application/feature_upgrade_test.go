package application

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
)

// Install an immutable second version of a real validated document manifest.
func TestShopUpgradeReviewApplyAndReplay(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	old := seedTreeDocument(t, store)
	original := store.records[websiterepo.FeatureVersionKey(old.Key, old.Version)]
	var build featureVersionRecord
	if err := json.Unmarshal(original.Payload, &build); err != nil {
		t.Fatal(err)
	}
	target := wire.Pin{Key: old.Key, Version: "2.0.0", Digest: strings.Repeat("b", 64)}
	build.Version, build.Digest, build.CreatedAt = target.Version, target.Digest, time.Now().UTC()
	build.Manifest = []byte(strings.Replace(string(build.Manifest), `"version":"1.0.0"`, `"version":"2.0.0"`, 1))
	payload, _ := json.Marshal(build)
	index, _ := json.Marshal(map[string]string{"record_type": "feature_version", "feature_id": target.Key, "version": target.Version, "state": importStateReady})
	store.records[websiterepo.FeatureVersionKey(target.Key, target.Version)] = recorddata.Record{Payload: payload, IndexData: index, PayloadVersion: importPayloadVersion, Revision: 1}
	config := wire.PageConfig{FormatVersion: wire.PageFormatVersion, Tree: wire.Tree{Placements: []wire.Placement{{
		ID: "root", Feature: old, Mode: wire.Prerender, Arguments: json.RawMessage(`{}`), Bindings: json.RawMessage(`{}`),
		Policy: wire.Policy{InsertSlots: []string{}, ArgumentPaths: []string{}, BindingPaths: []string{}},
	}}}}
	config.Page.Name = "Upgrade"
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Upgrade", FeatureConfig: &config, IdempotencyKey: "shop-test-page-0001"})
	if err != nil {
		t.Fatal(err)
	}
	snap, rec, err := service.snapshotInPage(ctx, page.ID, page.LatestSnapshotID)
	if err != nil || snap.State != "ready" {
		t.Fatalf("snapshot: %v", err)
	}
	req := shop.UpgradeRequest{PageID: page.ID, SnapshotID: snap.ID, Revision: rec.Revision, Key: target.Key, Version: target.Version, Digest: target.Digest}
	writes := store.writes
	plan, err := service.PlanFeatureUpgrade(ctx, req)
	if err != nil || !plan.Valid || plan.Proposed.Tree.Placements[0].Feature != target || store.writes != writes {
		t.Fatalf("plan valid=%v error=%s err=%v writes=%d", plan.Valid, plan.Error, err, store.writes-writes)
	}
	invalid := plan.Proposed
	invalid.Tree.Placements = append([]wire.Placement(nil), invalid.Tree.Placements...)
	invalid.Tree.Placements[0].ID = "changed"
	req.Candidate = &invalid
	bad, err := service.PlanFeatureUpgrade(ctx, req)
	if err != nil || bad.Valid {
		t.Fatalf("accepted changed placement ID: %+v %v", bad, err)
	}
	req.Candidate = &plan.Proposed
	apply := shop.UpgradeApplyRequest{Request: req, IdempotencyKey: "shop-upgrade-test-0001"}
	created, err := service.ApplyFeatureUpgrade(ctx, apply)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.ApplyFeatureUpgrade(ctx, apply)
	if err != nil || replay.ID != created.ID {
		t.Fatalf("replay: %s %s %v", created.ID, replay.ID, err)
	}
	apply.IdempotencyKey = "shop-upgrade-test-0002"
	if _, err = service.ApplyFeatureUpgrade(ctx, apply); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale head: %v", err)
	}
}
