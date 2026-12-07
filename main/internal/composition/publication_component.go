package composition

import (
	"context"
	"errors"
	"fmt"
	"sort"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/Zubrium/cdn/pkg/observability"
)

// publicationComponent owns the server-side rebuild fan-out. It is assembled
// only from startup configuration and registered engine capabilities; no HTTP
// request can select its routes, pages, locales or Router operations.
type publicationComponent struct {
	core           *coreComponent
	config         appconfig.Resolved
	website        *websiteEngineComponent
	router         *routerEngineComponent
	dispatcher     *bus.Dispatcher
	service        *publication.Service
	observer       *observability.Observer
	deliveryCancel context.CancelFunc
	deliveryDone   <-chan struct{}
}

func (component *publicationComponent) Start(ctx context.Context) error {
	if component == nil || !component.config.Publication.Enabled {
		return nil
	}
	if ctx == nil || component.core == nil || component.core.runtime == nil || component.website == nil ||
		component.website.service == nil || component.website.localeCatalog == nil || component.website.inputResolver == nil ||
		component.router == nil || component.router.api == nil || component.dispatcher == nil ||
		component.config.Publication.WebsiteCredential == "" {
		return errors.New("Publication dependencies are not initialized")
	}
	data, err := component.core.registerModuleData(publication.ModuleDataDescriptor())
	if err != nil {
		return err
	}
	session, _, err := component.core.runtime.Identity().Authenticate(ctx, component.config.RouterAPI.ServiceCredential)
	if err != nil {
		return fmt.Errorf("authenticate publication file service: %w", err)
	}
	component.core.setCoreFiles(publicationCaller, coreSessionFileAdapter{files: component.core.runtime.Files(), session: session})
	starter := publicationWorkflowStarter{dispatcher: bus.NewModuleDispatcher(component.dispatcher, publicationCaller)}
	service, err := publication.NewService(publication.Config{
		Store:       data,
		Targets:     component.config.Publication.Targets,
		Starter:     starter,
		MaxAttempts: component.config.Coordinator.MaxAttempts,
	})
	if err != nil {
		return err
	}
	component.service = service
	setPublicationWorkflowService(service)
	return nil
}

func (component *publicationComponent) publish(ctx context.Context, request contracts.PublicationPublishRequest) (contracts.PublicationPublishResponse, error) {
	if component == nil || component.service == nil {
		return contracts.PublicationPublishResponse{}, errors.New("Publication fan-out is unavailable")
	}
	target, ok := component.firstTarget(request.Locale)
	if !ok {
		return contracts.PublicationPublishResponse{}, publication.ErrInvalid
	}
	input, err := component.resolvePublicationBuildInput(ctx, target, request.ContentPublicationRevision, nil)
	if err != nil {
		return contracts.PublicationPublishResponse{}, err
	}
	if request.SystemModelRevision > 0 && request.SystemModelRevision != input.SystemModelRevision {
		return contracts.PublicationPublishResponse{}, publication.ErrStale
	}
	result, err := component.service.Publish(ctx, publication.Trigger{
		Locale: request.Locale, ContentPublicationRevision: input.ContentPublicationRevision,
		SystemModelRevision: input.SystemModelRevision, DocumentShellRevision: input.DocumentShellRevision,
		DocumentShellDigest: input.DocumentShellDigest, IdempotencyKey: request.IdempotencyKey,
	})
	if err != nil {
		return contracts.PublicationPublishResponse{}, err
	}
	response := contracts.PublicationPublishResponse{RunID: result.RunID, WorkflowStarted: result.WorkflowStarted, State: result.State, Targets: make([]contracts.PublicationTargetResult, 0, len(result.Targets))}
	for _, target := range result.Targets {
		response.Targets = append(response.Targets, contracts.PublicationTargetResult{
			RouteID: target.RouteID, Locale: target.Locale, State: target.State,
			BuildID: target.BuildID, ArtifactManifestFileID: target.ArtifactManifestFileID, ErrorCode: target.ErrorCode,
		})
	}
	return response, nil
}

