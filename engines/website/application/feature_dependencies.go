package application

import (
	"context"
	"sort"

	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
)

// resolveSnapshotDependencyLock pins every transitive provider before the
// snapshot is written as ready. Root pins are placement packages; only their
// manifest-declared provider dependencies enter this lock.
func (s *Service) resolveSnapshotDependencyLock(ctx context.Context, rootPins map[string]string, previous []recorddata.AdminWebsiteFeatureDependencyLockEntry) ([]recorddata.AdminWebsiteFeatureDependencyLockEntry, error) {
	rootKeys := make([]string, 0, len(rootPins))
	for key := range rootPins {
		rootKeys = append(rootKeys, key)
	}
	sort.Strings(rootKeys)
	var requirements []featureruntime.Dependency
	for _, key := range rootKeys {
		version := rootPins[key]
		feature, manifest, err := s.loadFeatureManifest(ctx, key, version)
		if err != nil {
			return nil, err
		}
		if manifest.Kind != featureruntime.ManifestKindPlacement || feature.FeatureID != key || feature.Version != version {
			return nil, websiteapi.ErrInvalid
		}
		requirements = append(requirements, manifest.Dependencies...)
	}
	if len(requirements) == 0 {
		return []recorddata.AdminWebsiteFeatureDependencyLockEntry{}, nil
	}

	queue := make([]string, 0)
	queued := make(map[string]struct{})
	for _, requirement := range requirements {
		if _, ok := queued[requirement.FeatureID]; !ok {
			queue = append(queue, requirement.FeatureID)
			queued[requirement.FeatureID] = struct{}{}
		}
	}
	catalog := make([]featureruntime.Candidate, 0)
	loaded := make(map[string]struct{})
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key := queue[0]
		queue = queue[1:]
		if _, done := loaded[key]; done {
			continue
		}
		loaded[key] = struct{}{}
		cursor := ""
		for {
			page, err := s.listFeatureVersions(ctx, key, cursor, s.store.MaxPageSize())
			if err != nil {
				return nil, err
			}
			for _, feature := range page.Items {
				manifest, err := featureruntime.ValidateManifest(feature.Manifest, featureFileNames(feature.Files))
				if err != nil || manifest.Key != key || manifest.Kind != featureruntime.ManifestKindProvider {
					return nil, websiteapi.ErrUnavailable
				}
				candidate := featureruntime.Candidate{
					FeatureID: feature.FeatureID, Version: feature.Version, Digest: feature.Digest,
					APIVersion: manifest.APIVersion, Kind: manifest.Kind, Exports: append([]string(nil), manifest.Exports...),
					Depends: append([]featureruntime.Dependency(nil), manifest.Dependencies...),
				}
				catalog = append(catalog, candidate)
				for _, dependency := range manifest.Dependencies {
					if _, ok := queued[dependency.FeatureID]; !ok {
						queue = append(queue, dependency.FeatureID)
						queued[dependency.FeatureID] = struct{}{}
					}
				}
			}
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
	}
	resolver, err := featureruntime.NewResolver(catalog)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	prior := make([]featureruntime.LockEntry, len(previous))
	for index, entry := range previous {
		prior[index] = featureruntime.LockEntry{FeatureID: entry.FeatureID, Version: entry.Version, Digest: entry.Digest, APIVersion: entry.APIVersion}
	}
	lock, err := resolver.Resolve(requirements, prior)
	if err != nil {
		return nil, websiteapi.ErrInvalid
	}
	entries := make([]recorddata.AdminWebsiteFeatureDependencyLockEntry, len(lock))
	for index, entry := range lock {
		entries[index] = recorddata.AdminWebsiteFeatureDependencyLockEntry{
			FeatureID: entry.FeatureID, Version: entry.Version, Digest: entry.Digest, APIVersion: entry.APIVersion,
		}
	}
	return entries, nil
}

func (s *Service) loadFeatureManifest(ctx context.Context, featureID, version string) (websiteapi.FeatureVersion, featureruntime.Manifest, error) {
	if !identifierPattern.MatchString(featureID) || !featureVersionPattern.MatchString(version) {
		return websiteapi.FeatureVersion{}, featureruntime.Manifest{}, websiteapi.ErrInvalid
	}
	record, err := s.store.Get(ctx, websiterepo.FeatureVersionKey(featureID, version))
	if err != nil {
		return websiteapi.FeatureVersion{}, featureruntime.Manifest{}, mapCoreError(err)
	}
	feature, err := decodeFeatureVersionRecord(record, featureID, version)
	if err != nil {
		return websiteapi.FeatureVersion{}, featureruntime.Manifest{}, err
	}
	manifest, err := featureruntime.ValidateManifest(feature.Manifest, featureFileNames(feature.Files))
	if err != nil {
		return websiteapi.FeatureVersion{}, featureruntime.Manifest{}, websiteapi.ErrUnavailable
	}
	return feature, manifest, nil
}

func featureFileNames(files map[string]string) map[string]struct{} {
	paths := make(map[string]struct{}, len(files))
	for filePath := range files {
		paths[filePath] = struct{}{}
	}
	return paths
}
