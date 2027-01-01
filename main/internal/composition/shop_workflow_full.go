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
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
	githubworker "github.com/Zubrium/cdn/workers/github"
	"github.com/google/uuid"
)

type shopTaskHandler struct{ core *coreComponent }

func (h shopTaskHandler) Execute(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
	p, e := contracts.DecodePayload[shop.WorkflowPayload](task.Payload)
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	if h.core == nil || h.core.shopBus == nil || task.WorkflowID == "" {
		return contracts.OperationOutcome{}, shop.ErrUnavailable
	}
	d := bus.NewModuleDispatcher(h.core.shopBus, "composition.shop")
	switch p.Action {
	case "check":
		src, e := contracts.Call(ctx, d, shop.SourceOperation(), shop.SourceRequest{ID: p.SourceID})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		if !src.Enabled {
			return shopOutcome("disabled", nil), nil
		}
		if src.ScanID != task.WorkflowID {
			cat, err := contracts.Call(ctx, d, shop.DiscoverOperation(), shop.DiscoverRequest{Source: src.GitHub})
			if err != nil {
				code := "github_unavailable"
				switch {
				case errors.Is(err, githubworker.ErrAccess):
					code = "github_access_denied"
				case errors.Is(err, githubworker.ErrRateLimited):
					code = "github_rate_limited"
				case errors.Is(err, githubworker.ErrInvalid):
					code = "github_invalid_response"
				}
				if ctx.Err() != nil {
					return contracts.OperationOutcome{}, ctx.Err()
				}
				_, e = contracts.Call(ctx, d, shop.FailedOperation(), shop.FailedRequest{SourceID: src.ID, Revision: src.Revision, Code: code})
				if e != nil {
					return contracts.OperationOutcome{}, e
				}
				return shopOutcome(code, nil), nil
			}
			_, e = contracts.Call(ctx, d, shop.CatalogOperation(), shop.CatalogRequest{SourceID: src.ID, Revision: src.Revision, ScanID: task.WorkflowID, Catalog: cat})
			if e != nil {
				return contracts.OperationOutcome{}, e
			}
		}
		child, e := h.child(shop.WorkflowPayload{Action: "updates", SourceID: p.SourceID, ScanID: task.WorkflowID}, "updates/"+task.WorkflowID, time.Time{})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		return shopOutcome("checked", []contracts.OperationTaskChild{child}), nil
	case "preview":
		return h.preview(ctx, d, p)
	case "validate":
		return h.validateProposal(ctx, d, p)
	case "apply":
		return h.applyProposals(ctx, d, p)
	case "updates":
		return h.updates(ctx, d, p)
	case "import":
		return h.importFeature(ctx, d, p)
	case "poll":
		return h.poll(ctx, d, p)
	default:
		return contracts.OperationOutcome{}, contracts.ErrInvalidOperation
	}
}
func shopOutcome(state string, children []contracts.OperationTaskChild) contracts.OperationOutcome {
	b, _ := json.Marshal(map[string]string{"state": state})
	return contracts.OperationOutcome{Result: b, Children: children}
}
func (h shopTaskHandler) child(p shop.WorkflowPayload, key string, at time.Time) (contracts.OperationTaskChild, error) {
	b, e := json.Marshal(p)
	if e != nil {
		return contracts.OperationTaskChild{}, e
	}
	return contracts.OperationTaskChild{OperationID: shopWorkflowID, Version: 1, EmissionKey: key, Payload: b, MaxAttempts: h.core.config.Coordinator.MaxAttempts, AvailableAt: at}, nil
}

type updateCandidate struct {
	release    int64
	feature    shopmanifest.AssetFeature
	prerelease bool
}

