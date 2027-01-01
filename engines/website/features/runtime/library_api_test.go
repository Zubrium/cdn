package runtime

import (
	"errors"
	"testing"
)

func TestResolverSelectsCompatibleLibraryAPI(t *testing.T) {
	resolver, err := NewResolver([]Candidate{
		{FeatureID: "button", Version: "1.2.0", Digest: "old", APIVersion: "v1"},
		{FeatureID: "button", Version: "1.9.0", Digest: "new", APIVersion: "v2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	lock, err := resolver.Resolve([]Dependency{{FeatureID: "button", Range: "^1.0.0", APIVersion: "v1"}}, nil)
	if err != nil || len(lock) != 1 || lock[0].Version != "1.2.0" {
		t.Fatalf("lock=%+v err=%v", lock, err)
	}
	_, err = resolver.Resolve([]Dependency{{FeatureID: "button", Range: "^1.0.0", APIVersion: "v3"}}, nil)
	if !errors.Is(err, ErrDependency) {
		t.Fatalf("expected incompatible API, got %v", err)
	}
}
