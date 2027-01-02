package composition

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
	shopengine "github.com/Zubrium/cdn/engines/shop"
	shopapp "github.com/Zubrium/cdn/engines/shop/application"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
	githubworker "github.com/Zubrium/cdn/workers/github"
)

const shopWorkflowID = "shop-sync"
const shopWorkflowClass = "engine.shop"

type shopEngineComponent struct {
	core     *coreComponent
	service  *shopapp.Service
	cancel   context.CancelFunc
	done     chan struct{}
	failures chan error
}

func (c *shopEngineComponent) Start(ctx context.Context) error {
	data, err := c.core.registerModuleData(shopengine.RecordDescriptor())
	if err != nil {
		return err
	}
	access, err := contracts.NewCoreAccessClient(bus.NewModuleDispatcher(c.core.dispatcher, "engine.shop"))
	if err != nil {
		return err
	}
	service, err := shopapp.New(data, access)
	if err != nil {
		return err
	}
	c.service = service
	c.core.shopHandle.Store(service)
	return nil
}
func (c *shopEngineComponent) ActivateAfterComponents(ctx context.Context) error {
	if c.service == nil || c.core.shopBus == nil {
		return shop.ErrUnavailable
	}
	run, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.done = make(chan struct{})
	c.failures = make(chan error, 1)
	go func() {
		defer close(c.done)
		ticker := time.NewTicker(c.core.config.Shop.PollTick)
		defer ticker.Stop()
		for {
			if err := c.tick(run); err != nil && run.Err() == nil {
				slog.Error("Shop schedule failed", "error", err)
			}
			select {
			case <-run.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}
func (c *shopEngineComponent) tick(ctx context.Context) error {
	dispatcher := bus.NewModuleDispatcher(c.core.shopBus, "composition.shop")
	cursor := ""
	for {
		page, err := contracts.Call(ctx, dispatcher, shop.DueOperation(), shop.DueRequest{Cursor: cursor, Limit: 100, Now: time.Now().UTC()})
		if err != nil {
			return err
		}
		for _, src := range page.Sources {
			payload := shop.WorkflowPayload{Action: "check", SourceID: src.ID}
			key := "scheduled/" + src.ID + "/" + src.NextCheck.Format(time.RFC3339Nano)
			// A terminal workflow cannot be restarted by reusing its key.
			// Derive the next key from its receipt, consistently across restarts.
			for attempt := 0; ; attempt++ {
				receipt, e := startShopWorkflowReceipt(ctx, c.core, payload, key)
				if e != nil {
					return e
				}
				if receipt.State != "failed" && receipt.State != "cancelled" {
					break
				}
				if attempt >= 31 {
					return shop.ErrUnavailable
				}
				key = "retry/" + receipt.WorkflowID.String()
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		if page.NextCursor == cursor {
			return shop.ErrUnavailable
		}
		cursor = page.NextCursor
	}
}
func (c *shopEngineComponent) Ready(context.Context) error {
	if c.service == nil {
		return shop.ErrUnavailable
	}
	return nil
}
func (c *shopEngineComponent) IsReady() bool { return c != nil && c.service != nil }
func (c *shopEngineComponent) Errors() <-chan error {
	if c.failures == nil {
		return idleFailureStream()
	}
	return c.failures
}
func (c *shopEngineComponent) Stop(ctx context.Context) error {
	if c.cancel != nil {
		c.cancel()
		select {
		case <-c.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.core.shopHandle.Store(nil)
	c.service = nil
	return nil
}
func startShopWorkflow(ctx context.Context, c *coreComponent, p shop.WorkflowPayload, idem string) (shop.StartResult, error) {
	receipt, err := startShopWorkflowReceipt(ctx, c, p, idem)
	return shop.StartResult{WorkflowID: receipt.WorkflowID.String()}, err
}

func startShopWorkflowReceipt(ctx context.Context, c *coreComponent, p shop.WorkflowPayload, idem string) (contracts.WorkflowStartReceipt, error) {
	if idem == "" || len(idem) > 256 {
		return contracts.WorkflowStartReceipt{}, shop.ErrInvalid
	}
	data, err := json.Marshal(p)
	if err != nil {
		return contracts.WorkflowStartReceipt{}, err
	}
	sum := sha256.Sum256([]byte(idem))
	return contracts.CallWorkflowStart(ctx, bus.NewModuleDispatcher(c.dispatcher, "engine.shop"), contracts.WorkflowStartInput{
		OperationID: shopWorkflowID, ContractVersion: 1, IdempotencyKey: "shop/" + hex.EncodeToString(sum[:]), Payload: data,
	})
}
func (c *coreComponent) configureGitHub(ctx context.Context, r *platform.Runtime) error {
	settings := c.config.Shop
	session, _, err := r.Identity().Authenticate(ctx, settings.ServiceCredential)
	if err != nil {
		return fmt.Errorf("authenticate GitHub file service: %w", err)
	}
	c.setCoreFiles(githubworker.ComponentID, coreSessionFileAdapter{files: r.Files(), session: session})
	files, err := contracts.NewCoreFilesClient(bus.NewModuleDispatcher(c.dispatcher, githubworker.ComponentID), func() contracts.StreamRegistrar { return bus.NewScopedStreams() })
	if err != nil {
		return err
	}
	worker, err := githubworker.New(settings.GitHub, files, settings.OutputGroups)
	if err != nil {
		return err
	}
	c.githubHandle.Store(worker)
	return nil
}

func registerShopCall[A, B any](d *bus.Dispatcher, op contracts.Operation[A, B], caller string, handler func(context.Context, A) (B, error)) error {
	return bus.Register(d, op, func(ctx context.Context, in A) (B, error) {
		if bus.ModuleIDFromContext(ctx) != caller {
			var zero B
			return zero, bus.ErrInvalidModuleIdentity
		}
		return handler(ctx, in)
	})
}
func newShopBus(c *coreComponent) (*bus.Dispatcher, error) {
	keys := append(shop.AdminKeys(), shop.WorkflowKeys()...)
	d, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: c.config.Scales.Bus.MaxInFlight}, keys...)
	if err != nil {
		return nil, err
	}
	requireCoordinator := func(ctx context.Context, subject contracts.AuthorizationSubject) error {
		access, e := contracts.NewCoreAccessClient(bus.NewModuleDispatcher(c.dispatcher, "engine.shop"))
		if e != nil {
			return e
		}
		return access.RequireGroupLevel(ctx, subject, []string{c.config.Coordinator.WorkflowAccessGroup}, contracts.AccessLevelWrite)
	}
	service := func() (*shopapp.Service, error) {
		s := c.shopHandle.Load()
		if s == nil {
			return nil, shop.ErrUnavailable
		}
		return s, nil
	}
	const admin = "admin.shop"
	const workflow = "composition.shop"
	if err = registerShopCall(d, shop.RegisterOperation(), admin, func(ctx context.Context, r shop.RegisterRequest) (shop.Source, error) {
		s, e := service()
		if e != nil {
			return shop.Source{}, e
		}
		if e = requireCoordinator(ctx, r.Subject); e != nil {
			return shop.Source{}, e
		}
		return s.Register(ctx, r.Subject, r.Input, r.IdempotencyKey)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.ListOperation(), admin, func(ctx context.Context, r shop.ListRequest) (shop.ListResult, error) {
		s, e := service()
		if e != nil {
			return shop.ListResult{}, e
		}
		items, next, e := s.List(ctx, r.Subject, r.Kind, r.SourceID, r.Cursor, r.Limit)
		return shop.ListResult{Items: items, NextCursor: next}, e
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.EnableOperation(), admin, func(ctx context.Context, r shop.EnableRequest) (shop.Source, error) {
		s, e := service()
		if e != nil {
			return shop.Source{}, e
		}
		if r.Enabled {
			if e = requireCoordinator(ctx, r.Subject); e != nil {
				return shop.Source{}, e
			}
		}
		return s.SetEnabled(ctx, r.Subject, r.ID, r.Revision, r.Enabled)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.PolicyOperation(), admin, func(ctx context.Context, r shop.PolicyRequest) (shop.Policy, error) {
		s, e := service()
		if e != nil {
			return shop.Policy{}, e
		}
		if r.Policy.Enabled {
			if e = requireCoordinator(ctx, r.Subject); e != nil {
				return shop.Policy{}, e
			}
		}
		return s.SetPolicy(ctx, r.Subject, r.Policy, r.Revision)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.TransferOperation(), admin, func(ctx context.Context, r shop.TransferRequest) (struct{}, error) {
		s, e := service()
		if e != nil {
			return struct{}{}, e
		}
		return struct{}{}, s.Transfer(ctx, r.Subject, r.Key, r.From, r.To, r.Revision)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.StartOperation(), admin, func(ctx context.Context, r shop.StartRequest) (shop.StartResult, error) {
		s, e := service()
		if e != nil {
			return shop.StartResult{}, e
		}
		if e = s.Authorize(ctx, r.Subject, true); e != nil {
			return shop.StartResult{}, e
		}
		access, e := contracts.NewCoreAccessClient(bus.NewModuleDispatcher(c.dispatcher, "engine.shop"))
		if e != nil {
			return shop.StartResult{}, e
		}
		if e = access.RequireGroupLevel(ctx, r.Subject, []string{c.config.Coordinator.WorkflowAccessGroup}, contracts.AccessLevelWrite); e != nil {
			return shop.StartResult{}, e
		}
		if r.Action == "apply" {
			if r.SourceID != "" || r.ReleaseID != 0 || r.Key != "" || r.Version != "" || r.Preview || len(r.ProposalIDs) < 1 || len(r.ProposalIDs) > c.config.Shop.MaxPreviewPages || r.IdempotencyKey == "" || len(r.IdempotencyKey) > 128 {
				return shop.StartResult{}, shop.ErrInvalid
			}
			seen := map[string]bool{}
			for _, id := range r.ProposalIDs {
				if seen[id] {
					return shop.StartResult{}, shop.ErrInvalid
				}
				seen[id] = true
				if _, e = s.Proposal(ctx, id); e != nil {
					return shop.StartResult{}, e
				}
			}
			return startShopWorkflow(ctx, c, shop.WorkflowPayload{Action: "apply", ProposalIDs: r.ProposalIDs}, "admin/"+r.IdempotencyKey)
		}
		if len(r.ProposalIDs) != 0 {
			return shop.StartResult{}, shop.ErrInvalid
		}
		src, e := s.Source(ctx, r.SourceID)
		if e != nil {
			return shop.StartResult{}, e
		}
		if !src.Enabled {
			return shop.StartResult{}, shop.ErrConflict
		}
		if r.IdempotencyKey == "" || len(r.IdempotencyKey) > 128 {
			return shop.StartResult{}, shop.ErrInvalid
		}
		p := shop.WorkflowPayload{Action: r.Action, SourceID: r.SourceID, ReleaseID: r.ReleaseID, Key: r.Key, Version: r.Version, Preview: r.Preview}
		switch r.Action {
		case "check":
			if r.ReleaseID != 0 || r.Key != "" || r.Version != "" || r.Preview {
				return shop.StartResult{}, shop.ErrInvalid
			}
		case "import":
			if _, e = shopFeature(ctx, s, p); e != nil {
				return shop.StartResult{}, e
			}
		default:
			return shop.StartResult{}, shop.ErrInvalid
		}
		return startShopWorkflow(ctx, c, p, "admin/"+r.IdempotencyKey)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.SourceOperation(), workflow, func(ctx context.Context, r shop.SourceRequest) (shop.Source, error) {
		s, e := service()
		if e != nil {
			return shop.Source{}, e
		}
		return s.Source(ctx, r.ID)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.ReleaseOperation(), workflow, func(ctx context.Context, r shop.ReleaseRequest) (shop.Release, error) {
		s, e := service()
		if e != nil {
			return shop.Release{}, e
		}
		return s.Release(ctx, r.SourceID, r.ReleaseID)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.CatalogOperation(), workflow, func(ctx context.Context, r shop.CatalogRequest) (struct{}, error) {
		s, e := service()
		if e != nil {
			return struct{}{}, e
		}
		return struct{}{}, s.RecordCatalog(ctx, r.SourceID, r.Revision, r.Catalog, r.ScanID)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.FailedOperation(), workflow, func(ctx context.Context, r shop.FailedRequest) (struct{}, error) {
		s, e := service()
		if e != nil {
			return struct{}{}, e
		}
		return struct{}{}, s.CheckFailed(ctx, r.SourceID, r.Revision, r.Code)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.DueOperation(), workflow, func(ctx context.Context, r shop.DueRequest) (shop.DueResult, error) {
		s, e := service()
		if e != nil {
			return shop.DueResult{}, e
		}
		if r.Limit > s.MaxListSize() {
			r.Limit = s.MaxListSize()
		}
		items, next, e := s.Due(ctx, r.Cursor, r.Limit, r.Now)
		return shop.DueResult{Sources: items, NextCursor: next}, e
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.ReleasesOperation(), workflow, func(ctx context.Context, r shop.ReleasesRequest) (shop.ReleasesResult, error) {
		s, e := service()
		if e != nil {
			return shop.ReleasesResult{}, e
		}
		if r.Limit > s.MaxListSize() {
			r.Limit = s.MaxListSize()
		}
		items, next, e := s.Releases(ctx, r.SourceID, r.Cursor, r.Limit)
		return shop.ReleasesResult{Items: items, NextCursor: next}, e
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.PolicyLookupOperation(), workflow, func(ctx context.Context, r shop.PolicyLookup) (shop.Policy, error) {
		s, e := service()
		if e != nil {
			return shop.Policy{}, e
		}
		return s.Policy(ctx, r.Key)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.ImportOperation(), workflow, func(ctx context.Context, r shop.ImportRequest) (shop.ImportItem, error) {
		s, e := service()
		if e != nil {
			return shop.ImportItem{}, e
		}
		return s.Import(ctx, r.ID)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.SaveImportOperation(), workflow, func(ctx context.Context, r shop.SaveImportRequest) (shop.ImportItem, error) {
		s, e := service()
		if e != nil {
			return shop.ImportItem{}, e
		}
		return s.SaveImport(ctx, r.Item, r.Revision)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.DiscoverOperation(), workflow, func(ctx context.Context, r shop.DiscoverRequest) (shopmanifest.Catalog, error) {
		w := c.githubHandle.Load()
		if w == nil {
			return shopmanifest.Catalog{}, shop.ErrUnavailable
		}
		return w.Discover(ctx, r.Source)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.FetchOperation(), workflow, func(ctx context.Context, r shop.FetchRequest) (shop.FetchResult, error) {
		w := c.githubHandle.Load()
		if w == nil {
			return shop.FetchResult{}, shop.ErrUnavailable
		}
		id, e := w.Fetch(ctx, r.Source, r.ReleaseID, r.Feature, r.RequestKey)
		return shop.FetchResult{FileID: id}, e
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.ProposalOperation(), workflow, func(ctx context.Context, r shop.ProposalRequest) (shop.Proposal, error) {
		s, e := service()
		if e != nil {
			return shop.Proposal{}, e
		}
		return s.Proposal(ctx, r.ID)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.SaveProposalOperation(), workflow, func(ctx context.Context, r shop.SaveProposalRequest) (shop.Proposal, error) {
		s, e := service()
		if e != nil {
			return shop.Proposal{}, e
		}
		return s.SaveProposal(ctx, r.Proposal, r.Revision)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.DraftOperation(), admin, func(ctx context.Context, r shop.ProposalDraftRequest) (shop.ProposalDraftResult, error) {
		s, e := service()
		if e != nil {
			return shop.ProposalDraftResult{}, e
		}
		if e = s.Authorize(ctx, r.Subject, true); e != nil {
			return shop.ProposalDraftResult{}, e
		}
		if e = requireCoordinator(ctx, r.Subject); e != nil {
			return shop.ProposalDraftResult{}, e
		}
		if r.IdempotencyKey == "" || len(r.IdempotencyKey) > 128 {
			return shop.ProposalDraftResult{}, shop.ErrInvalid
		}
		p, e := s.Proposal(ctx, r.ID)
		if e != nil {
			return shop.ProposalDraftResult{}, e
		}
		raw, _ := json.Marshal(r.Candidate)
		hash := sha256.Sum256(append(raw, []byte("/"+r.IdempotencyKey)...))
		draftKey := hex.EncodeToString(hash[:])
		if p.DraftKey != draftKey {
			if p.Revision != r.Revision || (p.State != "review" && p.State != "invalid" && p.State != "validating") {
				return shop.ProposalDraftResult{}, shop.ErrConflict
			}
			p.Draft = &r.Candidate
			p.DraftKey = draftKey
			p.State = "validating"
			p.Error = ""
			p, e = s.SaveProposal(ctx, p, p.Revision)
			if e != nil {
				return shop.ProposalDraftResult{}, e
			}
		}
		receipt, e := startShopWorkflow(ctx, c, shop.WorkflowPayload{Action: "validate", ProposalIDs: []string{p.ID}}, "draft/"+p.ID+"/"+draftKey)
		return shop.ProposalDraftResult{WorkflowID: receipt.WorkflowID}, e
	}); err != nil {
		return nil, err
	}
	website := func(ctx context.Context) (context.Context, *websiteEngineComponent, error) {
		w := c.websiteHandle.Load()
		if w == nil || w.service == nil {
			return nil, nil, shop.ErrUnavailable
		}
		auth, e := w.service.Authenticate(ctx, c.config.WebsiteAPI.ServiceCredential)
		return auth, w, e
	}
	if err = registerShopCall(d, shop.WebsitePagesOperation(), workflow, func(ctx context.Context, r shop.WebsitePageListRequest) (contracts.AdminWebsitePagePage, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return contracts.AdminWebsitePagePage{}, e
		}
		return w.service.ListPages(auth, r.Cursor, r.Limit)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.WebsiteSnapshotOperation(), workflow, func(ctx context.Context, r shop.WebsiteJobRequest) (contracts.AdminWebsiteSnapshot, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return contracts.AdminWebsiteSnapshot{}, e
		}
		return w.service.GetSnapshot(auth, r.ID)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.UpgradePlanOperation(), workflow, func(ctx context.Context, r shop.UpgradeRequest) (shop.UpgradePlan, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return shop.UpgradePlan{}, e
		}
		return w.service.PlanFeatureUpgrade(auth, r)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.UpgradeApplyOperation(), workflow, func(ctx context.Context, r shop.UpgradeApplyRequest) (contracts.AdminWebsiteSnapshot, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return contracts.AdminWebsiteSnapshot{}, e
		}
		return w.service.ApplyFeatureUpgrade(auth, r)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.WebsiteVersionOperation(), workflow, func(ctx context.Context, r shop.WebsiteVersionRequest) (contracts.AdminWebsiteFeatureVersion, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return contracts.AdminWebsiteFeatureVersion{}, e
		}
		return w.service.GetFeatureVersion(auth, r.Key, r.Version)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.WebsiteVersionsOperation(), workflow, func(ctx context.Context, r shop.WebsiteVersionsRequest) (contracts.AdminWebsiteFeatureVersionPage, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return contracts.AdminWebsiteFeatureVersionPage{}, e
		}
		return w.service.ListFeatureVersions(auth, r.Key, r.Cursor, r.Limit)
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.WebsiteImportOperation(), workflow, func(ctx context.Context, r shop.WebsiteImportRequest) (contracts.AdminWebsiteFeatureImport, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return contracts.AdminWebsiteFeatureImport{}, e
		}
		return w.service.BeginFeatureImport(auth, websiteapi.ImportFeatureRequest{SourceFileID: r.FileID, ExpectedSHA256: r.SHA256, IdempotencyKey: r.IdempotencyKey})
	}); err != nil {
		return nil, err
	}
	if err = registerShopCall(d, shop.WebsiteJobOperation(), workflow, func(ctx context.Context, r shop.WebsiteJobRequest) (contracts.AdminWebsiteFeatureImport, error) {
		auth, w, e := website(ctx)
		if e != nil {
			return contracts.AdminWebsiteFeatureImport{}, e
		}
		return w.service.GetFeatureImport(auth, r.ID)
	}); err != nil {
		return nil, err
	}
	if err = d.Seal(); err != nil {
		return nil, err
	}
	return d, nil
}
func shopFeature(ctx context.Context, s *shopapp.Service, p shop.WorkflowPayload) (shopmanifest.AssetFeature, error) {
	r, e := s.Release(ctx, p.SourceID, p.ReleaseID)
	if e != nil {
		return shopmanifest.AssetFeature{}, e
	}
	for _, f := range r.Features {
		if f.Key == p.Key && f.Version == p.Version && r.Blocked[f.Key+"@"+f.Version] == "" {
			return f, nil
		}
	}
	return shopmanifest.AssetFeature{}, shop.ErrConflict
}

var _ platform.ManagedComponent = (*shopEngineComponent)(nil)
