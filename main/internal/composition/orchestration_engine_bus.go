package composition

import (
	"context"
	"fmt"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

const (
	publicationCaller = "main.publication"
	retirementCaller  = "composition.retirement"
)

type orchestrationEngines struct {
	website                  *websiteEngineComponent
	router                   *routerEngineComponent
	publicationWebsiteSecret string
	publicationRouterSecret  string
	retirementWebsiteSecret  string
	retirementRouterSecret   string
	buildRouterSecret        string
}

func orchestrationEngineKeys(publicationEnabled, retirementEnabled, websiteBuildRouteEnabled bool) []contracts.Key {
	var keys []contracts.Key
	if publicationEnabled || retirementEnabled {
		keys = append(keys, contracts.OrchestrationRouteReadOperation().Key)
	}
	if publicationEnabled {
		keys = append(keys, contracts.PublicationInputOperation().Key, contracts.PublicationWebsiteBuildStartOperation().Key,
			contracts.PublicationWebsiteBuildReadOperation().Key, contracts.PublicationRouteCASOperation().Key,
			contracts.PublicationDocumentShellReadOperation().Key)
	}
	if retirementEnabled {
		keys = append(keys, contracts.RetirementRouteDeleteOperation().Key, contracts.RetirementWebsiteReadOperation().Key,
			contracts.RetirementWebsiteTransitionOperation().Key)
	}
	if websiteBuildRouteEnabled {
		keys = append(keys, contracts.WebsiteBuildRouteReadOperation().Key)
	}
	return keys
}

func (engines orchestrationEngines) register(dispatcher *bus.Dispatcher, publicationEnabled, retirementEnabled, websiteBuildRouteEnabled bool) error {
	if publicationEnabled || retirementEnabled {
		if err := bus.Register(dispatcher, contracts.OrchestrationRouteReadOperation(), engines.readRoute); err != nil {
			return err
		}
	}
	if publicationEnabled {
		if err := bus.Register(dispatcher, contracts.PublicationDocumentShellReadOperation(), engines.publicationDocumentShell); err != nil {
			return err
		}
		if err := bus.Register(dispatcher, contracts.PublicationInputOperation(), engines.publicationInput); err != nil {
			return err
		}
		if err := bus.Register(dispatcher, contracts.PublicationWebsiteBuildStartOperation(), engines.startBuild); err != nil {
			return err
		}
		if err := bus.Register(dispatcher, contracts.PublicationWebsiteBuildReadOperation(), engines.readBuild); err != nil {
			return err
		}
		if err := bus.Register(dispatcher, contracts.PublicationRouteCASOperation(), engines.activate); err != nil {
			return err
		}
	}
	if retirementEnabled {
		if err := bus.Register(dispatcher, contracts.RetirementRouteDeleteOperation(), engines.withdraw); err != nil {
			return err
		}
		if err := bus.Register(dispatcher, contracts.RetirementWebsiteReadOperation(), engines.readPage); err != nil {
			return err
		}
		if err := bus.Register(dispatcher, contracts.RetirementWebsiteTransitionOperation(), engines.transitionPage); err != nil {
			return err
		}
	}
	if websiteBuildRouteEnabled {
		if err := bus.Register(dispatcher, contracts.WebsiteBuildRouteReadOperation(), engines.readBuildRoute); err != nil {
			return err
		}
	}
	return nil
}

func (engines orchestrationEngines) publicationDocumentShell(ctx context.Context, _ struct{}) (contracts.PublicationDocumentShellState, error) {
	website, err := engines.websiteContext(ctx, publicationCaller, engines.publicationWebsiteSecret)
	if err != nil {
		return contracts.PublicationDocumentShellState{}, err
	}
	shell, err := engines.website.service.GetDocumentShell(website)
	if err != nil {
		return contracts.PublicationDocumentShellState{}, err
	}
	state := contracts.PublicationDocumentShellState{Revision: shell.PublishedRevision, Digest: shell.PublishedDigest}
	if !state.Valid() {
		return contracts.PublicationDocumentShellState{}, publication.ErrUnavailable
	}
	return state, nil
}

func (engines orchestrationEngines) websiteContext(ctx context.Context, owner, credential string) (context.Context, error) {
	if bus.ModuleIDFromContext(ctx) != owner {
		return nil, bus.ErrInvalidModuleIdentity
	}
	if credential == "" || engines.website == nil || engines.website.service == nil {
		return nil, websiteapi.ErrUnavailable
	}
	return engines.website.service.Authenticate(ctx, credential)
}

func (engines orchestrationEngines) routerContext(ctx context.Context) (context.Context, error) {
	var secret string
	switch bus.ModuleIDFromContext(ctx) {
	case publicationCaller:
		secret = engines.publicationRouterSecret
	case retirementCaller:
		secret = engines.retirementRouterSecret
	case "engine.website":
		secret = engines.buildRouterSecret
	default:
		return nil, bus.ErrInvalidModuleIdentity
	}
	if secret == "" || engines.router == nil || engines.router.api == nil {
		return nil, contracts.ErrPublicUnavailable
	}
	return engines.router.api.Authenticate(ctx, secret)
}

func (engines orchestrationEngines) publicationInput(ctx context.Context, request contracts.PublicationInputRequest) (contracts.PublicationInputResponse, error) {
	website, err := engines.websiteContext(ctx, publicationCaller, engines.publicationWebsiteSecret)
	if err != nil {
		return contracts.PublicationInputResponse{}, publicationInputFailure("authenticate Website capability", err)
	}
	if engines.website.localeCatalog == nil || engines.website.inputResolver == nil {
		return contracts.PublicationInputResponse{}, publicationInputFailure("Website build capabilities", publication.ErrUnavailable)
	}
	snapshot, err := engines.website.service.GetSnapshot(website, request.SnapshotID)
	if err != nil {
		return contracts.PublicationInputResponse{}, publicationInputFailure("load page snapshot", err)
	}
	if snapshot.ID != request.SnapshotID || snapshot.State != "ready" {
		return contracts.PublicationInputResponse{}, publicationInputFailure("validate ready page snapshot", publication.ErrInvalid)
	}
	revision, err := engines.website.localeCatalog.LocaleCatalogRevision(website, request.Locale)
	if err != nil {
		return contracts.PublicationInputResponse{}, publicationInputFailure("read Content locale catalog", err)
	}
	if revision < 1 {
		return contracts.PublicationInputResponse{}, publicationInputFailure("Content locale catalog revision", publication.ErrUnavailable)
	}
	if request.RouteID == "" {
		return contracts.PublicationInputResponse{}, publicationInputFailure("validate route identity", publication.ErrInvalid)
	}
	input, err := resolvePinnedBuildInput(engines.website.inputResolver, website, snapshot, request.RouteID, request.Locale,
		revision, request.ContentRevision, request.DocumentShellRevision)
	if err != nil {
		return contracts.PublicationInputResponse{}, publicationInputFailure("resolve pinned build inputs", err)
	}
	if input.SnapshotID != request.SnapshotID || input.Locale != request.Locale ||
		input.ContentPublicationRevision != request.ContentRevision || input.DocumentShellRevision != request.DocumentShellRevision ||
		input.DocumentShellDigest != request.DocumentShellDigest {
		return contracts.PublicationInputResponse{}, publicationInputFailure("verify pinned build inputs", publication.ErrStale)
	}
	digest, err := prerendercontract.InputDigest(input)
	if err != nil {
		return contracts.PublicationInputResponse{}, publicationInputFailure("digest pinned build inputs", err)
	}
	return contracts.PublicationInputResponse{
		Digest: digest, ContentRevision: input.ContentPublicationRevision, SystemModelRevision: input.SystemModelRevision,
		DocumentShellRevision: input.DocumentShellRevision, DocumentShellDigest: input.DocumentShellDigest,
		RoutePath: input.RoutePath, RouteRevision: input.RouteRevision,
	}, nil
}

func publicationInputFailure(stage string, cause error) error {
	if cause == nil {
		cause = publication.ErrUnavailable
	}
	return fmt.Errorf("publication input %s: %w", stage, cause)
}

func resolvePinnedBuildInput(resolver websiteapp.BuildInputResolver, ctx context.Context, snapshot websiteapi.Snapshot,
	routeID, locale string, catalogRevision, contentRevision, documentShellRevision int64) (prerendercontract.TrustedInput, error) {
	if contentRevision < 0 {
		return prerendercontract.TrustedInput{}, publication.ErrInvalid
	}
	if documentShellRevision < 0 {
		return prerendercontract.TrustedInput{}, publication.ErrInvalid
	}
	pinned, ok := resolver.(websiteapp.DocumentShellPinnedBuildInputResolver)
	if !ok {
		return prerendercontract.TrustedInput{}, publication.ErrUnavailable
	}
	return pinned.ResolveBuildInputPinnedWithDocumentShell(ctx, snapshot, routeID, locale, catalogRevision, contentRevision, &documentShellRevision)
}

func (engines orchestrationEngines) startBuild(ctx context.Context, request contracts.PublicationWebsiteBuildRequest) (contracts.AdminWebsiteBuildJob, error) {
	website, err := engines.websiteContext(ctx, publicationCaller, engines.publicationWebsiteSecret)
	if err != nil {
		return contracts.AdminWebsiteBuildJob{}, err
	}
	snapshot, err := engines.website.service.GetSnapshot(website, request.SnapshotID)
	if err != nil {
		return contracts.AdminWebsiteBuildJob{}, err
	}
	return engines.website.service.BuildSnapshot(website, websiteapi.BuildSnapshotRequest{
		SnapshotID: request.SnapshotID, ExpectedSnapshotRevision: snapshot.Revision, RouteID: request.RouteID, Locale: request.Locale,
		ExpectedContentRevision:       request.ContentRevision,
		ExpectedDocumentShellRevision: &request.DocumentShellRevision, IdempotencyKey: request.IdempotencyKey,
	})
}

func (engines orchestrationEngines) readBuild(ctx context.Context, request contracts.OrchestrationObjectRequest) (contracts.AdminWebsiteBuildJob, error) {
	website, err := engines.websiteContext(ctx, publicationCaller, engines.publicationWebsiteSecret)
	if err != nil {
		return contracts.AdminWebsiteBuildJob{}, err
	}
	return engines.website.service.GetBuild(website, request.ID)
}

func (engines orchestrationEngines) readRoute(ctx context.Context, request contracts.OrchestrationRouteRequest) (contracts.OrchestrationRouteState, error) {
	router, err := engines.routerContext(ctx)
	if err != nil {
		return contracts.OrchestrationRouteState{}, err
	}
	route, err := engines.router.api.GetRoute(router, request.RouteID)
	if err != nil {
		return contracts.OrchestrationRouteState{}, err
	}
	return orchestrationRouteState(route, request.Locale), nil
}

func (engines orchestrationEngines) readBuildRoute(ctx context.Context, request contracts.OrchestrationRouteRequest) (contracts.OrchestrationRouteState, error) {
	if bus.ModuleIDFromContext(ctx) != "engine.website" || request.RouteID == "" {
		return contracts.OrchestrationRouteState{}, bus.ErrInvalidModuleIdentity
	}
	router, err := engines.routerContext(ctx)
	if err != nil {
		return contracts.OrchestrationRouteState{}, err
	}
	route, err := engines.router.api.GetRoute(router, request.RouteID)
	if err != nil {
		return contracts.OrchestrationRouteState{}, err
	}
	return orchestrationRouteState(route, ""), nil
}

func (engines orchestrationEngines) activate(ctx context.Context, request contracts.PublicationRouteCASRequest) (contracts.OrchestrationRouteState, error) {
	if bus.ModuleIDFromContext(ctx) != publicationCaller {
		return contracts.OrchestrationRouteState{}, bus.ErrInvalidModuleIdentity
	}
	router, err := engines.routerContext(ctx)
	if err != nil {
		return contracts.OrchestrationRouteState{}, err
	}
	target := request.ReplaceLocaleTargetRequest
	target.IdempotencyKey = request.IdempotencyKey
	route, err := engines.router.api.ReplaceLocaleTarget(router, target)
	if err != nil {
		return contracts.OrchestrationRouteState{}, err
	}
	return orchestrationRouteState(route, target.Locale), nil
}

func orchestrationRouteState(route contracts.Route, locale string) contracts.OrchestrationRouteState {
	state := contracts.OrchestrationRouteState{ID: route.ID, Path: route.Path, State: route.State, Revision: route.Revision}
	if slot, found := route.Target.LocaleTarget(locale); found {
		state.Slot = &contracts.OrchestrationLocaleState{
			Locale: slot.Locale, Revision: slot.Revision, ArtifactManifestFileID: slot.ArtifactManifestFileID,
		}
	}
	return state
}

func (engines orchestrationEngines) withdraw(ctx context.Context, request contracts.DeleteRouteRequest) (struct{}, error) {
	if bus.ModuleIDFromContext(ctx) != retirementCaller {
		return struct{}{}, bus.ErrInvalidModuleIdentity
	}
	router, err := engines.routerContext(ctx)
	if err != nil {
		return struct{}{}, err
	}
	return struct{}{}, engines.router.api.DeleteRoute(router, request)
}

func (engines orchestrationEngines) readPage(ctx context.Context, request contracts.OrchestrationObjectRequest) (contracts.AdminWebsitePage, error) {
	website, err := engines.websiteContext(ctx, retirementCaller, engines.retirementWebsiteSecret)
	if err != nil {
		return contracts.AdminWebsitePage{}, err
	}
	return engines.website.service.GetPage(website, request.ID)
}

func (engines orchestrationEngines) transitionPage(ctx context.Context, request contracts.RetirementWebsiteTransitionRequest) (contracts.AdminWebsitePage, error) {
	website, err := engines.websiteContext(ctx, retirementCaller, engines.retirementWebsiteSecret)
	if err != nil {
		return contracts.AdminWebsitePage{}, err
	}
	return engines.website.service.RetirePage(website, websiteapi.RetirePageRequest(request))
}

type retirementWebsite struct {
	dispatcher contracts.Dispatcher
}

type websiteBuildRouteProjectionClient struct {
	dispatcher contracts.Dispatcher
}

func (client websiteBuildRouteProjectionClient) ResolveBuildRouteProjection(ctx context.Context, routeID string) (websiteapp.BuildRouteProjection, error) {
	if client.dispatcher == nil || routeID == "" {
		return websiteapp.BuildRouteProjection{}, websiteapi.ErrUnavailable
	}
	state, err := contracts.Call(ctx, client.dispatcher, contracts.WebsiteBuildRouteReadOperation(), contracts.OrchestrationRouteRequest{RouteID: routeID})
	if err != nil {
		return websiteapp.BuildRouteProjection{}, err
	}
	return websiteapp.BuildRouteProjection{ID: state.ID, Path: state.Path, Revision: state.Revision, State: state.State}, nil
}

func (website retirementWebsite) page(ctx context.Context, id string) (websiteapi.Page, error) {
	return contracts.Call(ctx, website.dispatcher, contracts.RetirementWebsiteReadOperation(), contracts.OrchestrationObjectRequest{ID: id})
}

func (website retirementWebsite) transition(ctx context.Context, request websiteapi.RetirePageRequest) (websiteapi.Page, error) {
	return contracts.Call(ctx, website.dispatcher, contracts.RetirementWebsiteTransitionOperation(), contracts.RetirementWebsiteTransitionRequest(request))
}