func (component *publicationComponent) publishDocumentShell(ctx context.Context, request contracts.DocumentShellPublicationRequest) (contracts.DocumentShellPublicationResponse, error) {
	if component == nil || component.service == nil || bus.ModuleIDFromContext(ctx) != "admin.api" {
		return contracts.DocumentShellPublicationResponse{}, publication.ErrUnavailable
	}
	if err := contracts.DocumentShellPublicationOperation().Validate(request); err != nil {
		return contracts.DocumentShellPublicationResponse{}, publication.ErrInvalid
	}
	response := contracts.DocumentShellPublicationResponse{Revision: request.Revision, Digest: request.Digest, Runs: make([]contracts.DocumentShellPublicationRun, 0)}
	existing, err := component.service.ListDocumentShellPublications(ctx, request.Revision, request.Digest)
	if err != nil {
		return contracts.DocumentShellPublicationResponse{}, err
	}
	byLocale := make(map[string]publication.Result, len(existing))
	for _, result := range existing {
		byLocale[result.Locale] = result
	}
	locales := make([]string, 0)
	seenLocales := make(map[string]struct{})
	for _, target := range component.config.Publication.Targets {
		if _, ok := byLocale[target.Locale]; !ok {
			if _, seen := seenLocales[target.Locale]; !seen {
				seenLocales[target.Locale] = struct{}{}
				locales = append(locales, target.Locale)
			}
		}
	}
	sort.Strings(locales)
	for locale, result := range byLocale {
		response.Runs = append(response.Runs, documentShellPublicationRun(request.Revision, request.Digest, locale, result, nil))
	}
	for _, locale := range locales {
		input, resolveErr := component.documentShellInput(ctx, locale, request.Revision, request.Digest)
		if resolveErr != nil {
			response.Runs = append(response.Runs, documentShellPublicationRun(request.Revision, request.Digest, locale, publication.Result{}, resolveErr))
			continue
		}
		result, publishErr := component.service.PublishDocumentShell(ctx, locale, input.ContentPublicationRevision,
			input.SystemModelRevision, request.Revision, request.Digest, request.IdempotencyKey)
		if publishErr != nil {
			current, statusErr := component.service.ListDocumentShellPublications(ctx, request.Revision, request.Digest)
			if statusErr == nil {
				for _, currentRun := range current {
					if currentRun.Locale == locale {
						result, publishErr = currentRun, nil
						break
					}
				}
			}
		}
		response.Runs = append(response.Runs, documentShellPublicationRun(request.Revision, request.Digest, locale, result, publishErr))
	}
	sort.Slice(response.Runs, func(i, j int) bool { return response.Runs[i].Locale < response.Runs[j].Locale })
	return response, nil
}

func (component *publicationComponent) documentShellPublicationStatus(ctx context.Context, request contracts.DocumentShellPublicationStatusRequest) (contracts.DocumentShellPublicationResponse, error) {
	if component == nil || component.service == nil || bus.ModuleIDFromContext(ctx) != "admin.api" {
		return contracts.DocumentShellPublicationResponse{}, publication.ErrUnavailable
	}
	if err := contracts.DocumentShellPublicationStatusOperation().Validate(request); err != nil {
		return contracts.DocumentShellPublicationResponse{}, publication.ErrInvalid
	}
	results, err := component.service.ListDocumentShellPublications(ctx, request.Revision, request.Digest)
	if err != nil {
		return contracts.DocumentShellPublicationResponse{}, err
	}
	response := contracts.DocumentShellPublicationResponse{Revision: request.Revision, Digest: request.Digest, Runs: make([]contracts.DocumentShellPublicationRun, 0, len(results))}
	for _, result := range results {
		response.Runs = append(response.Runs, documentShellPublicationRun(request.Revision, request.Digest, result.Locale, result, nil))
	}
	return response, nil
}

func (component *publicationComponent) retryDocumentShellPublication(ctx context.Context, request contracts.DocumentShellPublicationRetryRequest) (contracts.DocumentShellPublicationRunResponse, error) {
	if component == nil || component.service == nil || bus.ModuleIDFromContext(ctx) != "admin.api" {
		return contracts.DocumentShellPublicationRunResponse{}, publication.ErrUnavailable
	}
	if err := contracts.DocumentShellPublicationRetryOperation().Validate(request); err != nil {
		return contracts.DocumentShellPublicationRunResponse{}, publication.ErrInvalid
	}
	result, err := component.service.RetryDocumentShell(ctx, request.RunID, request.Revision, request.Digest, request.IdempotencyKey)
	if err != nil {
		return contracts.DocumentShellPublicationRunResponse{}, err
	}
	return contracts.DocumentShellPublicationRunResponse{Run: documentShellPublicationRun(request.Revision, request.Digest, result.Locale, result, nil)}, nil
}

