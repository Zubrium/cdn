package productconfig

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type RouteAPI interface {
	Get(context.Context, string) (contracts.Route, error)
	Create(context.Context, contracts.ConfigurationRouteCreate) (contracts.Route, error)
	Update(context.Context, contracts.ConfigurationRouteUpdate) (contracts.Route, error)
}
type Route struct{ API RouteAPI }

func RouteDescriptor() (core.ConfigurationDescriptor, error) {
	d, err := descriptor("router_route", "router_routes", map[string]core.ConfigurationField{
		"path": scalar("string", true), "match": scalar("string", true), "target_json": scalar("string", true),
	}, map[string]core.ConfigurationField{"id": scalar("string", true), "revision": scalar("number", true)})
	d.Operations = []string{"create", "update"}
	return d, err
}
func routeInput(v map[string]any) (contracts.ConfigurationRouteCreate, bool) {
	path, a := v["path"].(string)
	match, b := v["match"].(string)
	raw, c := v["target_json"].(string)
	normalized, err := contracts.NormalizePath(path)
	if !(a && b && c) || err != nil || normalized != path || (match != contracts.MatchExact && match != contracts.MatchPrefix) || len(raw) > contracts.MaxOperationConfigBytes*2 {
		return contracts.ConfigurationRouteCreate{}, false
	}
	canonical, err := canonicalJSON([]byte(raw))
	if err != nil || raw != canonical {
		return contracts.ConfigurationRouteCreate{}, false
	}
	target, err := contracts.DecodePayload[contracts.RouteTarget](json.RawMessage(raw))
	if err != nil || target.Validate() != nil || (target.Kind == contracts.TargetCoreFile && match != contracts.MatchExact) {
		return contracts.ConfigurationRouteCreate{}, false
	}
	encoded, err := json.Marshal(target)
	if err != nil {
		return contracts.ConfigurationRouteCreate{}, false
	}
	normalizedTarget, err := canonicalJSON(encoded)
	if err != nil || normalizedTarget != raw {
		return contracts.ConfigurationRouteCreate{}, false
	}
	return contracts.ConfigurationRouteCreate{Path: path, Match: match, Target: target}, true
}

// A native validation or CAS rejection proves that no route mutation occurred.
func routeMutationError(err error) error {
	if errors.Is(err, contracts.ErrPublicInvalid) || errors.Is(err, contracts.ErrPublicConflict) ||
		errors.Is(err, contracts.ErrPublicForbidden) || errors.Is(err, contracts.ErrPublicUnauthorized) {
		return core.ErrConfigurationRejected
	}
	return err
}

func routeActual(v contracts.Route) (core.ConfigurationActual, error) {
	raw, err := json.Marshal(v.Target)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	canonical, err := canonicalJSON(raw)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"path": v.Path, "match": v.Match, "target_json": canonical},
		Outputs: map[string]any{"id": v.ID, "revision": float64(v.Revision)}}, nil
}
func (h *Route) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "router_route"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := routeInput(v); !ok {
		return diagnostic("INVALID_ROUTE", "target_json")
	}
	return nil
}
func (h *Route) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	if h == nil || h.API == nil || id == "" {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	value, err := h.API.Get(ctx, id)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	return routeActual(value)
}
func (h *Route) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	req, ok := routeInput(c.Desired)
	if h == nil || h.API == nil || !ok || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	req.OperationID = c.OperationID
	value, err := h.API.Create(ctx, req)
	if err != nil {
		return "", nil, routeMutationError(err)
	}
	actual, err := routeActual(value)
	return value.ID, actual.Outputs, err
}
func (h *Route) Update(ctx context.Context, id string, c core.ConfigurationChange) (map[string]any, error) {
	req, ok := routeInput(c.Desired)
	rev, valid := verifiedRevision(c.Actual)
	verifiedID, idOK := c.Actual.Outputs["id"].(string)
	if h == nil || h.API == nil || !ok || !valid || !idOK || id != verifiedID {
		return nil, core.ErrConfigurationRejected
	}
	current, err := h.API.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Revision != rev || current.Path != req.Path || current.Match != req.Match {
		return nil, core.ErrConfigurationRejected
	}
	value, err := h.API.Update(ctx, contracts.ConfigurationRouteUpdate{ID: id, Revision: rev, Target: req.Target})
	if errors.Is(err, contracts.ErrPublicConflict) || errors.Is(err, contracts.ErrPublicInvalid) {
		return nil, core.ErrConfigurationRejected
	}
	if err != nil {
		return nil, err
	}
	actual, err := routeActual(value)
	return actual.Outputs, err
}

var _ BoundDriver = (*Route)(nil)
