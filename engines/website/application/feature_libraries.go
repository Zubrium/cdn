package application

import (
	"context"
	"encoding/json"
	"reflect"

	runtime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

const maxLibraryCatalog = 4096

// lockFeaturePage resolves only manifest-declared libraries. The caller supplies
// the previous immutable snapshot, never a client-selected lock.
func (s *Service) lockFeaturePage(ctx context.Context, config *wire.PageConfig, previous *wire.PageConfig) error {
	prior := []wire.LibraryPin{}
	if previous != nil && previous.DependencyLock != nil {
		prior = previous.DependencyLock
	}
	if config.DependencyLock != nil && !reflect.DeepEqual(config.DependencyLock, prior) {
		return websiteapi.ErrConflict
	}
	catalog := &pinnedTreeCatalog{ctx: ctx, store: s.store, cache: make(map[wire.Pin]wire.Capabilities)}
	requirements := []runtime.Dependency{}
	for _, placement := range config.Tree.Placements {
		caps, err := catalog.Capabilities(placement.Feature)
		if err != nil {
			return websiteapi.ErrInvalid
		}
		for _, dep := range caps.Dependencies {
			requirements = append(requirements, runtime.Dependency{FeatureID: dep.Key, Range: dep.Range, APIVersion: dep.APIVersion})
		}
	}
	if len(requirements) == 0 {
		config.DependencyLock = []wire.LibraryPin{}
		return nil
	}
	if s.store.MaxPageSize() < 1 {
		return websiteapi.ErrUnavailable
	}
	var candidates []runtime.Candidate
	cursor := ""
	seen := map[string]bool{}
	total := 0
	for {
		page, err := s.listFeatureVersions(ctx, "", cursor, s.store.MaxPageSize())
		if err != nil {
			return err
		}
		total += len(page.Items)
		if total > maxLibraryCatalog {
			return websiteapi.ErrTooLarge
		}
		for _, item := range page.Items {
			var manifest runtime.Manifest
			if json.Unmarshal(item.Manifest, &manifest) != nil || manifest.Composition == nil {
				return websiteapi.ErrUnavailable
			}
			caps := manifest.Composition
			if len(caps.Exports) == 0 {
				continue
			}
			deps := make([]runtime.Dependency, 0, len(caps.Dependencies))
			for _, dep := range caps.Dependencies {
				deps = append(deps, runtime.Dependency{FeatureID: dep.Key, Range: dep.Range, APIVersion: dep.APIVersion})
			}
			candidates = append(candidates, runtime.Candidate{FeatureID: item.FeatureID, Version: item.Version,
				Digest: item.Digest, APIVersion: caps.LibraryAPI, Depends: deps})
		}
		if page.NextCursor == "" {
			break
		}
		if seen[page.NextCursor] {
			return websiteapi.ErrUnavailable
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	resolver, err := runtime.NewResolver(candidates)
	if err != nil {
		return websiteapi.ErrInvalid
	}
	previousPins := make([]runtime.LockEntry, 0, len(prior))
	for _, pin := range prior {
		previousPins = append(previousPins, runtime.LockEntry{FeatureID: pin.Key, Version: pin.Version, Digest: pin.Digest, APIVersion: pin.APIVersion})
	}
	locked, err := resolver.Resolve(requirements, previousPins)
	if err != nil {
		return websiteapi.ErrConflict
	}
	config.DependencyLock = make([]wire.LibraryPin, 0, len(locked))
	for _, pin := range locked {
		config.DependencyLock = append(config.DependencyLock, wire.LibraryPin{Key: pin.FeatureID, Version: pin.Version, Digest: pin.Digest, APIVersion: pin.APIVersion})
	}
	return nil
}

func (s *Service) pinnedParentConfig(ctx context.Context, config wire.PageConfig) (*wire.PageConfig, error) {
	if config.Inheritance == nil {
		return nil, nil
	}
	pin := config.Inheritance.Parent
	snapshot, _, err := s.snapshotInPage(ctx, pin.PageID, pin.SnapshotID)
	if err != nil {
		return nil, err
	}
	if snapshot.Payload == nil {
		return nil, websiteapi.ErrUnavailable
	}
	parent, ok, err := decodeFeaturePage(snapshot.Payload.Config)
	if err != nil || !ok {
		return nil, websiteapi.ErrConflict
	}
	return &parent, nil
}

// validatePinnedFeatureLibraries replays resolution using only the snapshot's
// exact providers. It cannot select a newer catalog version during a build.
func validatePinnedFeatureLibraries(ctx context.Context, store RecordStore, config wire.PageConfig) error {
	if config.DependencyLock == nil {
		return websiteapi.ErrConflict
	}
	catalog := &pinnedTreeCatalog{ctx: ctx, store: store, cache: make(map[wire.Pin]wire.Capabilities)}
	requirements := []runtime.Dependency{}
	for _, placement := range config.Tree.Placements {
		caps, err := catalog.Capabilities(placement.Feature)
		if err != nil {
			return websiteapi.ErrConflict
		}
		for _, dep := range caps.Dependencies {
			requirements = append(requirements, runtime.Dependency{FeatureID: dep.Key, Range: dep.Range, APIVersion: dep.APIVersion})
		}
	}
	candidates := make([]runtime.Candidate, 0, len(config.DependencyLock))
	previous := make([]runtime.LockEntry, 0, len(config.DependencyLock))
	for _, pin := range config.DependencyLock {
		caps, err := catalog.Capabilities(wire.Pin{Key: pin.Key, Version: pin.Version, Digest: pin.Digest})
		if err != nil || caps.LibraryAPI != pin.APIVersion || len(caps.Exports) == 0 {
			return websiteapi.ErrConflict
		}
		deps := make([]runtime.Dependency, 0, len(caps.Dependencies))
		for _, dep := range caps.Dependencies {
			deps = append(deps, runtime.Dependency{FeatureID: dep.Key, Range: dep.Range, APIVersion: dep.APIVersion})
		}
		candidates = append(candidates, runtime.Candidate{FeatureID: pin.Key, Version: pin.Version, Digest: pin.Digest, APIVersion: pin.APIVersion, Depends: deps})
		previous = append(previous, runtime.LockEntry{FeatureID: pin.Key, Version: pin.Version, Digest: pin.Digest, APIVersion: pin.APIVersion})
	}
	resolver, err := runtime.NewResolver(candidates)
	if err != nil {
		return websiteapi.ErrConflict
	}
	resolved, err := resolver.Resolve(requirements, previous)
	if err != nil || !reflect.DeepEqual(resolved, previous) {
		return websiteapi.ErrConflict
	}
	return nil
}
