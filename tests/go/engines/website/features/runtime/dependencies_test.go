package runtime_test

import (
	"errors"
	"testing"

	"github.com/Zubrium/cdn/engines/website/features/runtime"
)

func TestDependencyResolverPinsVersionsDigestsAndAPIs(t *testing.T) {
	catalog := []runtime.Candidate{
		{FeatureID: "api", Version: "1.2.0", Digest: "sha256:api-120", APIVersion: "1.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"getProducts"}},
		{FeatureID: "api", Version: "1.3.0", Digest: "sha256:api-130", APIVersion: "1.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"getProducts"}},
		{FeatureID: "api", Version: "2.0.0", Digest: "sha256:api-200", APIVersion: "2.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"getProducts"}},
	}
	resolver, err := runtime.NewResolver(catalog)
	if err != nil {
		t.Fatal(err)
	}
	requirements := []runtime.Dependency{{FeatureID: "api", Range: "^1.0.0", APIVersion: "1.0.0", Exports: []string{"getProducts"}}}
	lock, err := resolver.Resolve(requirements, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(lock) != 1 || lock[0].Version != "1.3.0" || lock[0].Digest != "sha256:api-130" || lock[0].APIVersion != "1.0.0" {
		t.Fatalf("unexpected lock: %+v", lock)
	}

	previous := []runtime.LockEntry{{FeatureID: "api", Version: "1.2.0", Digest: "sha256:api-120", APIVersion: "1.0.0"}}
	retained, err := resolver.Resolve(requirements, previous)
	if err != nil || retained[0].Version != "1.2.0" || retained[0].Digest != "sha256:api-120" {
		t.Fatalf("compatible lock was not retained: lock=%+v err=%v", retained, err)
	}
}

func TestDependencyResolverRejectsUnsafeClosures(t *testing.T) {
	resolver, err := runtime.NewResolver([]runtime.Candidate{
		{FeatureID: "api", Version: "1.0.0", Digest: "sha256:a", APIVersion: "1.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"request"}, Depends: []runtime.Dependency{{FeatureID: "ui", Range: "^1.0.0", APIVersion: "1.0.0", Exports: []string{"render"}}}},
		{FeatureID: "ui", Version: "1.0.0", Digest: "sha256:b", APIVersion: "1.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"render"}, Depends: []runtime.Dependency{{FeatureID: "api", Range: "^1.0.0", APIVersion: "1.0.0", Exports: []string{"request"}}}},
		{FeatureID: "solo", Version: "1.0.0", Digest: "sha256:c", APIVersion: "1.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"read"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.Resolve([]runtime.Dependency{{FeatureID: "api", Range: "^1.0.0", APIVersion: "1.0.0", Exports: []string{"request"}}}, nil); !errors.Is(err, runtime.ErrCycle) {
		t.Fatalf("cycle: err=%v", err)
	}
	if _, err := resolver.Resolve([]runtime.Dependency{{FeatureID: "solo", Range: "^2.0.0", APIVersion: "1.0.0", Exports: []string{"read"}}}, nil); !errors.Is(err, runtime.ErrDependency) {
		t.Fatalf("unresolved range: err=%v", err)
	}
	conflict := []runtime.Dependency{
		{FeatureID: "solo", Range: "^1.0.0", APIVersion: "1.0.0", Exports: []string{"read"}},
		{FeatureID: "solo", Range: "^2.0.0", APIVersion: "1.0.0", Exports: []string{"read"}},
	}
	if _, err := resolver.Resolve(conflict, nil); !errors.Is(err, runtime.ErrDependency) {
		t.Fatalf("conflicting ranges: err=%v", err)
	}
	changed := []runtime.LockEntry{{FeatureID: "solo", Version: "1.0.0", Digest: "sha256:changed", APIVersion: "1.0.0"}}
	if _, err := resolver.Resolve([]runtime.Dependency{{FeatureID: "solo", Range: "^1.0.0", APIVersion: "1.0.0", Exports: []string{"read"}}}, changed); !errors.Is(err, runtime.ErrLock) {
		t.Fatalf("changed imported digest: err=%v", err)
	}
}

func TestDependencyResolverPinsTransitiveClosureAndChecksExportSurface(t *testing.T) {
	resolver, err := runtime.NewResolver([]runtime.Candidate{
		{FeatureID: "ui-kit", Version: "1.4.0", Digest: "sha256:ui", APIVersion: "1.2.0", Kind: runtime.ManifestKindProvider, Exports: []string{"mountButton", "hydrateButton"}},
		{FeatureID: "api", Version: "2.1.0", Digest: "sha256:api", APIVersion: "2.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"getProducts"},
			Depends: []runtime.Dependency{{FeatureID: "shared-data", Range: "^3.0.0", APIVersion: "1.0.0", Exports: []string{"parseProduct"}}}},
		{FeatureID: "shared-data", Version: "3.0.0", Digest: "sha256:data", APIVersion: "1.0.0", Kind: runtime.ManifestKindProvider, Exports: []string{"parseProduct"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	lock, err := resolver.Resolve([]runtime.Dependency{
		{FeatureID: "ui-kit", Range: "^1.0.0", APIVersion: "1.2.0", Exports: []string{"mountButton"}},
		{FeatureID: "api", Range: "^2.0.0", APIVersion: "2.0.0", Exports: []string{"getProducts"}},
	}, nil)
	if err != nil || len(lock) != 3 || lock[0].FeatureID != "api" || lock[1].FeatureID != "shared-data" || lock[2].FeatureID != "ui-kit" {
		t.Fatalf("unexpected deterministic dependency lock: %+v err=%v", lock, err)
	}
	if _, err := resolver.Resolve([]runtime.Dependency{{FeatureID: "ui-kit", Range: "^1.0.0", APIVersion: "1.2.0", Exports: []string{"removeEverything"}}}, nil); !errors.Is(err, runtime.ErrDependency) {
		t.Fatalf("undeclared export accepted: %v", err)
	}
	if _, err := resolver.Resolve([]runtime.Dependency{{FeatureID: "ui-kit", Range: "^1.0.0", APIVersion: "2.0.0", Exports: []string{"mountButton"}}}, nil); !errors.Is(err, runtime.ErrDependency) {
		t.Fatalf("API version mismatch accepted: %v", err)
	}
	if _, err := runtime.NewResolver([]runtime.Candidate{{FeatureID: "not-provider", Version: "1.0.0", Digest: "sha256:x", APIVersion: "1.0.0", Kind: runtime.ManifestKindPlacement}}); !errors.Is(err, runtime.ErrDependency) {
		t.Fatalf("placement candidate accepted as provider: %v", err)
	}
}

func web013DependencyLockIsDeterministicAndFailsClosed(t *testing.T) {
	TestDependencyResolverPinsVersionsDigestsAndAPIs(t)
	TestDependencyResolverRejectsUnsafeClosures(t)
}

func web025DependencyLockIsDeterministicAndFailsClosed(t *testing.T) {
	TestDependencyResolverPinsVersionsDigestsAndAPIs(t)
	TestDependencyResolverRejectsUnsafeClosures(t)
}
