//go:build full && !devfixtures && !router

package composition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	shopapp "github.com/Zubrium/cdn/engines/shop/application"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
)

type reviewPage struct {
	page     contracts.AdminWebsitePage
	snapshot contracts.AdminWebsiteSnapshot
	config   featuretree.PageConfig
}

func (h shopTaskHandler) preview(ctx context.Context, d contracts.Dispatcher, p shop.WorkflowPayload) (contracts.OperationOutcome, error) {
	item, e := contracts.Call(ctx, d, shop.ImportOperation(), shop.ImportRequest{ID: p.ImportID})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	if item.State != "ready" {
		return contracts.OperationOutcome{}, shop.ErrConflict
	}
	pages := map[string]reviewPage{}
	cursor := ""
	seen := map[string]bool{}
	count := 0
	limit := h.core.config.Core.ModuleData.MaxPageSize
	if limit > 100 {
		limit = 100
	}
	for {
		page, e := contracts.Call(ctx, d, shop.WebsitePagesOperation(), shop.WebsitePageListRequest{Cursor: cursor, Limit: limit})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		count += len(page.Items)
		if count > h.core.config.Shop.MaxPreviewPages {
			return contracts.OperationOutcome{}, shop.ErrUnavailable
		}
		for _, pg := range page.Items {
			if pg.LifecycleState != "active" || pg.LatestSnapshotState != "ready" {
				continue
			}
			snap, e := contracts.Call(ctx, d, shop.WebsiteSnapshotOperation(), shop.WebsiteJobRequest{ID: pg.LatestSnapshotID})
			if e != nil {
				return contracts.OperationOutcome{}, e
			}
			if snap.Payload == nil {
				return contracts.OperationOutcome{}, shop.ErrUnavailable
			}
			var cfg featuretree.PageConfig
			if json.Unmarshal(snap.Payload.Config, &cfg) != nil || cfg.FormatVersion != featuretree.PageFormatVersion {
				return contracts.OperationOutcome{}, shop.ErrUnavailable
			}
			if usesOlderFeature(cfg, item.Feature) {
				pages[pg.ID] = reviewPage{pg, snap, cfg}
			}
		}
		if page.NextCursor == "" {
			break
		}
		if seen[page.NextCursor] {
			return contracts.OperationOutcome{}, shop.ErrUnavailable
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	ids := make([]string, 0, len(pages))
	for id := range pages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	visiting := map[string]bool{}
	done := map[string]shop.Proposal{}
	var visit func(string) error
	visit = func(id string) error {
		if _, ok := done[id]; ok {
			return nil
		}
		if visiting[id] {
			return shop.ErrConflict
		}
		visiting[id] = true
		pg := pages[id]
		parentID := ""
		var parent *shop.Proposal
		if pg.config.Inheritance != nil {
			pin := pg.config.Inheritance.Parent
			if _, ok := pages[pin.PageID]; ok {
				if e := visit(pin.PageID); e != nil {
					return e
				}
				v := done[pin.PageID]
				parent = &v
				parentID = v.ID
			}
		}
		proposalID := shopapp.ProposalKey(item.ID, id)
		old, e := contracts.Call(ctx, d, shop.ProposalOperation(), shop.ProposalRequest{ID: proposalID})
		if e == nil {
			done[id] = old
			delete(visiting, id)
			return nil
		}
		if !errors.Is(e, shop.ErrNotFound) {
			return e
		}
		req := shop.UpgradeRequest{PageID: id, SnapshotID: pg.snapshot.ID, Revision: pg.snapshot.Revision, Key: item.Feature.Key, Version: item.Feature.Version, Digest: item.Feature.SHA256}
		proposal := shop.Proposal{ID: proposalID, ImportID: item.ID, PageID: id, ParentID: parentID, State: "review"}
		if parent != nil {
			if parent.State != "review" || pg.config.Inheritance.Parent.SnapshotID != parent.Plan.Request.SnapshotID {
				proposal.State = "blocked"
				proposal.Error = "parent_conflict"
			} else {
				req.ParentCandidate = &parent.Plan.Proposed
			}
		}
		if proposal.State == "review" {
			plan, e := contracts.Call(ctx, d, shop.UpgradePlanOperation(), req)
			if e != nil {
				return e
			}
			plan.Request.ParentCandidate = nil
			proposal.Plan = plan
			if !plan.Valid {
				proposal.State = "invalid"
				proposal.Error = plan.Error
			}
		} else {
			req.ParentCandidate = nil
			proposal.Plan.Request = req
			proposal.Plan.Original = pg.config
			proposal.Plan.Proposed = pg.config
		}
		saved, e := contracts.Call(ctx, d, shop.SaveProposalOperation(), shop.SaveProposalRequest{Proposal: proposal})
		if e != nil {
			return e
		}
		done[id] = saved
		delete(visiting, id)
		return nil
	}
	for _, id := range ids {
		if e := visit(id); e != nil {
			return contracts.OperationOutcome{}, e
		}
	}
	return shopOutcome("preview_ready", nil), nil
}
func usesOlderFeature(c featuretree.PageConfig, f shopmanifest.AssetFeature) bool {
	for _, p := range c.Tree.Placements {
		if p.Feature.Key == f.Key {
			if n, e := shopmanifest.Compare(p.Feature.Version, f.Version); e == nil && n < 0 {
				return true
			}
		}
	}
	for _, p := range c.DependencyLock {
		if p.Key == f.Key {
			if n, e := shopmanifest.Compare(p.Version, f.Version); e == nil && n < 0 {
				return true
			}
		}
	}
	return false
}
func (h shopTaskHandler) validateProposal(ctx context.Context, d contracts.Dispatcher, p shop.WorkflowPayload) (contracts.OperationOutcome, error) {
	if len(p.ProposalIDs) != 1 {
		return contracts.OperationOutcome{}, shop.ErrInvalid
	}
	proposal, e := contracts.Call(ctx, d, shop.ProposalOperation(), shop.ProposalRequest{ID: p.ProposalIDs[0]})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	if proposal.State != "validating" || proposal.Draft == nil {
		return shopOutcome(proposal.State, nil), nil
	}
	req := proposal.Plan.Request
	req.Candidate = proposal.Draft
	if proposal.ParentID != "" {
		parent, e := contracts.Call(ctx, d, shop.ProposalOperation(), shop.ProposalRequest{ID: proposal.ParentID})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		if parent.State != "review" {
			proposal.State = "invalid"
			proposal.Error = "parent_invalid"
		} else {
			req.ParentCandidate = &parent.Plan.Proposed
		}
	}
	if proposal.State == "validating" {
		plan, e := contracts.Call(ctx, d, shop.UpgradePlanOperation(), req)
		if e != nil {
			if !errors.Is(e, websiteapi.ErrConflict) && !errors.Is(e, websiteapi.ErrInvalid) {
				return contracts.OperationOutcome{}, e
			}
			proposal.State = "conflict"
			proposal.Error = "snapshot_changed"
		} else {
			plan.Request.Candidate = nil
			plan.Request.ParentCandidate = nil
			proposal.Plan = plan
			proposal.State = "review"
			if !plan.Valid {
				proposal.State = "invalid"
				proposal.Error = plan.Error
			} else {
				proposal.Error = ""
			}
		}
	}
	proposal.Draft = nil
	_, e = contracts.Call(ctx, d, shop.SaveProposalOperation(), shop.SaveProposalRequest{Proposal: proposal, Revision: proposal.Revision})
	return shopOutcome(proposal.State, nil), e
}
func (h shopTaskHandler) applyProposals(ctx context.Context, d contracts.Dispatcher, p shop.WorkflowPayload) (contracts.OperationOutcome, error) {
	if len(p.ProposalIDs) == 0 {
		return shopOutcome("applied", nil), nil
	}
	// Select a parent before its descendants, regardless of UI selection order.
	selected := map[string]bool{}
	for _, id := range p.ProposalIDs {
		selected[id] = true
	}
	var proposal shop.Proposal
	index := -1
	for i, id := range p.ProposalIDs {
		v, e := contracts.Call(ctx, d, shop.ProposalOperation(), shop.ProposalRequest{ID: id})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		if v.ParentID == "" || !selected[v.ParentID] {
			proposal = v
			index = i
			break
		}
	}
	if index < 0 {
		return contracts.OperationOutcome{}, shop.ErrConflict
	}
	if proposal.State == "review" {
		req := proposal.Plan.Request
		candidate := proposal.Plan.Proposed
		req.Candidate = &candidate
		if proposal.ParentID != "" {
			parent, e := contracts.Call(ctx, d, shop.ProposalOperation(), shop.ProposalRequest{ID: proposal.ParentID})
			if e != nil {
				return contracts.OperationOutcome{}, e
			}
			if parent.State != "saved" || candidate.Inheritance == nil {
				proposal.State = "blocked"
				proposal.Error = "parent_not_saved"
			} else {
				pin := featuretree.ParentPin{PageID: parent.PageID, SnapshotID: parent.CreatedSnapshotID, Revision: parent.CreatedSnapshotRevision}
				inheritance := *candidate.Inheritance
				inheritance.Parent = pin
				candidate.Inheritance = &inheritance
				req.ParentPin = &pin
				req.ParentCandidate = nil
			}
		}
		if proposal.State == "review" {
			snap, e := contracts.Call(ctx, d, shop.UpgradeApplyOperation(), shop.UpgradeApplyRequest{Request: req, IdempotencyKey: "shop-upgrade-" + proposal.ID})
			if e != nil {
				if errors.Is(e, websiteapi.ErrConflict) || errors.Is(e, websiteapi.ErrInvalid) {
					proposal.State = "conflict"
					proposal.Error = "snapshot_changed"
				} else {
					return contracts.OperationOutcome{}, e
				}
			} else {
				// Snapshot creation leaves children provisioning. Start the same
				// durable fork used by the Website HTTP adapter. Replaying after
				// a lost acknowledgement reuses the snapshot and workflow key.
				if snap.State == "provisioning" {
					payload, err := json.Marshal(contracts.AdminWebsiteSnapshotForkWorkflowPayload{
						SourceSnapshotID: snap.ParentID, TargetSnapshotID: snap.ID, TargetSnapshotRevision: snap.Revision,
					})
					if err != nil {
						return contracts.OperationOutcome{}, err
					}
					_, err = contracts.CallWorkflowStart(ctx, bus.NewModuleDispatcher(h.core.dispatcher, "engine.website"), contracts.WorkflowStartInput{
						OperationID: websiteworkflow.ForkOperationID, ContractVersion: 1,
						IdempotencyKey: "shop-snapshot-fork/" + snap.ID, Payload: payload,
					})
					if err != nil {
						return contracts.OperationOutcome{}, err
					}
				} else if snap.State != "ready" {
					return contracts.OperationOutcome{}, shop.ErrConflict
				}
				proposal.State = "saving"
				proposal.CreatedSnapshotID = snap.ID
			}
		}
		var e error
		proposal, e = contracts.Call(ctx, d, shop.SaveProposalOperation(), shop.SaveProposalRequest{Proposal: proposal, Revision: proposal.Revision})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
	}
	if proposal.State == "saving" {
		snap, e := contracts.Call(ctx, d, shop.WebsiteSnapshotOperation(), shop.WebsiteJobRequest{ID: proposal.CreatedSnapshotID})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		if snap.State == "ready" {
			proposal.State = "saved"
			proposal.CreatedSnapshotRevision = snap.Revision
		} else if snap.State == "failed" {
			proposal.State = "failed"
			proposal.Error = "snapshot_failed"
		} else {
			if p.Poll >= h.core.config.Shop.MaxImportPolls {
				return contracts.OperationOutcome{}, shop.ErrUnavailable
			}
			p.Poll++
			child, e := h.child(p, fmt.Sprintf("apply-wait/%s/%d", proposal.ID, p.Poll), time.Now().UTC().Add(h.core.config.Shop.PollTick))
			if e != nil {
				return contracts.OperationOutcome{}, e
			}
			return shopOutcome("saving", []contracts.OperationTaskChild{child}), nil
		}
		_, e = contracts.Call(ctx, d, shop.SaveProposalOperation(), shop.SaveProposalRequest{Proposal: proposal, Revision: proposal.Revision})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
	}
	remaining := append([]string(nil), p.ProposalIDs[:index]...)
	remaining = append(remaining, p.ProposalIDs[index+1:]...)
	if len(remaining) == 0 {
		return shopOutcome("applied", nil), nil
	}
	child, e := h.child(shop.WorkflowPayload{Action: "apply", ProposalIDs: remaining}, "apply-next/"+proposal.ID, time.Time{})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	return shopOutcome(proposal.State, []contracts.OperationTaskChild{child}), nil
}
