package composition

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/observability"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

type testApplicationReadiness bool

func (ready testApplicationReadiness) Ready() bool { return bool(ready) }

func assertSilentFailureStream(t *testing.T, source <-chan error) {
	t.Helper()
	if source == nil {
		t.Fatal("component exposed a nil failure stream")
	}
	select {
	case err, ok := <-source:
		t.Fatalf("component emitted an unexpected failure: ok=%t err=%v", ok, err)
	default:
	}
}

func TestMergeProfileAccessGroupsUnionsSourcesAndPreservesYAMLLevel(t *testing.T) {
	groups, err := mergeProfileAccessGroups(map[string]platform.AccessLevel{
		"router_routes": platform.AccessLevelNone,
		"integration":   platform.AccessLevelRead,
	}, []contracts.ComponentDescriptor{
		{ID: "engine.router", AccessGroups: []string{"router_routes"}},
		{ID: "engine.forms", AccessGroups: []string{"forms_schemas", "forms_submissions"}},
		{ID: "engine.content", AccessGroups: []string{"content"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]platform.AccessLevel{
		"router_routes":     platform.AccessLevelNone,
		"integration":       platform.AccessLevelRead,
		"forms_schemas":     platform.AccessLevelWrite,
		"forms_submissions": platform.AccessLevelWrite,
		"content":           platform.AccessLevelWrite,
	}
	if len(groups) != len(want) {
		t.Fatalf("merged groups = %#v, want %#v", groups, want)
	}
	for key, level := range want {
		if groups[key] != level {
			t.Errorf("merged level for %q = %d, want %d", key, groups[key], level)
		}
	}
}

func TestMergeProfileAccessGroupsRejectsInvalidEngineDeclaration(t *testing.T) {
	if _, err := mergeProfileAccessGroups(nil, []contracts.ComponentDescriptor{{ID: "engine.example", AccessGroups: []string{"invalid group"}}}); err == nil {
		t.Fatal("invalid engine group declaration was accepted")
	}
}

func TestWebsiteCanRequestOnlyFeatureAndConfiguredWorkflowGrants(t *testing.T) {
	descriptors := []contracts.ComponentDescriptor{{ID: "engine.website", AccessGroups: []string{"features"}}}
	selected := map[string]struct{}{"engine.website": {}, "engine.publication": {}}
	configured := map[string]platform.AccessLevel{
		"features": platform.AccessLevelWrite, "site_jobs": platform.AccessLevelRead, "unrelated": platform.AccessLevelWrite,
	}
	groups := moduleCoreAccessGroups(descriptors, selected, configured, "site_jobs", nil)
	if got := groups["engine.website"]; !slices.Equal(got, []string{"features", "site_jobs"}) {
		t.Fatalf("Website access groups = %v, want features and site_jobs", got)
	}
}

func TestPublicUploadUsesOnlyStartupDeclaredDestinationGroups(t *testing.T) {
	descriptors := []contracts.ComponentDescriptor{
		{ID: "engine.router", AccessGroups: []string{"router_routes"}},
		{ID: "engine.forms", AccessGroups: []string{"forms_schemas", "forms_submissions"}},
		{ID: "engine.website", AccessGroups: []string{"features"}},
	}
	selected := map[string]struct{}{"engine.router": {}, "engine.forms": {}, "engine.website": {}}
	groups := map[string]platform.AccessLevel{"attachments": platform.AccessLevelWrite, "features": platform.AccessLevelWrite}
	destinations := []string{"attachments"}
	for _, enabled := range []bool{false, true} {
		if enabled {
			selected["public.form-upload"] = struct{}{}
		}
		scopes := moduleCoreAccessGroups(descriptors, selected, groups, "unused", destinations)
		for _, module := range []string{"engine.router", "engine.forms"} {
			if allowed := scopes[module]; slices.Contains(allowed, "attachments") != enabled || slices.Contains(allowed, "features") {
				t.Errorf("%s access groups with public upload %v: %v", module, enabled, allowed)
			}
		}
		if allowed := scopes["engine.website"]; !slices.Equal(allowed, []string{"features"}) {
			t.Errorf("Website access scope changed: %v", allowed)
		}
	}
}

func TestEnabledPublicationCanStartItsOwnWorkflows(t *testing.T) {
	bindings := coreWorkflowOperationBindings(&coreComponent{}, map[string]struct{}{"engine.publication": {}})
	publication, ok := bindings["main.publication"].(coreWorkflowOperations)
	if !ok || publication.owner != "engine.publication" {
		t.Fatal("publication caller is missing its scoped Coordinator capability")
	}
	if _, grantsAllAdminRequests := bindings["admin.api"]; grantsAllAdminRequests {
		t.Fatal("general Admin API must not receive the publication workflow capability")
	}
}

func TestComponentLifecycleAdaptersFailClosedBeforeInitialization(t *testing.T) {
	ctx := context.Background()
	var core *coreComponent
	if err := core.Ready(ctx); err == nil {
		t.Fatal("Core component reported ready before runtime startup")
	}
	if err := core.ActivateAfterComponents(ctx); !errors.Is(err, contracts.ErrWorkflowUnavailable) {
		t.Fatalf("uninitialized Core activated Coordinator: %v", err)
	}
	if err := core.QuiesceBeforeComponents(ctx); err != nil {
		t.Fatalf("quiescing an uninitialized Core failed: %v", err)
	}
	if err := core.Stop(ctx); err != nil || core.IsReady() {
		t.Fatalf("stopping an uninitialized Core: err=%v ready=%t", err, core.IsReady())
	}
	assertSilentFailureStream(t, core.Errors())

	loader := &loaderComponent{}
	if err := loader.Start(ctx); err == nil {
		t.Fatal("Loader started without a Core capability")
	}
	if err := loader.Ready(ctx); err == nil || loader.IsReady() {
		t.Fatalf("uninitialized Loader state: err=%v ready=%t", err, loader.IsReady())
	}
	if err := loader.Stop(ctx); err != nil {
		t.Fatalf("stopping an uninitialized Loader failed: %v", err)
	}

	var health *healthComponent
	if health.IsReady() {
		t.Fatal("nil health listener reported ready")
	}
}

func TestHeadlessCompositionRejectsRetiredAdminComponents(t *testing.T) {
	resolved := appconfig.Resolved{}
	resolved.Scales.Bus.MaxInFlight = 8
	plan := platform.BuildPlan{Components: []string{"core", "engine.loader", "composition.health"}}
	registry, core, loader, health, err := registerComponents(resolved, plan, nil)
	if err != nil || registry == nil || core == nil || loader == nil || health == nil {
		t.Fatalf("headless registration: %v", err)
	}
	plan.Components = append(plan.Components, "admin.files")
	if _, _, _, _, err := registerComponents(resolved, plan, nil); err == nil {
		t.Fatal("retired Admin component accepted")
	}
	if _, _, _, _, err := registerComponents(resolved, platform.BuildPlan{}, nil); !errors.Is(err, platform.ErrCoordinatorInputInvalid) {
		t.Fatalf("empty plan: %v", err)
	}
}

// TestComponentRegistrationWiresObservers guards the production metric path:
// Core cache and Loader admission observers must come from the same deployed
// observer, and registration must not invent one when composition has none.
func TestComponentRegistrationWiresObserversIntoCoreAndLoader(t *testing.T) {
	observer, err := observability.New(observability.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = observer.Close(context.Background()) })
	plan := platform.BuildPlan{Components: []string{"core", "engine.loader", "composition.health"}}
	resolved := appconfig.Resolved{}
	resolved.Scales.Bus.MaxInFlight = 8

	_, core, loader, _, err := registerComponents(resolved, plan, observer)
	if err != nil {
		t.Fatalf("register composition with observer: %v", err)
	}
	if core.observer == nil || loader.observer == nil {
		t.Fatalf("observer was not wired into the metrics paths: core=%t loader=%t", core.observer != nil, loader.observer != nil)
	}

	_, coreWithout, loaderWithout, _, err := registerComponents(resolved, plan, nil)
	if err != nil {
		t.Fatalf("register composition without observer: %v", err)
	}
	if coreWithout.observer != nil || loaderWithout.observer != nil {
		t.Fatal("registration silently invented an observer instead of failing closed at Start")
	}
}

func TestComponentRegistrationFailsClosedForUnimplementedSelectedAPIs(t *testing.T) {
	plan := platform.BuildPlan{Components: []string{"core", "engine.loader", "composition.health", "engine.unknown"}}
	resolved := appconfig.Resolved{}
	resolved.Scales.Bus.MaxInFlight = 8
	_, _, _, _, err := registerComponents(resolved, plan, nil)
	if err == nil || !strings.Contains(err.Error(), "has no runtime implementation") {
		t.Fatalf("unimplemented component was silently omitted instead of failing startup: %v", err)
	}
}
