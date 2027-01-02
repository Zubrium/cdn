package appconfig

import (
	"strings"
	"testing"

	routermodel "github.com/Zubrium/cdn/engines/router/features/routes/model"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestPublicRouterLeavesListenerExposureToDeployment(t *testing.T) {
	resolved := Resolved{
		Core: platform.RuntimeConfig{
			AccessGroups: map[string]platform.AccessLevel{"router_routes": platform.AccessLevelWrite},
			ModuleData:   platform.ModuleDataLimits{MaxSelectorValues: routermodel.MaxRoutePathSelectorValues},
		},
		RouterAPI: RouterAPISettings{
			ServiceCredential:   "router-service-credential",
			PublicListenAddress: "0.0.0.0:8081",
		},
	}
	plan := platform.BuildPlan{Components: []string{"engine.router", "public.router"}}
	if err := resolved.ValidateBuildPlan(plan); err != nil {
		t.Fatalf("Router must leave listener exposure and proxy topology to deployment configuration: %v", err)
	}
}

func TestBuildProfileParticipatesInCoordinatorFingerprint(t *testing.T) {
	resolved := Resolved{CoordinatorFingerprint: strings.Repeat("a", 64)}
	firstPlan := platform.BuildPlan{Components: []string{"core", "engine.loader"}}
	reorderedPlan := platform.BuildPlan{Components: []string{"engine.loader", "core"}}
	secondPlan := platform.BuildPlan{Components: []string{"core", "engine.loader", "worker.archive"}}

	first, err := resolved.WithBuildPlan(firstPlan)
	if err != nil {
		t.Fatal(err)
	}
	reordered, err := resolved.WithBuildPlan(reorderedPlan)
	if err != nil || reordered.CoordinatorFingerprint != first.CoordinatorFingerprint {
		t.Fatalf("component order changed the build fingerprint: same=%v err=%v", reordered.CoordinatorFingerprint == first.CoordinatorFingerprint, err)
	}
	second, err := resolved.WithBuildPlan(secondPlan)
	if err != nil || second.CoordinatorFingerprint == first.CoordinatorFingerprint {
		t.Fatalf("different compiled components shared a fingerprint: same=%v err=%v", second.CoordinatorFingerprint == first.CoordinatorFingerprint, err)
	}
}