func (h shopTaskHandler) updates(ctx context.Context, d contracts.Dispatcher, p shop.WorkflowPayload) (contracts.OperationOutcome, error) {
	src, e := contracts.Call(ctx, d, shop.SourceOperation(), shop.SourceRequest{ID: p.SourceID})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	if !src.Enabled || src.ScanID != p.ScanID {
		return shopOutcome("superseded", nil), nil
	}
	byKey := map[string][]updateCandidate{}
	cursor := ""
	for {
		page, e := contracts.Call(ctx, d, shop.ReleasesOperation(), shop.ReleasesRequest{SourceID: p.SourceID, Cursor: cursor, Limit: 100})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		for _, rel := range page.Items {
			for _, f := range rel.Features {
				if rel.Blocked[f.Key+"@"+f.Version] != "" {
					continue
				}
				byKey[f.Key] = append(byKey[f.Key], updateCandidate{release: rel.ID, feature: f, prerelease: rel.Prerelease})
			}
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor {
			return contracts.OperationOutcome{}, shop.ErrUnavailable
		}
		cursor = page.NextCursor
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var selected []updateCandidate
	for _, k := range keys {
		if k <= p.AfterKey {
			continue
		}
		policy, e := contracts.Call(ctx, d, shop.PolicyLookupOperation(), shop.PolicyLookup{Key: k})
		if errors.Is(e, shop.ErrNotFound) {
			continue
		}
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		if !policy.Enabled {
			continue
		}
		installed := ""
		cursor := ""
		for {
			page, e := contracts.Call(ctx, d, shop.WebsiteVersionsOperation(), shop.WebsiteVersionsRequest{Key: k, Cursor: cursor, Limit: 100})
			if e != nil {
				return contracts.OperationOutcome{}, e
			}
			for _, v := range page.Items {
				if v.State != "ready" {
					continue
				}
				if installed == "" {
					installed = v.Version
					continue
				}
				if cmp, e := shopmanifest.Compare(v.Version, installed); e == nil && cmp > 0 {
					installed = v.Version
				}
			}
			if page.NextCursor == "" {
				break
			}
			if page.NextCursor == cursor {
				return contracts.OperationOutcome{}, shop.ErrUnavailable
			}
			cursor = page.NextCursor
		}
		if installed == "" {
			continue
		}
		var candidates []shopmanifest.AssetFeature
		for _, c := range byKey[k] {
			if c.prerelease && policy.Channel == "stable" {
				continue
			}
			candidates = append(candidates, c.feature)
		}
		best, ok := shopapp.Eligible(policy, installed, candidates)
		if !ok {
			continue
		}
		var pick updateCandidate
		for _, c := range byKey[k] {
			if !(c.prerelease && policy.Channel == "stable") && c.feature.Version == best.Version && c.feature.SHA256 == best.SHA256 && (pick.release == 0 || c.release < pick.release) {
				pick = c
			}
		}
		if pick.release != 0 {
			selected = append(selected, pick)
		}
	}
	max := h.core.config.Coordinator.MaxChildrenPerTask
	if max < 2 {
		return contracts.OperationOutcome{}, shop.ErrUnavailable
	}
	end := len(selected)
	if end > max {
		end = max - 1
	}
	children := []contracts.OperationTaskChild{}
	for _, c := range selected[:end] {
		next := shop.WorkflowPayload{Action: "import", SourceID: p.SourceID, ReleaseID: c.release, Key: c.feature.Key, Version: c.feature.Version, Preview: true}
		child, e := h.child(next, "import/"+shopapp.ImportKey(p.SourceID, c.release, c.feature), time.Time{})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		children = append(children, child)
	}
	if end < len(selected) {
		p.AfterKey = selected[end-1].feature.Key
		child, e := h.child(p, "updates/"+p.ScanID+"/"+p.AfterKey, time.Time{})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		children = append(children, child)
	}
	return shopOutcome("updates_planned", children), nil
}
func (h shopTaskHandler) importFeature(ctx context.Context, d contracts.Dispatcher, p shop.WorkflowPayload) (contracts.OperationOutcome, error) {
	src, e := contracts.Call(ctx, d, shop.SourceOperation(), shop.SourceRequest{ID: p.SourceID})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	rel, e := contracts.Call(ctx, d, shop.ReleaseOperation(), shop.ReleaseRequest{SourceID: p.SourceID, ReleaseID: p.ReleaseID})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	var f shopmanifest.AssetFeature
	found := false
	for _, candidate := range rel.Features {
		if candidate.Key == p.Key && candidate.Version == p.Version && rel.Blocked[p.Key+"@"+p.Version] == "" {
			f = candidate
			found = true
			break
		}
	}
	if !found {
		return contracts.OperationOutcome{}, shop.ErrConflict
	}
	id := shopapp.ImportKey(p.SourceID, p.ReleaseID, f)
	item, e := contracts.Call(ctx, d, shop.ImportOperation(), shop.ImportRequest{ID: id})
	if errors.Is(e, shop.ErrNotFound) {
		item = shop.ImportItem{ID: id, SourceID: p.SourceID, ReleaseID: p.ReleaseID, Feature: f, State: "queued"}
		item, e = contracts.Call(ctx, d, shop.SaveImportOperation(), shop.SaveImportRequest{Item: item})
	}
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	if item.State == "ready" {
		return h.previewChild(item, p.Preview)
	}
	if item.State == "failed" {
		return shopOutcome(item.State, nil), nil
	}
	if item.State == "importing" {
		return h.pollChild(item, 0, p.Preview)
	}
	existing, e := contracts.Call(ctx, d, shop.WebsiteVersionOperation(), shop.WebsiteVersionRequest{Key: f.Key, Version: f.Version})
	if e == nil {
		if existing.Digest != f.SHA256 {
			item.State = "failed"
			item.Error = "immutable_digest_conflict"
		} else if existing.State == "ready" {
			item.State = "ready"
		} else {
			return contracts.OperationOutcome{}, shop.ErrUnavailable
		}
		_, e = contracts.Call(ctx, d, shop.SaveImportOperation(), shop.SaveImportRequest{Item: item, Revision: item.Revision})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
		if item.State == "ready" {
			return h.previewChild(item, p.Preview)
		}
		return shopOutcome(item.State, nil), nil
	}
	if !errors.Is(e, websiteapi.ErrNotFound) {
		return contracts.OperationOutcome{}, e
	}
	if item.State == "queued" {
		result, e := contracts.Call(ctx, d, shop.FetchOperation(), shop.FetchRequest{Source: src.GitHub, ReleaseID: p.ReleaseID, Feature: f, RequestKey: shopFileRequestKey(id)})
		if e != nil {
			if errors.Is(e, githubworker.ErrIntegrity) || errors.Is(e, githubworker.ErrInvalid) {
				item.State = "failed"
				item.Error = "archive_integrity"
				_, save := contracts.Call(ctx, d, shop.SaveImportOperation(), shop.SaveImportRequest{Item: item, Revision: item.Revision})
				if save != nil {
					return contracts.OperationOutcome{}, save
				}
				return shopOutcome("failed", nil), nil
			}
			return contracts.OperationOutcome{}, e
		}
		item.FileID = result.FileID
		item.State = "file_ready"
		item, e = contracts.Call(ctx, d, shop.SaveImportOperation(), shop.SaveImportRequest{Item: item, Revision: item.Revision})
		if e != nil {
			return contracts.OperationOutcome{}, e
		}
	}
	if item.State != "file_ready" || item.FileID == "" {
		return contracts.OperationOutcome{}, shop.ErrConflict
	}
	job, e := contracts.Call(ctx, d, shop.WebsiteImportOperation(), shop.WebsiteImportRequest{FileID: item.FileID, SHA256: f.SHA256, IdempotencyKey: "shop-" + id})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	item.State = "importing"
	item.WebsiteJobID = job.ID
	item, e = contracts.Call(ctx, d, shop.SaveImportOperation(), shop.SaveImportRequest{Item: item, Revision: item.Revision})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	return h.pollChild(item, 0, p.Preview)
}

// Core file creation requires a canonical UUID. The same import must reuse it
// after a lost response or a Coordinator retry.
func shopFileRequestKey(importID string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("website-shop/import-file/"+importID)).String()
}

func (h shopTaskHandler) pollChild(item shop.ImportItem, n int, preview bool) (contracts.OperationOutcome, error) {
	if n >= h.core.config.Shop.MaxImportPolls {
		return contracts.OperationOutcome{}, fmt.Errorf("website import %s still pending", item.WebsiteJobID)
	}
	child, e := h.child(shop.WorkflowPayload{Action: "poll", ImportID: item.ID, Poll: n + 1, Preview: preview}, fmt.Sprintf("poll/%s/%d", item.ID, n+1), time.Now().UTC().Add(h.core.config.Shop.PollTick))
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	return shopOutcome("importing", []contracts.OperationTaskChild{child}), nil
}
func (h shopTaskHandler) poll(ctx context.Context, d contracts.Dispatcher, p shop.WorkflowPayload) (contracts.OperationOutcome, error) {
	item, e := contracts.Call(ctx, d, shop.ImportOperation(), shop.ImportRequest{ID: p.ImportID})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	if item.State == "ready" {
		return h.previewChild(item, p.Preview)
	}
	if item.State == "failed" {
		return shopOutcome(item.State, nil), nil
	}
	if item.State != "importing" || item.WebsiteJobID == "" {
		return contracts.OperationOutcome{}, shop.ErrConflict
	}
	job, e := contracts.Call(ctx, d, shop.WebsiteJobOperation(), shop.WebsiteJobRequest{ID: item.WebsiteJobID})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	switch job.State {
	case "ready":
		item.State = "ready"
	case "failed":
		item.State = "failed"
		item.Error = job.ErrorCode
	default:
		return h.pollChild(item, p.Poll, p.Preview)
	}
	_, e = contracts.Call(ctx, d, shop.SaveImportOperation(), shop.SaveImportRequest{Item: item, Revision: item.Revision})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	if item.State == "ready" {
		return h.previewChild(item, p.Preview)
	}
	return shopOutcome(item.State, nil), nil
}

func (h shopTaskHandler) previewChild(item shop.ImportItem, preview bool) (contracts.OperationOutcome, error) {
	if !preview {
		return shopOutcome("ready", nil), nil
	}
	child, e := h.child(shop.WorkflowPayload{Action: "preview", ImportID: item.ID}, "preview/"+item.ID, time.Time{})
	if e != nil {
		return contracts.OperationOutcome{}, e
	}
	return shopOutcome("ready", []contracts.OperationTaskChild{child}), nil
}
