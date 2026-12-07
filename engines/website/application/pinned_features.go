package application

import (
	"context"
	"encoding/json"
	"sort"

	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/prerender"
)

type pinnedFeaturePackage struct {
	Build    websiteapi.FeatureVersion
	Manifest featureruntime.Manifest
}

// loadSnapshotFeaturePackages verifies the placement pins and provider lock
// against immutable catalog records, then re-resolves the declared closure
// using only those exact provider builds.
func loadSnapshotFeaturePackages(ctx context.Context, store RecordStore, rootPins map[string]string, dependencyLock []recorddata.AdminWebsiteFeatureDependencyLockEntry) (map[string]pinnedFeaturePackage, error) {
	if store == nil || dependencyLock == nil || !validFeatureDependencyLock(dependencyLock) {
		return nil, websiteapi.ErrUnavailable
	}
	combined := make(map[string]string, len(rootPins)+len(dependencyLock))
	kinds := make(map[string]string, len(rootPins)+len(dependencyLock))
	for key, version := range rootPins {
		if !identifierPattern.MatchString(key) || !featureVersionPattern.MatchString(version) {
			return nil, websiteapi.ErrUnavailable
		}
		combined[key], kinds[key] = version, featureruntime.ManifestKindPlacement
	}
	lockByID := make(map[string]recorddata.AdminWebsiteFeatureDependencyLockEntry, len(dependencyLock))
	for _, entry := range dependencyLock {
		if _, collision := combined[entry.FeatureID]; collision {
			return nil, websiteapi.ErrUnavailable
		}
		combined[entry.FeatureID], kinds[entry.FeatureID] = entry.Version, featureruntime.ManifestKindProvider
		lockByID[entry.FeatureID] = entry
	}
	keys := make([]string, 0, len(combined))
	for key := range combined {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	packages := make(map[string]pinnedFeaturePackage, len(keys))
	candidates := make([]featureruntime.Candidate, 0, len(dependencyLock))
	var requirements []featureruntime.Dependency
	for _, key := range keys {
		version := combined[key]
		record, err := store.Get(ctx, websiterepo.FeatureVersionKey(key, version))
		if err != nil {
			return nil, mapCoreError(err)
		}
		build, err := decodeFeatureVersionRecord(record, key, version)
		if err != nil {
			return nil, websiteapi.ErrUnavailable
		}
		if expected, locked := lockByID[key]; locked && expected.Digest != build.Digest {
			return nil, websiteapi.ErrConflict
		}
		manifest, err := featureruntime.ValidateManifest(build.Manifest, featureFileNames(build.Files))
		if err != nil || manifest.Key != key || manifest.Version != version || manifest.Kind != kinds[key] {
			return nil, websiteapi.ErrUnavailable
		}
		packages[key] = pinnedFeaturePackage{Build: build, Manifest: manifest}
		if kinds[key] == featureruntime.ManifestKindPlacement {
			requirements = append(requirements, manifest.Dependencies...)
			continue
		}
		entry := lockByID[key]
		if manifest.APIVersion != entry.APIVersion {
			return nil, websiteapi.ErrConflict
		}
		candidates = append(candidates, featureruntime.Candidate{
			FeatureID: key, Version: version, Digest: build.Digest, APIVersion: manifest.APIVersion,
			Kind: manifest.Kind, Exports: append([]string(nil), manifest.Exports...),
			Depends: append([]featureruntime.Dependency(nil), manifest.Dependencies...),
		})
	}
	resolver, err := featureruntime.NewResolver(candidates)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	locked := make([]featureruntime.LockEntry, len(dependencyLock))
	for index, entry := range dependencyLock {
		locked[index] = featureruntime.LockEntry{FeatureID: entry.FeatureID, Version: entry.Version, Digest: entry.Digest, APIVersion: entry.APIVersion}
	}
	resolved, err := resolver.Resolve(requirements, locked)
	if err != nil || len(resolved) != len(locked) {
		return nil, websiteapi.ErrUnavailable
	}
	for index := range resolved {
		if resolved[index] != locked[index] {
			return nil, websiteapi.ErrUnavailable
		}
	}
	return packages, nil
}

func pinnedFeatureDigests(packages map[string]pinnedFeaturePackage) (string, string, error) {
	packageDigests := make(map[string]string, len(packages))
	lockDigests := make(map[string]string, len(packages))
	for key, item := range packages {
		filePaths := make([]string, 0, len(item.Build.Files))
		for filePath := range item.Build.Files {
			filePaths = append(filePaths, filePath)
		}
		sort.Strings(filePaths)
		fileIDs := make([]string, 0, len(filePaths))
		for _, filePath := range filePaths {
			fileIDs = append(fileIDs, item.Build.Files[filePath])
		}
		packageDigest, err := prerender.FeatureManifestDigest(item.Build.Manifest, fileIDs)
		if err != nil {
			return "", "", err
		}
		packageDigests[key] = packageDigest
		lockPayload, err := jsonMarshalFeatureLock(key, item.Build, item.Manifest)
		if err != nil {
			return "", "", err
		}
		lockDigests[key] = prerender.HexDigest(lockPayload)
	}
	packageDigest, err := prerender.MergeInputDigests(packageDigests)
	if err != nil {
		return "", "", err
	}
	lockDigest, err := prerender.MergeInputDigests(lockDigests)
	if err != nil {
		return "", "", err
	}
	return packageDigest, lockDigest, nil
}

func jsonMarshalFeatureLock(key string, build websiteapi.FeatureVersion, manifest featureruntime.Manifest) ([]byte, error) {
	return json.Marshal(struct {
		FeatureID  string            `json:"feature_id"`
		Version    string            `json:"version"`
		Digest     string            `json:"digest"`
		Kind       string            `json:"kind"`
		APIVersion string            `json:"api_version,omitempty"`
		Files      map[string]string `json:"files"`
	}{FeatureID: key, Version: build.Version, Digest: build.Digest, Kind: manifest.Kind,
		APIVersion: manifest.APIVersion, Files: build.Files})
}
