//go:build full && !devfixtures && !router

package composition

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
	platform "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

func TestShopFileRequestKeyIsStableUUID(t *testing.T) {
	first := shopFileRequestKey("import-a")
	id, err := uuid.Parse(first)
	if err != nil || id.Version() != 5 || id == uuid.Nil || first != shopFileRequestKey("import-a") || first == shopFileRequestKey("import-b") {
		t.Fatalf("invalid or unstable file request key: %s %v", first, err)
	}
}

func TestShopBusHasScopedHandlers(t *testing.T) {
	core := &coreComponent{}
	core.config.Scales.Bus.MaxInFlight = 8
	dispatcher, err := newShopBus(core)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, err = contracts.Call(ctx, bus.NewModuleDispatcher(dispatcher, "admin.shop"), shop.SourceOperation(), shop.SourceRequest{ID: "x"})
	if !errors.Is(err, bus.ErrOperationNotAllowedForModule) {
		t.Fatalf("admin accessed internal operation: %v", err)
	}
	_, err = contracts.Call(ctx, bus.NewModuleDispatcher(dispatcher, "composition.shop"), shop.SourceOperation(), shop.SourceRequest{ID: "x"})
	if !errors.Is(err, shop.ErrUnavailable) {
		t.Fatalf("internal handler not registered: %v", err)
	}
}

func TestShopPreviewFindsDirectAndTransitivePins(t *testing.T) {
	cfg := featuretree.PageConfig{Tree: featuretree.Tree{Placements: []featuretree.Placement{{Feature: featuretree.Pin{Key: "document", Version: "1.0.0"}}}},
		DependencyLock: []featuretree.LibraryPin{{Key: "button", Version: "1.2.0", Digest: strings.Repeat("a", 64)}}}
	feature := func(key, version string) shopmanifest.AssetFeature {
		return shopmanifest.AssetFeature{Feature: shopmanifest.Feature{Key: key, Version: version}}
	}
	for _, test := range []struct {
		key, version string
		want         bool
	}{
		{"document", "1.1.0", true}, {"button", "1.3.0", true}, {"button", "1.2.0", false},
		{"button", "1.0.0", false}, {"other", "2.0.0", false}, {"button", "invalid", false},
	} {
		if got := usesOlderFeature(cfg, feature(test.key, test.version)); got != test.want {
			t.Errorf("%s %s: %v", test.key, test.version, got)
		}
	}
}

func TestShopCoreAccessScopes(t *testing.T) {
	selected := map[string]struct{}{"engine.shop": {}, "admin.shop": {}}
	descriptors := []contracts.ComponentDescriptor{{ID: "engine.shop", AccessGroups: []string{"features"}}}
	groups := map[string]platform.AccessLevel{"features": platform.AccessLevelWrite, "coordinator": platform.AccessLevelWrite}
	scopes := moduleCoreAccessGroups(descriptors, selected, groups, "coordinator", nil)
	contains := func(values []string, want string) bool {
		for _, v := range values {
			if v == want {
				return true
			}
		}
		return false
	}
	if !contains(scopes["admin.shop"], "features") || !contains(scopes["engine.shop"], "features") || !contains(scopes["engine.shop"], "coordinator") || contains(scopes["admin.shop"], "coordinator") {
		t.Fatalf("invalid scopes: %+v", scopes)
	}
}

