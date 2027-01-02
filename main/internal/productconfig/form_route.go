package productconfig

import (
	"context"
	"encoding/json"
	"math"

	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

// FormRoute binds a public operation to an explicitly pinned Forms schema.
type FormRoute struct {
	Router RouteAPI
	Forms  contracts.PublicFormsVisitor
}

func FormRouteDescriptor() (core.ConfigurationDescriptor, error) {
	d, err := descriptor("router_form_route", "router_routes", map[string]core.ConfigurationField{
		"path": scalar("string", true), "operation_id": scalar("string", true),
		"form_id": scalar("string", true), "schema_version": scalar("number", true),
		"enabled": scalar("boolean", true),
	}, map[string]core.ConfigurationField{"id": scalar("string", true), "revision": scalar("number", true)})
	d.Operations = []string{"create", "update"}
	return d, err
}

func formRouteInput(v map[string]any) (map[string]any, contracts.PublicFormBinding, bool) {
	path, a := v["path"].(string)
	op, b := v["operation_id"].(string)
	id, c := v["form_id"].(string)
	version, d := v["schema_version"].(float64)
	enabled, e := v["enabled"].(bool)
	binding := contracts.PublicFormBinding{FormID: id}
	p, err := contracts.NormalizePath(path)
	if !(a && b && c && d && e) || !enabled || err != nil || p != path || !validUUID(id) ||
		(op != "public.form-session" && op != "public.form-submit") ||
		version < 1 || version > 1<<53-1 || math.Trunc(version) != version {
		return nil, binding, false
	}
	binding.SchemaVersion = int64(version)
	if binding.Validate() != nil {
		return nil, binding, false
	}
	config, err := json.Marshal(map[string]any{"enabled": enabled, "form_id": id, "schema_version": binding.SchemaVersion})
	if err != nil {
		return nil, binding, false
	}
	target, err := json.Marshal(contracts.Target{Kind: contracts.TargetRegisteredOperation, OperationID: op, OperationConfig: config})
	if err != nil {
		return nil, binding, false
	}
	raw, err := canonicalJSON(target)
	if err != nil {
		return nil, binding, false
	}
	result := map[string]any{"path": path, "match": contracts.MatchExact, "target_json": raw}
	_, ok := routeInput(result)
	return result, binding, ok
}

func (h *FormRoute) checked(ctx context.Context, v map[string]any) (map[string]any, bool) {
	input, binding, ok := formRouteInput(v)
	if !ok || h == nil || h.Router == nil || h.Forms == nil || h.Forms.ValidatePublicForm(ctx, binding) != nil {
		return nil, false
	}
	return input, true
}

func (h *FormRoute) Validate(ctx context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "router_form_route"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := h.checked(ctx, v); !ok {
		return diagnostic("INVALID_FORM_ROUTE", "")
	}
	return nil
}

func (h *FormRoute) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	if h == nil || h.Router == nil || !validUUID(id) {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	r, err := h.Router.Get(ctx, id)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	var config struct {
		Enabled bool   `json:"enabled"`
		FormID  string `json:"form_id"`
		Version int64  `json:"schema_version"`
	}
	if r.Match != contracts.MatchExact || r.Target.Kind != contracts.TargetRegisteredOperation ||
		(r.Target.OperationID != "public.form-session" && r.Target.OperationID != "public.form-submit") ||
		json.Unmarshal(r.Target.OperationConfig, &config) != nil || !config.Enabled ||
		!validUUID(config.FormID) || config.Version < 1 || config.Version > 1<<53-1 {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{
		"path": r.Path, "operation_id": r.Target.OperationID, "enabled": true,
		"form_id": config.FormID, "schema_version": float64(config.Version),
	}, Outputs: map[string]any{"id": r.ID, "revision": float64(r.Revision)}}, nil
}

func (h *FormRoute) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	input, ok := h.checked(ctx, c.Desired)
	if !ok {
		return "", nil, core.ErrConfigurationRejected
	}
	c.Desired = input
	return (&Route{API: h.Router}).Create(ctx, c)
}

func (h *FormRoute) Update(ctx context.Context, id string, c core.ConfigurationChange) (map[string]any, error) {
	input, ok := h.checked(ctx, c.Desired)
	if !ok {
		return nil, core.ErrConfigurationRejected
	}
	c.Desired = input
	return (&Route{API: h.Router}).Update(ctx, id, c)
}

var _ BoundDriver = (*FormRoute)(nil)
