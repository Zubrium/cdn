package application

import (
	"context"
	"encoding/json"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	tree "github.com/Zubrium/cdn/engines/website/domain/featuretree"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
)

// PlanFeatureUpgrade validates a proposed change without creating a snapshot.
// A prospective parent is used only for review. Apply requires a real pinned
// parent snapshot and revalidates the complete tree.
func (s *Service) PlanFeatureUpgrade(ctx context.Context, r shop.UpgradeRequest) (shop.UpgradePlan, error) {
	if e := s.requireLevel(ctx, platform.AccessLevelRead); e != nil {
		return shop.UpgradePlan{}, e
	}
	snapshot, _, err := s.upgradeBase(ctx, r)
	if err != nil {
		return shop.UpgradePlan{}, err
	}
	var old wire.PageConfig
	if snapshot.Payload == nil {
		return shop.UpgradePlan{}, websiteapi.ErrConflict
	}
	old, ok, err := decodeFeaturePage(snapshot.Payload.Config)
	if err != nil || !ok {
		return shop.UpgradePlan{}, websiteapi.ErrConflict
	}
	encoded, _ := json.Marshal(old)
	var proposed wire.PageConfig
	if json.Unmarshal(encoded, &proposed) != nil {
		return shop.UpgradePlan{}, websiteapi.ErrUnavailable
	}
	plan := shop.UpgradePlan{Request: r, Original: old}
	target, err := s.GetFeatureVersion(ctx, r.Key, r.Version)
	if err != nil || target.Digest != r.Digest || target.State != "ready" {
		return plan, websiteapi.ErrConflict
	}
	var parent *wire.PageConfig
	inherited := map[string]bool{}
	if old.Inheritance != nil {
		original, err := s.pinnedParentConfig(ctx, old)
		if err != nil || original == nil {
			return plan, websiteapi.ErrConflict
		}
		for _, p := range original.Tree.Placements {
			inherited[p.ID] = true
		}
		if r.ParentCandidate != nil {
			if r.ParentCandidate.Page.ID != old.Inheritance.Parent.PageID {
				return plan, websiteapi.ErrInvalid
			}
			parent = r.ParentCandidate
			plan.ParentPageID = old.Inheritance.Parent.PageID
		}
		if r.ParentPin != nil {
			if r.ParentCandidate != nil || r.ParentPin.PageID != old.Inheritance.Parent.PageID {
				return plan, websiteapi.ErrInvalid
			}
			page, _, e := s.loadPage(ctx, r.ParentPin.PageID)
			if e != nil || page.LatestSnapshotID != r.ParentPin.SnapshotID {
				return plan, websiteapi.ErrConflict
			}
			next := *old.Inheritance
			next.Parent = *r.ParentPin
			proposed.Inheritance = &next
			parent, e = s.pinnedParentConfig(ctx, proposed)
			if e != nil || parent == nil {
				return plan, websiteapi.ErrConflict
			}
			plan.ParentPageID = old.Inheritance.Parent.PageID
		}
	} else if r.ParentPin != nil || r.ParentCandidate != nil {
		return plan, websiteapi.ErrInvalid
	}
	changed := false
	for i, p := range proposed.Tree.Placements {
		if p.Feature.Key != r.Key || p.Feature.Version == r.Version {
			continue
		}
		if inherited[p.ID] {
			plan.ParentPageID = old.Inheritance.Parent.PageID
			continue
		}
		proposed.Tree.Placements[i].Feature = wire.Pin{Key: r.Key, Version: r.Version, Digest: r.Digest}
		if proposed.Inheritance != nil {
			for j := range proposed.Inheritance.Edits.Inserts {
				if proposed.Inheritance.Edits.Inserts[j].Placement.ID == p.ID {
					proposed.Inheritance.Edits.Inserts[j].Placement = proposed.Tree.Placements[i]
				}
			}
		}
		changed = true
	}
	var composition struct {
		Composition *wire.Capabilities `json:"composition"`
	}
	if json.Unmarshal(target.Manifest, &composition) != nil || composition.Composition == nil {
		return plan, websiteapi.ErrUnavailable
	}
	for i, p := range proposed.DependencyLock {
		if p.Key == r.Key && p.Version != r.Version {
			if composition.Composition.LibraryAPI == "" {
				return plan, websiteapi.ErrConflict
			}
			proposed.DependencyLock[i] = wire.LibraryPin{Key: r.Key, Version: r.Version, Digest: r.Digest, APIVersion: composition.Composition.LibraryAPI}
			changed = true
		}
	}
	if parent != nil {
		catalog := &pinnedTreeCatalog{ctx: ctx, store: s.store, cache: make(map[wire.Pin]wire.Capabilities)}
		materialized, e := tree.Materialize(parent.Tree, proposed.Inheritance.Edits, catalog, tree.Limits{MaxNodes: wire.MaxPlacements, MaxDepth: wire.MaxDepth})
		if e != nil {
			plan.Proposed = proposed
			plan.Error = "parent_materialization"
			return plan, nil
		}
		proposed.Tree = materialized
		changed = true
	}
	if r.Candidate != nil {
		proposed = *r.Candidate
		changed = true
	}
	plan.Proposed = proposed
	if !changed {
		plan.Error = "no_local_change"
		return plan, nil
	}
	if err = s.validateUpgradeCandidate(ctx, old, proposed, r, parent); err != nil {
		plan.Error = "candidate_invalid"
		return plan, nil
	}
	plan.Valid = true
	return plan, nil
}