func TestShopUpdateCursorAndStableChannel(t *testing.T) {
	ctx := context.Background()
	ops := []contracts.Key{shop.SourceOperation().Key, shop.ReleasesOperation().Key, shop.PolicyLookupOperation().Key, shop.WebsiteVersionsOperation().Key}
	d, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 8}, ops...)
	if err != nil {
		t.Fatal(err)
	}
	installed := map[string]string{"a": "1.0.0", "b": "1.0.0", "c": "1.0.0"}
	features := func(key, version string) shopmanifest.AssetFeature {
		return shopmanifest.AssetFeature{Feature: shopmanifest.Feature{Key: key, Version: version, SHA256: strings.Repeat("a", 64)}}
	}
	releases := []shop.Release{
		{Release: shopmanifest.Release{ID: 1, Features: []shopmanifest.AssetFeature{features("a", "1.0.1"), features("b", "1.0.1"), features("c", "1.0.1")}}},
		{Release: shopmanifest.Release{ID: 2, Prerelease: true, Features: []shopmanifest.AssetFeature{features("a", "1.0.9")}}},
	}
	if err = bus.Register(d, shop.SourceOperation(), func(context.Context, shop.SourceRequest) (shop.Source, error) {
		return shop.Source{ID: "source", Enabled: true, ScanID: "scan"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = bus.Register(d, shop.ReleasesOperation(), func(context.Context, shop.ReleasesRequest) (shop.ReleasesResult, error) {
		return shop.ReleasesResult{Items: releases}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = bus.Register(d, shop.PolicyLookupOperation(), func(_ context.Context, r shop.PolicyLookup) (shop.Policy, error) {
		return shop.Policy{Key: r.Key, Enabled: true, Channel: "stable", MinInclusive: "1.0.0", MaxExclusive: "2.0.0"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = bus.Register(d, shop.WebsiteVersionsOperation(), func(_ context.Context, r shop.WebsiteVersionsRequest) (contracts.AdminWebsiteFeatureVersionPage, error) {
		return contracts.AdminWebsiteFeatureVersionPage{Items: []contracts.AdminWebsiteFeatureVersion{{Version: installed[r.Key], State: "ready"}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = d.Seal(); err != nil {
		t.Fatal(err)
	}
	core := &coreComponent{}
	core.config.Coordinator.MaxChildrenPerTask = 2
	core.config.Coordinator.MaxAttempts = 3
	h := shopTaskHandler{core: core}
	payload := shop.WorkflowPayload{Action: "updates", SourceID: "source", ScanID: "scan"}
	for i, key := range []string{"a", "b", "c"} {
		out, e := h.updates(ctx, d, payload)
		if e != nil {
			t.Fatal(e)
		}
		var task shop.WorkflowPayload
		if e = json.Unmarshal(out.Children[0].Payload, &task); e != nil {
			t.Fatal(e)
		}
		if task.Key != key || task.Version != "1.0.1" || !task.Preview {
			t.Fatalf("step %d: %+v", i, task)
		}
		installed[key] = "1.0.1"
		if i < 2 {
			if len(out.Children) != 2 {
				t.Fatalf("missing continuation: %+v", out)
			}
			if e = json.Unmarshal(out.Children[1].Payload, &payload); e != nil {
				t.Fatal(e)
			}
		} else if len(out.Children) != 1 {
			t.Fatalf("unexpected continuation: %+v", out)
		}
	}
}

func TestShopApplyStartsForkAndWaitsForReady(t *testing.T) {
	ctx := context.Background()
	ops := []contracts.Key{shop.ProposalOperation().Key, shop.SaveProposalOperation().Key, shop.UpgradeApplyOperation().Key, shop.WebsiteSnapshotOperation().Key}
	d, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 8}, ops...)
	if err != nil {
		t.Fatal(err)
	}
	proposal := shop.Proposal{ID: "proposal", PageID: "page", State: "review", Revision: 1}
	proposal.Plan.Request = shop.UpgradeRequest{PageID: "page", SnapshotID: "old", Revision: 1}
	proposal.Plan.Proposed.FormatVersion = 4
	if err = bus.Register(d, shop.ProposalOperation(), func(context.Context, shop.ProposalRequest) (shop.Proposal, error) { return proposal, nil }); err != nil {
		t.Fatal(err)
	}
	if err = bus.Register(d, shop.SaveProposalOperation(), func(_ context.Context, r shop.SaveProposalRequest) (shop.Proposal, error) {
		if r.Revision != proposal.Revision {
			return shop.Proposal{}, shop.ErrConflict
		}
		proposal = r.Proposal
		proposal.Revision++
		return proposal, nil
	}); err != nil {
		t.Fatal(err)
	}
	applies := 0
	if err = bus.Register(d, shop.UpgradeApplyOperation(), func(context.Context, shop.UpgradeApplyRequest) (contracts.AdminWebsiteSnapshot, error) {
		applies++
		return contracts.AdminWebsiteSnapshot{ID: "new", ParentID: "old", Revision: 1, State: "provisioning"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	state := "provisioning"
	if err = bus.Register(d, shop.WebsiteSnapshotOperation(), func(context.Context, shop.WebsiteJobRequest) (contracts.AdminWebsiteSnapshot, error) {
		return contracts.AdminWebsiteSnapshot{ID: "new", ParentID: "old", Revision: 2, State: state}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = d.Seal(); err != nil {
		t.Fatal(err)
	}
	coreBus, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 8}, contracts.WorkflowStartOperation().Key)
	if err != nil {
		t.Fatal(err)
	}
	forks := 0
	if err = bus.Register(coreBus, contracts.WorkflowStartOperation(), func(c context.Context, r contracts.WorkflowStartRequest) (contracts.WorkflowStartResponse, error) {
		if bus.ModuleIDFromContext(c) != "engine.website" || r.Input.OperationID != "snapshot.fork.start" {
			t.Fatal("incorrect fork owner or operation")
		}
		var payload contracts.AdminWebsiteSnapshotForkWorkflowPayload
		if e := json.Unmarshal(r.Input.Payload, &payload); e != nil || payload.SourceSnapshotID != "old" || payload.TargetSnapshotID != "new" || payload.TargetSnapshotRevision != 1 {
			t.Fatalf("fork payload: %+v %v", payload, e)
		}
		forks++
		return contracts.WorkflowStartResponse{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = coreBus.Seal(); err != nil {
		t.Fatal(err)
	}
	core := &coreComponent{dispatcher: coreBus}
	core.config.Shop.MaxImportPolls = 5
	h := shopTaskHandler{core: core}
	payload := shop.WorkflowPayload{Action: "apply", ProposalIDs: []string{"proposal"}}
	out, err := h.applyProposals(ctx, d, payload)
	if err != nil || len(out.Children) != 1 || proposal.State != "saving" || forks != 1 || applies != 1 {
		t.Fatalf("pending: %+v %+v %v", out, proposal, err)
	}
	state = "ready"
	if err = json.Unmarshal(out.Children[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	out, err = h.applyProposals(ctx, d, payload)
	if err != nil || len(out.Children) != 0 || proposal.State != "saved" || proposal.CreatedSnapshotRevision != 2 || forks != 1 || applies != 1 {
		t.Fatalf("ready: %+v %+v %v", out, proposal, err)
	}
}
