package presentation

import (
	"context"
	"errors"
	"reflect"

	routesapp "github.com/Zubrium/cdn/engines/router/features/routes/application"
	"github.com/Zubrium/cdn/engines/router/features/routes/model"
)

type RouteUseCase interface {
	Authenticate(context.Context, string) (context.Context, error)
	AuthenticateSession(context.Context, string) (context.Context, error)
	ListRoutes(context.Context, string, int) ([]model.Route, string, error)
	GetRoute(context.Context, string) (model.Route, error)
	CreateRoute(context.Context, routesapp.CreateRouteInput) (model.Route, error)
	ReplaceTarget(context.Context, routesapp.ReplaceTargetInput) (model.Route, error)
	ReplaceLocaleTarget(context.Context, routesapp.ReplaceLocaleTargetInput) (model.Route, error)
	DeleteRoute(context.Context, routesapp.DeleteRouteInput) error
	PreviewRouteCleanup(context.Context) (RouteCleanupPreview, error)
	ClearRoutes(context.Context, RouteCleanupRequest) (RouteCleanupResponse, error)
}

// APIAdapter maps the engine's route use cases onto its stable public facade.
// Public delivery can be attached independently; a missing delivery adapter
// fails closed with 503 through ErrUnavailable.
type APIAdapter struct {
	Descriptor
	routes   RouteUseCase
	delivery DeliveryAPI
}

func NewAPIAdapter(routes RouteUseCase, delivery DeliveryAPI) (*APIAdapter, error) {
	if isNilAdapterDependency(routes) {
		return nil, ErrInvalid
	}
	return &APIAdapter{routes: routes, delivery: delivery}, nil
}

func (adapter *APIAdapter) Authenticate(ctx context.Context, credential string) (context.Context, error) {
	if adapter == nil || adapter.routes == nil {
		return nil, ErrUnavailable
	}
	return adapter.routes.Authenticate(ctx, credential)
}

func (adapter *APIAdapter) AuthenticateSession(ctx context.Context, token string) (context.Context, error) {
	if adapter == nil || adapter.routes == nil {
		return nil, ErrUnavailable
	}
	return adapter.routes.AuthenticateSession(ctx, token)
}

func (adapter *APIAdapter) ListRoutes(ctx context.Context, input ListRoutesRequest) (RoutePage, error) {
	if adapter == nil || adapter.routes == nil {
		return RoutePage{}, ErrUnavailable
	}
	items, next, err := adapter.routes.ListRoutes(ctx, input.Cursor, input.Limit)
	if err != nil {
		return RoutePage{}, mapApplicationError(err)
	}
	if items == nil {
		items = []Route{}
	}
	return RoutePage{Items: items, NextCursor: next}, nil
}

func (adapter *APIAdapter) GetRoute(ctx context.Context, id string) (Route, error) {
	if adapter == nil || adapter.routes == nil {
		return Route{}, ErrUnavailable
	}
	route, err := adapter.routes.GetRoute(ctx, id)
	if err != nil {
		return Route{}, mapApplicationError(err)
	}
	return route, nil
}

func (adapter *APIAdapter) CreateRoute(ctx context.Context, input CreateRouteRequest) (Route, error) {
	if adapter == nil || adapter.routes == nil {
		return Route{}, ErrUnavailable
	}
	route, err := adapter.routes.CreateRoute(ctx, routesapp.CreateRouteInput{
		Path: input.Path, Match: input.Match,
		Target: input.Target, IdempotencyKey: input.IdempotencyKey,
	})
	if err != nil {
		return Route{}, mapApplicationError(err)
	}
	return route, nil
}

func (adapter *APIAdapter) ReplaceRouteTarget(ctx context.Context, input ReplaceRouteTargetRequest) (Route, error) {
	if adapter == nil || adapter.routes == nil {
		return Route{}, ErrUnavailable
	}
	route, err := adapter.routes.ReplaceTarget(ctx, routesapp.ReplaceTargetInput{
		RouteID: input.RouteID, Target: input.Target, ExpectedRevision: input.ExpectedRevision,
	})
	if err != nil {
		return Route{}, mapApplicationError(err)
	}
	return route, nil
}

func (adapter *APIAdapter) ReplaceLocaleTarget(ctx context.Context, input ReplaceLocaleTargetRequest) (Route, error) {
	if adapter == nil || adapter.routes == nil {
		return Route{}, ErrUnavailable
	}
	route, err := adapter.routes.ReplaceLocaleTarget(ctx, routesapp.ReplaceLocaleTargetInput{
		RouteID: input.RouteID, Locale: input.Locale, ArtifactManifestFileID: input.ArtifactManifestFileID,
		ExpectedRouteRevision: input.ExpectedRouteRevision, ExpectedRevision: input.ExpectedRevision,
		IdempotencyKey: input.IdempotencyKey,
	})
	if err != nil {
		return Route{}, mapApplicationError(err)
	}
	return route, nil
}

func (adapter *APIAdapter) DeleteRoute(ctx context.Context, input DeleteRouteRequest) error {
	if adapter == nil || adapter.routes == nil {
		return ErrUnavailable
	}
	return mapApplicationError(adapter.routes.DeleteRoute(ctx, routesapp.DeleteRouteInput{
		RouteID: input.RouteID, ExpectedRevision: input.ExpectedRevision,
	}))
}

func (adapter *APIAdapter) PreviewRouteCleanup(ctx context.Context) (RouteCleanupPreview, error) {
	if adapter == nil || adapter.routes == nil {
		return RouteCleanupPreview{}, ErrUnavailable
	}
	preview, err := adapter.routes.PreviewRouteCleanup(ctx)
	if err != nil {
		return RouteCleanupPreview{}, mapApplicationError(err)
	}
	return preview, nil
}

func (adapter *APIAdapter) ClearRoutes(ctx context.Context, input RouteCleanupRequest) (RouteCleanupResponse, error) {
	if adapter == nil || adapter.routes == nil {
		return RouteCleanupResponse{}, ErrUnavailable
	}
	result, err := adapter.routes.ClearRoutes(ctx, input)
	if err != nil {
		return RouteCleanupResponse{}, mapApplicationError(err)
	}
	return result, nil
}

func (adapter *APIAdapter) Deliver(ctx context.Context, request DeliveryRequest) (DeliveryResponse, error) {
	if adapter == nil || adapter.delivery == nil {
		return DeliveryResponse{}, ErrUnavailable
	}
	return adapter.delivery.Deliver(ctx, request)
}

func mapApplicationError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, routesapp.ErrUnauthorized):
		return ErrUnauthorized
	case errors.Is(err, routesapp.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, routesapp.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, routesapp.ErrConflict):
		return ErrConflict
	case errors.Is(err, routesapp.ErrInvalid), errors.Is(err, model.ErrInvalidRoute):
		return ErrInvalid
	case errors.Is(err, routesapp.ErrTooLarge):
		return ErrTooLarge
	default:
		return ErrUnavailable
	}
}

func isNilAdapterDependency(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

var _ Contract = (*APIAdapter)(nil)