func (s *Service) upgradeBase(ctx context.Context, r shop.UpgradeRequest) (websiteapi.Snapshot, int64, error) {
	if r.PageID == "" || r.SnapshotID == "" || r.Revision < 1 || r.Key == "" || r.Version == "" || r.Digest == "" {
		return websiteapi.Snapshot{}, 0, websiteapi.ErrInvalid
	}
	page, _, e := s.loadPage(ctx, r.PageID)
	if e != nil {
		return websiteapi.Snapshot{}, 0, e
	}
	if page.LifecycleState != "active" || page.LatestSnapshotID != r.SnapshotID {
		return websiteapi.Snapshot{}, 0, websiteapi.ErrConflict
	}
	snap, record, e := s.snapshotInPage(ctx, r.PageID, r.SnapshotID)
	if e != nil {
		return snap, 0, e
	}
	if snap.State != "ready" || record.Revision != r.Revision {
		return snap, 0, websiteapi.ErrConflict
	}
	return snap, record.Revision, nil
}
func (s *Service) validateUpgradeCandidate(ctx context.Context, old, next wire.PageConfig, r shop.UpgradeRequest, parent *wire.PageConfig) error {
	if old.Page != next.Page || old.FormatVersion != next.FormatVersion {
		return websiteapi.ErrConflict
	}
	if r.ParentPin == nil {
		if (old.Inheritance == nil) != (next.Inheritance == nil) ||
			(old.Inheritance != nil && old.Inheritance.Parent != next.Inheritance.Parent) {
			return websiteapi.ErrConflict
		}
	} else {
		if old.Inheritance == nil || next.Inheritance == nil || next.Inheritance.Parent != *r.ParentPin ||
			old.Inheritance.Parent.PageID != r.ParentPin.PageID {
			return websiteapi.ErrConflict
		}
	}
	oldPins := map[string]wire.Pin{}
	for _, p := range old.Tree.Placements {
		oldPins[p.ID] = p.Feature
	}
	if len(oldPins) != len(next.Tree.Placements) {
		return websiteapi.ErrConflict
	}
	for _, p := range next.Tree.Placements {
		before, ok := oldPins[p.ID]
		if !ok {
			return websiteapi.ErrConflict
		}
		delete(oldPins, p.ID)
		if p.Feature != before && (before.Key != r.Key || p.Feature.Key != r.Key || p.Feature.Version != r.Version || p.Feature.Digest != r.Digest) {
			return websiteapi.ErrConflict
		}
	}
	oldLocks := map[string]wire.LibraryPin{}
	for _, p := range old.DependencyLock {
		oldLocks[p.Key] = p
	}
	for _, p := range next.DependencyLock {
		if previous, ok := oldLocks[p.Key]; ok && p != previous && p.Key != r.Key {
			return websiteapi.ErrConflict
		}
		if p.Key == r.Key && (p.Version != r.Version || p.Digest != r.Digest) {
			return websiteapi.ErrConflict
		}
	}
	catalog := &pinnedTreeCatalog{ctx: ctx, store: s.store, cache: make(map[wire.Pin]wire.Capabilities)}
	limits := tree.Limits{MaxNodes: wire.MaxPlacements, MaxDepth: wire.MaxDepth}
	if tree.Validate(next.Tree, catalog, limits) != nil {
		return websiteapi.ErrInvalid
	}
	if e := s.validateTreeValues(ctx, next, catalog); e != nil {
		return e
	}
	if parent != nil {
		if next.Inheritance == nil {
			return websiteapi.ErrConflict
		}
		effective, e := tree.Materialize(parent.Tree, next.Inheritance.Edits, catalog, limits)
		if e != nil || !equalFeatureTrees(effective, next.Tree) {
			return websiteapi.ErrConflict
		}
	} else if e := s.validateFeaturePage(ctx, next); e != nil {
		return e
	}
	return validatePinnedFeatureLibraries(ctx, s.store, next)
}

