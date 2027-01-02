//go:build full && !devfixtures && !router

package composition

import (
	"context"
	"slices"
	"testing"
	"time"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestFullProfileRegistersEngineContractsAndOperations(t *testing.T) {
	r := NewProfileRegistry(platform.NewRegistry())
	if err := RegisterProfile(r); err != nil {
		t.Fatal(err)
	}
	groups := map[string]bool{}
	for _, descriptor := range r.ComponentDescriptors() {
		if descriptor.Kind == "engine" && len(descriptor.AccessGroups) == 0 && descriptor.ID != "engine.loader" {
			t.Errorf("%s has no static profile metadata", descriptor.ID)
		}
		for _, group := range descriptor.AccessGroups {
			groups[group] = true
		}
	}
	for _, group := range []string{"features", "content", "router_routes", "forms_schemas", "forms_submissions"} {
		if !groups[group] {
			t.Errorf("full profile did not declare engine access group %q: %v", group, groups)
		}
	}
}

func TestFullProfileRegistersRouterTaskClass(t *testing.T) {
	selected := make(map[string]struct{})
	for _, component := range GeneratedBuildPlan().Components {
		selected[component] = struct{}{}
	}
	if classes := compiledWorkerClasses(selected); !slices.Contains(classes, "engine.router") {
		t.Fatalf("Router publication and retirement pool class is missing: %v", classes)
	}
}

func TestFullProfileCompilesWebsiteBuildAndPrerenderHandlers(t *testing.T) {
	selected := map[string]struct{}{
		"core": {}, "engine.website": {}, "worker.prerender": {},
	}
	config := appconfig.Resolved{}
	config.Coordinator.MaxAttempts = 3
	config.Scales.WorkerPools.Prerender.Enabled = true
	config.Scales.WorkerPools.Publication.Enabled = true
	operations, err := registerWorkerHandlers(selected, config, &coreComponent{}, nil)
	if err != nil {
		t.Fatalf("compile task operations: %v", err)
	}
	if _, exists := operations[contracts.Key{ID: "build-page", Version: prerendercontract.BuildContractVersion}]; !exists {
		t.Fatalf("Website operation missing from static DataBus bindings: %v", operations)
	}
	child, exists := operations[contracts.Key{ID: "render-page", Version: prerendercontract.WorkerContractVersion}]
	if !exists || child.TaskClass != "worker.prerender" {
		t.Fatalf("prerender child binding missing or misclassified: %+v", operations)
	}
	if classes := compiledWorkerClasses(selected); len(classes) != 2 {
		t.Fatalf("compiled worker classes must include disabled classes too: %v", classes)
	}
}

func TestFullProfileEnablesWebsiteBuildOnlyWithAllRuntimeDependencies(t *testing.T) {
	config := appconfig.Resolved{}
	config.Prerender.Enabled = true
	selected := map[string]struct{}{
		"core": {}, "engine.website": {}, "engine.content": {}, "engine.router": {}, "worker.prerender": {},
	}
	if !websiteBuildRouteEnabledFor(selected, config) {
		t.Fatal("full Website build profile was disabled with all required dependencies")
	}
	for _, missing := range []string{"core", "engine.content", "engine.router", "worker.prerender"} {
		partial := make(map[string]struct{}, len(selected)-1)
		for id := range selected {
			if id != missing {
				partial[id] = struct{}{}
			}
		}
		if websiteBuildRouteEnabledFor(partial, config) {
			t.Errorf("Website build enabled without %s", missing)
		}
	}
	config.Prerender.Enabled = false
	if websiteBuildRouteEnabledFor(selected, config) {
		t.Fatal("Website build enabled when prerender configuration is disabled")
	}
}

func TestFullProfileDisabledClassKeepsResolvableFailClosedBinding(t *testing.T) {
	selected := map[string]struct{}{
		"core": {}, "engine.website": {}, "worker.prerender": {},
	}
	config := appconfig.Resolved{}
	config.Coordinator.MaxAttempts = 3
	config.Scales.WorkerPools.Publication.Enabled = true
	operations, err := registerWorkerHandlers(selected, config, &coreComponent{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	child, exists := operations[contracts.Key{ID: "render-page", Version: prerendercontract.WorkerContractVersion}]
	if !exists || child.TaskClass != "worker.prerender" {
		t.Fatalf("disabled prerender child binding is not resolvable: %+v", operations)
	}
	if _, err := child.Handler(context.Background(), contracts.OperationTask{}); err == nil {
		t.Fatal("disabled prerender handler executed work")
	}
}

func TestFullProfileBuildsOnlyEnabledIsolatedPools(t *testing.T) {
	selected := map[string]struct{}{
		"core": {}, "worker.media": {}, "worker.prerender": {},
	}
	config := appconfig.Resolved{}
	config.Coordinator.MaxAttempts = 3
	config.Scales.WorkerPools.Media = appconfig.ResolvedWorkerPool{Enabled: true, Limit: 2,
		PollInterval: time.Millisecond, TaskTimeout: time.Minute, LeaseDuration: 4 * time.Second}
	if _, err := workerTaskPools(config, nil, nil); err == nil {
		t.Fatal("workerTaskPools accepted a nil dispatcher for an enabled pool")
	}
	config.Scales.WorkerPools.Prerender = config.Scales.WorkerPools.Media
	operations, err := registerWorkerHandlers(selected, config, &coreComponent{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != 2 {
		t.Fatalf("expected media and prerender registry bindings, got %v", operations)
	}
	pools, err := workerTaskPools(config, nil, operations)
	if err == nil || len(pools) != 0 {
		t.Fatalf("workerTaskPools built pools without a dispatcher: %+v %v", pools, err)
	}
	if classes := compiledWorkerClasses(selected); len(classes) != 2 {
		t.Fatalf("compiled worker classes must include disabled classes too: %v", classes)
	}
}
