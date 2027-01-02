package bus

import (
	"context"

	"github.com/Zubrium/cdn/pkg/contracts"
)

// NewConfigurationRouterBus creates a private, fixed-operation dispatcher.
// The service credential never crosses the bus payload.
func NewConfigurationRouterBus(limits ConcurrencyLimits, api contracts.SettingsAPI, credential string) (contracts.Dispatcher, error) {
	if api == nil || credential == "" {
		return nil, contracts.ErrInvalidOperation
	}
	d, err := NewAllowlisted(limits, contracts.ConfigurationRouteGetOperation().Key, contracts.ConfigurationRouteListOperation().Key,
		contracts.ConfigurationRouteCreateOperation().Key, contracts.ConfigurationRouteUpdateOperation().Key)
	if err != nil {
		return nil, err
	}
	auth := func(ctx context.Context) (context.Context, error) { return api.Authenticate(ctx, credential) }
	if err = Register(d, contracts.ConfigurationRouteGetOperation(), func(ctx context.Context, r contracts.ConfigurationRouteID) (contracts.Route, error) {
		ctx, err := auth(ctx)
		if err != nil {
			return contracts.Route{}, err
		}
		return api.GetRoute(ctx, r.ID)
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationRouteListOperation(), func(ctx context.Context, r contracts.ConfigurationRouteList) (contracts.RoutePage, error) {
		ctx, err := auth(ctx)
		if err != nil {
			return contracts.RoutePage{}, err
		}
		return api.ListRoutes(ctx, contracts.ListRoutesRequest{Cursor: r.Cursor, Limit: r.Limit})
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationRouteCreateOperation(), func(ctx context.Context, r contracts.ConfigurationRouteCreate) (contracts.Route, error) {
		ctx, err := auth(ctx)
		if err != nil {
			return contracts.Route{}, err
		}
		return api.CreateRoute(ctx, contracts.CreateRouteRequest{Path: r.Path, Match: r.Match, Target: r.Target, IdempotencyKey: r.OperationID})
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationRouteUpdateOperation(), func(ctx context.Context, r contracts.ConfigurationRouteUpdate) (contracts.Route, error) {
		ctx, err := auth(ctx)
		if err != nil {
			return contracts.Route{}, err
		}
		return api.ReplaceRouteTarget(ctx, contracts.ReplaceRouteTargetRequest{RouteID: r.ID, ExpectedRevision: r.Revision, Target: r.Target})
	}); err != nil {
		return nil, err
	}
	if err = d.Seal(); err != nil {
		return nil, err
	}
	return d, nil
}