func (s *Service) ApplyFeatureUpgrade(ctx context.Context, in shop.UpgradeApplyRequest) (websiteapi.Snapshot, error) {
	if e := s.requireLevel(ctx, platform.AccessLevelWrite); e != nil {
		return websiteapi.Snapshot{}, e
	}
	r := in.Request
	if r.Candidate == nil || r.ParentCandidate != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	// Reconcile a lost acknowledgement before checking the current page head.
	// The receipt fingerprint includes the exact proposed configuration.
	base, _, e := s.snapshotInPage(ctx, r.PageID, r.SnapshotID)
	if e != nil {
		return websiteapi.Snapshot{}, e
	}
	if base.Payload == nil || !snapshotIdempotencyKeyPattern.MatchString(in.IdempotencyKey) {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	config, e := json.Marshal(r.Candidate)
	if e != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	receiptPayload := *base.Payload
	receiptPayload.Config = config
	create := websiteapi.CreateSnapshotRequest{PageID: r.PageID, ParentID: r.SnapshotID, Name: r.Candidate.Page.Name,
		ExpectedRevision: r.Revision, IdempotencyKey: in.IdempotencyKey, Payload: receiptPayload}
	fingerprint, e := snapshotCreateFingerprint(create)
	if e != nil {
		return websiteapi.Snapshot{}, e
	}
	if existing, found, e := s.readSnapshotCreateReceipt(ctx, r.PageID, in.IdempotencyKey, fingerprint); e != nil {
		return websiteapi.Snapshot{}, e
	} else if found {
		return existing, nil
	}
	plan, e := s.PlanFeatureUpgrade(ctx, r)
	if e != nil {
		return websiteapi.Snapshot{}, e
	}
	if !plan.Valid {
		return websiteapi.Snapshot{}, websiteapi.ErrConflict
	}
	snap, _, e := s.upgradeBase(ctx, r)
	if e != nil {
		return websiteapi.Snapshot{}, e
	}
	cfg, e := json.Marshal(plan.Proposed)
	if e != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	payload := *snap.Payload
	payload.Config = cfg
	return s.createSnapshot(ctx, websiteapi.CreateSnapshotRequest{PageID: r.PageID, ParentID: r.SnapshotID, Name: plan.Proposed.Page.Name, ExpectedRevision: r.Revision, IdempotencyKey: in.IdempotencyKey, Payload: payload}, true)
}
