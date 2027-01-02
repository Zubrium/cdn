package productconfig

import (
	"context"
	"errors"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type formBindingProbe struct {
	contracts.PublicFormsVisitor
	binding contracts.PublicFormBinding
	err     error
}

func (p *formBindingProbe) ValidatePublicForm(_ context.Context, b contracts.PublicFormBinding) error {
	p.binding = b
	return p.err
}

func TestFormRoutePinsAndValidatesSchema(t *testing.T) {
	const id = "5dc48f3e-df35-4f97-ae86-d73063fa2571"
	v := map[string]any{"path": "/forms/contact/session", "operation_id": "public.form-session",
		"form_id": id, "schema_version": float64(3), "enabled": true}
	input, binding, ok := formRouteInput(v)
	if !ok || binding.FormID != id || binding.SchemaVersion != 3 {
		t.Fatal("valid form route rejected")
	}
	req, ok := routeInput(input)
	if !ok || req.Match != contracts.MatchExact || req.Target.OperationID != "public.form-session" {
		t.Fatal("invalid native target")
	}
	probe := &formBindingProbe{err: errors.New("unavailable")}
	route := &FormRoute{Router: &RouteProbe{}, Forms: probe}
	if len(route.Validate(context.Background(), "", "router_form_route.session", v)) == 0 || probe.binding != binding {
		t.Fatal("unavailable form accepted")
	}
	probe.err = nil
	if len(route.Validate(context.Background(), "", "router_form_route.session", v)) != 0 {
		t.Fatal("valid binding rejected")
	}
	for field, value := range map[string]any{"operation_id": "public.other", "form_id": "bad", "schema_version": float64(0), "enabled": false} {
		old := v[field]
		v[field] = value
		if _, _, ok := formRouteInput(v); ok {
			t.Fatalf("invalid %s accepted", field)
		}
		v[field] = old
	}
}

type RouteProbe struct{}

func (*RouteProbe) Get(context.Context, string) (contracts.Route, error) {
	return contracts.Route{}, nil
}
func (*RouteProbe) Create(context.Context, contracts.ConfigurationRouteCreate) (contracts.Route, error) {
	return contracts.Route{}, nil
}
func (*RouteProbe) Update(context.Context, contracts.ConfigurationRouteUpdate) (contracts.Route, error) {
	return contracts.Route{}, nil
}
