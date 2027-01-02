//go:build !full && !devfixtures && !router

package composition

import (
	"errors"
	platform "github.com/Zubrium/core/v3/presentation/lib"
	"strings"
	"testing"
)

func TestCoreProfileDoesNotEnableEngines(t *testing.T) {
	plan := BuildPlan()
	selected := make(map[string]bool, len(plan.Components))
	for _, component := range plan.Components {
		selected[component] = true
	}
	if !selected["engine.loader"] || !selected["composition.health"] {
		t.Fatalf("minimal profile requires Loader and private health: %v", plan.Components)
	}
	for id := range selected {
		if strings.HasPrefix(id, "admin.") || strings.HasPrefix(id, "public.") {
			t.Fatalf("minimal profile exposes %s", id)
		}
	}
	r := NewProfileRegistry(platform.NewRegistry())
	if err := RegisterProfile(r); err != nil {
		t.Fatal(err)
	}
	for _, descriptor := range r.ComponentDescriptors() {
		if descriptor.ID != "engine.loader" {
			t.Errorf("minimal profile unexpectedly declares component %q", descriptor.ID)
		}
		if len(descriptor.AccessGroups) != 1 || descriptor.AccessGroups[0] != "loader_settings" {
			t.Errorf("Loader access groups = %v, want loader_settings", descriptor.AccessGroups)
		}
	}
	for _, name := range []string{"router", "website", "content", "forms"} {
		if err := r.core.Lookup(name); !errors.Is(err, platform.ErrUnavailable) {
			t.Fatalf("%s unexpectedly available: %v", name, err)
		}
	}
}