func (component *publicationComponent) documentShellInput(ctx context.Context, locale string, revision int64, digest string) (prerendercontract.TrustedInput, error) {
	targets := make([]publication.Target, 0)
	for _, target := range component.config.Publication.Targets {
		if target.Locale == locale {
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		return prerendercontract.TrustedInput{}, publication.ErrInvalid
	}
	shellRevision := revision
	var resolved prerendercontract.TrustedInput
	for index, target := range targets {
		input, err := component.resolvePublicationBuildInput(ctx, target, 0, &shellRevision)
		if err != nil || input.DocumentShellRevision != revision || input.DocumentShellDigest != digest {
			if err != nil {
				return prerendercontract.TrustedInput{}, err
			}
			return prerendercontract.TrustedInput{}, publication.ErrStale
		}
		if index > 0 && (input.ContentPublicationRevision != resolved.ContentPublicationRevision || input.SystemModelRevision != resolved.SystemModelRevision) {
			return prerendercontract.TrustedInput{}, publication.ErrStale
		}
		resolved = input
	}
	return resolved, nil
}

func documentShellPublicationRun(revision int64, digest, locale string, result publication.Result, err error) contracts.DocumentShellPublicationRun {
	state, code, runID, started := result.State, result.ErrorCode, result.RunID, result.WorkflowStarted
	targets := make([]contracts.PublicationTargetResult, 0, len(result.Targets))
	for _, target := range result.Targets {
		targets = append(targets, contracts.PublicationTargetResult{RouteID: target.RouteID, Locale: target.Locale,
			State: target.State, BuildID: target.BuildID, ArtifactManifestFileID: target.ArtifactManifestFileID, ErrorCode: target.ErrorCode})
	}
	if err != nil {
		state, code = "failed", publicationFailureCode(err)
	}
	if state == "" {
		state = "failed"
	}
	return contracts.DocumentShellPublicationRun{Revision: revision, Digest: digest, Locale: locale, RunID: runID,
		WorkflowStarted: started, State: state, ErrorCode: code, Targets: targets}
}

func publicationFailureCode(err error) string {
	switch {
	case errors.Is(err, publication.ErrStale):
		return "stale_build_input"
	case errors.Is(err, publication.ErrConflict):
		return "revision_conflict"
	case errors.Is(err, publication.ErrInvalid):
		return "invalid_target"
	default:
		return "publication_failed"
	}
}

func (component *publicationComponent) firstTarget(locale string) (publication.Target, bool) {
	if component == nil {
		return publication.Target{}, false
	}
	for _, target := range component.config.Publication.Targets {
		if target.Locale == locale {
			return target, true
		}
	}
	return publication.Target{}, false
}

func (component *publicationComponent) resolvePublicationBuildInput(ctx context.Context, target publication.Target,
	contentRevision int64, shellRevision *int64) (prerendercontract.TrustedInput, error) {
	if component == nil || ctx == nil || component.website == nil || component.website.service == nil ||
		component.website.localeCatalog == nil || component.website.inputResolver == nil {
		return prerendercontract.TrustedInput{}, publication.ErrUnavailable
	}
	snapshot, err := component.website.service.GetSnapshot(component.website.serviceCtx, target.PageSnapshotID)
	if err != nil || snapshot.State != "ready" {
		return prerendercontract.TrustedInput{}, publication.ErrStale
	}
	catalogRevision, err := component.website.localeCatalog.LocaleCatalogRevision(component.website.serviceCtx, target.Locale)
	if err != nil || catalogRevision < 1 {
		return prerendercontract.TrustedInput{}, publication.ErrUnavailable
	}
	pinned, ok := component.website.inputResolver.(websiteapp.DocumentShellPinnedBuildInputResolver)
	if !ok {
		return prerendercontract.TrustedInput{}, publication.ErrUnavailable
	}
	input, err := pinned.ResolveBuildInputPinnedWithDocumentShell(component.website.serviceCtx, snapshot,
		target.RouteID, target.Locale, catalogRevision, contentRevision, shellRevision)
	if err != nil || input.ContentPublicationRevision != contentRevision && contentRevision > 0 ||
		shellRevision != nil && input.DocumentShellRevision != *shellRevision {
		return prerendercontract.TrustedInput{}, publication.ErrStale
	}
	return input, nil
}

func (component *publicationComponent) Ready(context.Context) error {
	if component == nil || !component.config.Publication.Enabled {
		return nil
	}
	if component.service == nil {
		return errors.New("Publication fan-out is not initialized")
	}
	return nil
}

func (component *publicationComponent) Stop(ctx context.Context) error {
	if component == nil {
		return nil
	}
	if component.deliveryCancel != nil {
		component.deliveryCancel()
		select {
		case <-component.deliveryDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (component *publicationComponent) IsReady() bool {
	return component != nil && (!component.config.Publication.Enabled || component.service != nil)
}

func (component *publicationComponent) Errors() <-chan error { return idleFailureStream() }
