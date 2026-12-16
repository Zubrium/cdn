package application

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"sort"
	"strings"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	"github.com/Zubrium/cdn/engines/website/features/design"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	prerender "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

// BuildFileMetadataCapability reads immutable metadata through the scoped Core
// file capability. It does not expose storage paths or file bytes.
type BuildFileMetadataCapability interface {
	StatFile(context.Context, platform.Session, string) (platform.File, error)
}

// BuildPlanResolver resolves the complete render-plan inputs for one route.
// It is required for build creation and acknowledgement recovery.
type BuildPlanResolver interface {
	ResolveBuildPlan(context.Context, websiteapi.Snapshot, prerender.TrustedInput) (prerender.Plan, error)
}

type ModuleBuildPlanResolver struct {
	store                 RecordStore
	content               ContentBuildProjectionResolver
	files                 BuildFileMetadataCapability
	mediaProcessorVersion string
}

func NewModuleBuildPlanResolver(store RecordStore, content ContentBuildProjectionResolver, files BuildFileMetadataCapability, mediaProcessorVersion string) (*ModuleBuildPlanResolver, error) {
	if !validInterface(store) || !validInterface(content) || !validInterface(files) {
		return nil, errConfigInvalid
	}
	if mediaProcessorVersion != "" && !identifierPattern.MatchString(mediaProcessorVersion) {
		return nil, errConfigInvalid
	}
	return &ModuleBuildPlanResolver{store: store, content: content, files: files,
		mediaProcessorVersion: mediaProcessorVersion}, nil
}

func (resolver *ModuleBuildPlanResolver) ResolveBuildPlan(ctx context.Context, snapshot websiteapi.Snapshot, input prerender.TrustedInput) (prerender.Plan, error) {
	if resolver == nil || !validInterface(resolver.store) || !validInterface(resolver.content) || !validInterface(resolver.files) ||
		ctx == nil || ctx.Err() != nil || snapshot.Payload == nil || snapshot.State != "ready" || snapshot.ID != input.SnapshotID ||
		snapshot.Revision != input.SnapshotRevision || snapshot.Digest != input.SnapshotDigest ||
		prerender.ValidateTrustedInput(input) != nil {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	pageProjection, err := snapshotPageFromConfig(snapshot.Payload.Config)
	configPins, pinsErr := featurePinsFromConfig(snapshot.Payload.Config)
	if err != nil || pinsErr != nil || pageProjection.ID != snapshot.PageID || !sameFeaturePins(configPins, snapshot.FeaturePins) {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	if config, tree, err := decodeFeaturePage(snapshot.Payload.Config); err != nil {
		return prerender.Plan{}, err
	} else if tree {
		if err := validatePinnedFeatureLibraries(ctx, resolver.store, config); err != nil {
			return prerender.Plan{}, err
		}
	}
	var shellConfiguration documentshell.DocumentShell
	if input.Version == prerender.TrustedInputVersion {
		shellRevision, shellDigest, config, shellErr := resolveDocumentShellBuildPin(ctx, resolver.store, &input.DocumentShellRevision)
		if shellErr != nil || shellRevision != input.DocumentShellRevision || shellDigest != input.DocumentShellDigest {
			return prerender.Plan{}, websiteapi.ErrConflict
		}
		shellConfiguration = config
	}
	content, err := resolver.resolveContentProjection(ctx, snapshot.ID, input.Locale, input)
	if err != nil {
		return prerender.Plan{}, err
	}
	page, err := RenderPagePlan(input, snapshot.Payload.Config)
	if err != nil {
		return prerender.Plan{}, err
	}
	if page.TreeVersion == 0 {
		page.DocumentShell = shellConfiguration
	}
	features, featureTokens, featureManifests, err := resolver.resolveFeaturePackages(ctx, snapshot.FeaturePins, input.FeaturePackageDigest, input.DependencyLockDigest)
	if err != nil {
		return prerender.Plan{}, err
	}
	modelRecord, err := resolver.store.Get(ctx, contentModelKey())
	if err != nil {
		return prerender.Plan{}, mapCoreError(err)
	}
	model, err := decodeContentModelRecord(modelRecord)
	if err != nil || model.ModelRevision != input.SystemModelRevision || model.Digest != input.SystemModelDigest {
		return prerender.Plan{}, websiteapi.ErrConflict
	}
	metadata, err := resolveBuildMetadata(snapshot.Payload.Metadata, snapshot.PageID, page.Title)
	if err != nil {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	page.Title, page.Description, page.Robots = metadata.Title, metadata.Description, metadata.Robots
	page.OGMetadata = metadata.OG
	var modelData dataModelContract
	if json.Unmarshal(model.DataModel, &modelData) != nil || modelData.Entities == nil {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	assets := make([]prerender.InputAsset, 0)
	assetPaths := make(map[string]string)
	assetEntries := make(map[string]prerender.InputAsset)
	addAssetPath := func(file platform.File, assetPath, contentType string) (string, error) {
		if !validBuildAssetPath(assetPath) || contentType == "" {
			return "", websiteapi.ErrUnavailable
		}
		if previous, exists := assetPaths[file.ID]; exists {
			if previous != assetPath {
				return "", websiteapi.ErrUnavailable
			}
			return assetPath, nil
		}
		if previous, exists := assetEntries[assetPath]; exists {
			if !strings.EqualFold(previous.SHA256, file.SHA256) || previous.Size != file.Size ||
				previous.MediaType != file.ContentType || previous.ContentType != contentType {
				return "", websiteapi.ErrUnavailable
			}
			assetPaths[file.ID] = assetPath
			return assetPath, nil
		}
		assetPaths[file.ID] = assetPath
		asset := prerender.InputAsset{Path: assetPath, FileID: file.ID,
			MediaType: file.ContentType, ContentType: contentType, SHA256: file.SHA256, Size: file.Size}
		assetEntries[assetPath] = asset
		assets = append(assets, asset)
		return assetPath, nil
	}
	addAsset := func(fileID, prefix string) (string, error) {
		file, statErr := resolver.stat(ctx, fileID)
		if statErr != nil {
			return "", statErr
		}
		mediaType, _, parseErr := mime.ParseMediaType(file.ContentType)
		if parseErr != nil {
			return "", websiteapi.ErrUnavailable
		}
		ext := buildAssetExtension(mediaType)
		if ext == "" {
			return "", websiteapi.ErrUnavailable
		}
		assetPath := prefix + strings.ToLower(file.SHA256) + ext
		return addAssetPath(file, assetPath, file.ContentType)
	}
	shellUsages := map[string]documentshell.AssetUsage{}
	if page.TreeVersion == 0 {
		shellUsages, err = documentshell.AssetUsages(page.DocumentShell)
	}
	if err != nil {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	for fileID, usage := range shellUsages {
		file, statErr := resolver.stat(ctx, fileID)
		if statErr != nil {
			return prerender.Plan{}, statErr
		}
		mediaType, _, parseErr := mime.ParseMediaType(file.ContentType)
		if parseErr != nil || !validDocumentShellAssetType(mediaType, usage) {
			return prerender.Plan{}, websiteapi.ErrUnavailable
		}
		extension := buildAssetExtension(mediaType)
		if extension == "" {
			return prerender.Plan{}, websiteapi.ErrUnavailable
		}
		if _, alreadyIncluded := assetPaths[fileID]; alreadyIncluded {
			continue
		}
		assetPath := "assets/document-shell/" + strings.ToLower(file.SHA256) + extension
		if _, addErr := addAssetPath(file, assetPath, file.ContentType); addErr != nil {
			return prerender.Plan{}, addErr
		}
	}
	theme := designtokens.EmptyTheme()
	if snapshot.Payload.DesignSystem != nil {
		theme = *snapshot.Payload.DesignSystem
	}
	page.DesignCSS, err = design.CSS(theme, featureTokens)
	if err != nil {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	for _, font := range theme.Fonts {
		fontPath, err := addAsset(font.MediaID, "design/")
		if err != nil {
			return prerender.Plan{}, err
		}
		page.DesignCSS = strings.ReplaceAll(page.DesignCSS,
			`url("design/`+font.MediaID+`.woff2")`, `url("`+routeAssetURL(input.RoutePath, fontPath)+`")`)
	}
	logoURL := ""
	if theme.BrandLogoMediaID != "" {
		logoPath, err := addAsset(theme.BrandLogoMediaID, "assets/")
		if err != nil {
			return prerender.Plan{}, err
		}
		logoURL = routeAssetURL(input.RoutePath, logoPath)
	}
	if metadata.OGImageID != "" {
		imagePath, imageErr := addAsset(metadata.OGImageID, "assets/")
		if imageErr != nil {
			return prerender.Plan{}, imageErr
		}
		if page.OGMetadata == nil {
			page.OGMetadata = map[string]string{}
		}
		if page.TreeVersion == 1 {
			page.OGMetadata["image"] = routeAssetURL(input.RoutePath, imagePath)
		} else {
			page.OGMetadata["image"] = imagePath
		}
	}
	placementsByID := make(map[string]snapshotPlacementProjection, len(pageProjection.Placements))
	if page.TreeVersion == 1 {
		page.Placements[0].Context.Document = &prerender.DocumentContext{
			Title: page.Title, Description: page.Description, Robots: page.Robots, OGMetadata: page.OGMetadata,
		}
	}
	for _, placement := range pageProjection.Placements {
		placementsByID[placement.ID] = placement
	}
	for index := range page.Placements {
		sourcePlacement, exists := placementsByID[page.Placements[index].ID]
		manifest, manifestExists := featureManifests[page.Placements[index].FeatureKey]
		if !exists || !manifestExists {
			return prerender.Plan{}, websiteapi.ErrUnavailable
		}
		if page.TreeVersion == 1 {
			if manifest.Composition == nil {
				return prerender.Plan{}, websiteapi.ErrUnavailable
			}
			for _, slot := range manifest.Composition.Slots {
				page.Placements[index].Slots = append(page.Placements[index].Slots, slot.ID)
			}
			matched := false
			for _, feature := range features {
				if feature.Key == sourcePlacement.Build.FeatureKey && feature.Version == sourcePlacement.Build.Version &&
					feature.Digest == sourcePlacement.Build.Digest {
					matched = true
					break
				}
			}
			if !matched {
				return prerender.Plan{}, websiteapi.ErrConflict
			}
		}
		projectedContent, projectErr := resolvePlacementContent(snapshot.PageID, sourcePlacement, manifest, modelData, content)
		if projectErr != nil {
			return prerender.Plan{}, websiteapi.ErrUnavailable
		}
		registerMedia := func(sourceID string, profile mediaprofile.Profile) (map[string]string, error) {
			outputPaths, err := resolver.resolvePreparedMedia(ctx, sourceID, profile, addAssetPath)
			if err != nil {
				return nil, err
			}
			outputURLs := make(map[string]string, len(outputPaths))
			for name, path := range outputPaths {
				outputURLs[name] = routeAssetURL(input.RoutePath, path)
			}
			return outputURLs, nil
		}
		arguments, argumentVariants, mediaErr := projectMediaArguments(page.Placements[index].Context.Arguments, manifest.Arguments, registerMedia)
		if mediaErr != nil {
			return prerender.Plan{}, websiteapi.ErrUnavailable
		}
		projectedContent, contentVariants, mediaErr := projectMediaDataInputs(projectedContent, manifest.DataInputs, registerMedia)
		if mediaErr != nil {
			return prerender.Plan{}, websiteapi.ErrUnavailable
		}
		mediaVariants, mediaErr := mergePlacementMediaVariants(argumentVariants, contentVariants)
		if mediaErr != nil {
			return prerender.Plan{}, websiteapi.ErrUnavailable
		}
		page.Placements[index].Context.Arguments = arguments
		page.Placements[index].Context.Content = projectedContent
		page.Placements[index].Context.Media = mediaVariants
		page.Placements[index].Context.SystemAssets.LogoURL = logoURL
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Path < assets[j].Path })
	inputDigest, err := prerender.InputDigest(input)
	if err != nil {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	plan := prerender.Plan{Version: prerender.PlanVersion, InputDigest: inputDigest, Input: input, Page: page,
		Features: features, Content: prerender.ContentProjection{Revision: content.PublicationRevision, Digest: content.ContentDigest,
			Records: content.Records, Selections: content.Selections}, Assets: assets}
	if err := prerender.ValidatePlan(plan); err != nil {
		return prerender.Plan{}, websiteapi.ErrUnavailable
	}
	return plan, nil
}

func (resolver *ModuleBuildPlanResolver) resolveContentProjection(ctx context.Context, snapshotID, locale string, input prerender.TrustedInput) (ContentBuildProjection, error) {
	var projection ContentBuildProjection
	var err error
	if input.ContentPublicationRevision > 0 {
		pinned, ok := resolver.content.(PinnedContentBuildProjectionResolver)
		if !ok {
			return ContentBuildProjection{}, websiteapi.ErrUnavailable
		}
		projection, err = pinned.ResolveContentBuildProjectionPinned(ctx, snapshotID, locale, input.ContentPublicationRevision)
	} else {
		projection, err = resolver.content.ResolveContentBuildProjection(ctx, snapshotID, locale)
	}
	if err != nil || projection.PublicationRevision != input.ContentPublicationRevision ||
		projection.SelectionDigest != input.LocaleSelectionDigest || projection.ContentDigest != input.ContentDataDigest {
		return ContentBuildProjection{}, websiteapi.ErrConflict
	}
	response := contracts.ContentBuildProjectionResponse{PublicationRevision: projection.PublicationRevision, SelectionDigest: projection.SelectionDigest,
		ContentDigest: projection.ContentDigest, Records: projection.Records, Selections: projection.Selections}
	if response.Validate(locale) != nil {
		return ContentBuildProjection{}, websiteapi.ErrUnavailable
	}
	return projection, nil
}

func (resolver *ModuleBuildPlanResolver) resolveFeaturePackages(ctx context.Context, pins map[string]string, expectedPackageDigest, expectedLockDigest string) ([]prerender.FeaturePackage, []designtokens.FeatureToken, map[string]featureruntime.Manifest, error) {
	if len(pins) == 0 {
		return nil, nil, nil, websiteapi.ErrUnavailable
	}
	keys := make([]string, 0, len(pins))
	for key := range pins {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	packages := make([]prerender.FeaturePackage, 0, len(keys))
	tokens := make([]designtokens.FeatureToken, 0)
	manifests := make(map[string]featureruntime.Manifest, len(keys))
	packageDigests := make(map[string]string, len(keys))
	lockDigests := make(map[string]string, len(keys))
	for _, key := range keys {
		version := pins[key]
		if !identifierPattern.MatchString(key) || !featureVersionPattern.MatchString(version) {
			return nil, nil, nil, websiteapi.ErrUnavailable
		}
		record, err := resolver.store.Get(ctx, websiterepo.FeatureVersionKey(key, version))
		if err != nil {
			return nil, nil, nil, mapCoreError(err)
		}
		build, err := decodeFeatureVersionRecord(record, key, version)
		if err != nil {
			return nil, nil, nil, websiteapi.ErrUnavailable
		}
		paths := make(map[string]struct{}, len(build.Files))
		for filePath := range build.Files {
			paths[filePath] = struct{}{}
		}
		manifest, err := featureruntime.ValidateManifest(build.Manifest, paths)
		if err != nil {
			return nil, nil, nil, websiteapi.ErrUnavailable
		}
		manifests[key] = manifest
		filePaths := make([]string, 0, len(build.Files))
		for filePath := range build.Files {
			filePaths = append(filePaths, filePath)
		}
		sort.Strings(filePaths)
		files := make([]prerender.FeatureFile, 0, len(filePaths))
		fileIDs := make([]string, 0, len(filePaths))
		for _, filePath := range filePaths {
			fileID := build.Files[filePath]
			file, err := resolver.stat(ctx, fileID)
			if err != nil {
				return nil, nil, nil, err
			}
			files = append(files, prerender.FeatureFile{Path: filePath, FileID: file.ID, MediaType: file.ContentType, SHA256: file.SHA256, Size: file.Size})
			fileIDs = append(fileIDs, fileID)
		}
		packageDigest, err := prerender.FeatureManifestDigest(build.Manifest, fileIDs)
		if err != nil {
			return nil, nil, nil, websiteapi.ErrUnavailable
		}
		packageDigests[key] = packageDigest
		lockPayload, err := json.Marshal(struct {
			FeatureID string            `json:"feature_id"`
			Version   string            `json:"version"`
			Digest    string            `json:"digest"`
			Files     map[string]string `json:"files"`
		}{FeatureID: key, Version: version, Digest: build.Digest, Files: build.Files})
		if err != nil {
			return nil, nil, nil, websiteapi.ErrUnavailable
		}
		lockDigests[key] = prerender.HexDigest(lockPayload)
		packages = append(packages, prerender.FeaturePackage{Key: key, Version: version, Digest: build.Digest,
			Manifest: append(json.RawMessage(nil), build.Manifest...), Files: files})
		for _, definition := range manifest.DesignTokens {
			tokens = append(tokens, designtokens.FeatureToken{FeatureKey: key, FeatureName: manifest.Name, Definition: definition})
		}
	}
	packageDigest, err := prerender.MergeInputDigests(packageDigests)
	if err != nil {
		return nil, nil, nil, websiteapi.ErrUnavailable
	}
	lockDigest, err := prerender.MergeInputDigests(lockDigests)
	if err != nil {
		return nil, nil, nil, websiteapi.ErrUnavailable
	}
	if packageDigest != expectedPackageDigest || lockDigest != expectedLockDigest {
		return nil, nil, nil, websiteapi.ErrConflict
	}
	return packages, tokens, manifests, nil
}

func resolvePlacementContent(pageID string, placement snapshotPlacementProjection, manifest featureruntime.Manifest, model dataModelContract, projection ContentBuildProjection) (map[string]any, error) {
	if model.Entities == nil {
		return nil, websiteapi.ErrUnavailable
	}
	entities := make(map[string]dataModelEntity, len(*model.Entities))
	for _, entity := range *model.Entities {
		entities[entity.ID] = entity
	}
	bindings := make(map[string]snapshotDataBinding, len(placement.DataBindings))
	for _, binding := range placement.DataBindings {
		if binding.InputKey == "" {
			return nil, websiteapi.ErrUnavailable
		}
		if _, duplicate := bindings[binding.InputKey]; duplicate {
			return nil, websiteapi.ErrUnavailable
		}
		bindings[binding.InputKey] = binding
	}
	content := make(map[string]any)
	declaredInputs := make(map[string]bool, len(manifest.DataInputs))
	for _, raw := range manifest.DataInputs {
		var input struct {
			Key    string `json:"key"`
			Kind   string `json:"kind"`
			Type   string `json:"type"`
			Fields []struct {
				Path string `json:"path"`
				Type string `json:"type"`
			} `json:"fields"`
		}
		if json.Unmarshal(raw, &input) != nil {
			return nil, websiteapi.ErrUnavailable
		}
		declaredInputs[input.Key] = true
		binding, bound := bindings[input.Key]
		if !bound {
			continue
		}
		if binding.Lookup != nil || len(binding.Fields) != 0 && binding.FieldID != "" {
			return nil, websiteapi.ErrUnavailable
		}
		if input.Kind == "scalar" && (binding.FieldID == "" || len(binding.Fields) != 0) ||
			input.Kind != "scalar" && (binding.FieldID != "" || len(binding.Fields) == 0) {
			return nil, websiteapi.ErrUnavailable
		}
		entity, entityExists := entities[binding.EntityID]
		if !entityExists || entity.Fields == nil {
			return nil, websiteapi.ErrUnavailable
		}
		fields := make(map[string]dataModelField, len(*entity.Fields))
		for _, field := range *entity.Fields {
			fields[field.ID] = field
		}
		declaredFields := make(map[string]string, len(input.Fields))
		for _, field := range input.Fields {
			if _, valid := featureruntime.DataInputPathSegments(field.Path); !valid {
				return nil, websiteapi.ErrUnavailable
			}
			declaredFields[field.Path] = field.Type
		}
		fieldBindings := make(map[string]string, len(binding.Fields))
		if binding.FieldID != "" {
			field, exists := fields[binding.FieldID]
			if input.Kind != "scalar" || !exists || field.Type != input.Type {
				return nil, websiteapi.ErrUnavailable
			}
			fieldBindings["/"] = field.Key
		}
		for _, field := range binding.Fields {
			declaredType, exists := declaredFields[field.InputPath]
			modelField, modelFieldExists := fields[field.FieldID]
			if !exists || !modelFieldExists || modelField.Type != declaredType {
				return nil, websiteapi.ErrUnavailable
			}
			fieldBindings[field.InputPath] = modelField.Key
		}
		if input.Kind != "scalar" && len(fieldBindings) != len(input.Fields) {
			return nil, websiteapi.ErrUnavailable
		}
		selected, err := selectedRecords(pageID, placement.ID, input.Key, input.Kind, entity, projection)
		if err != nil {
			return nil, err
		}
		switch input.Kind {
		case "scalar":
			if len(selected) > 1 {
				return nil, websiteapi.ErrUnavailable
			}
			if len(selected) == 0 {
				content[input.Key] = nil
				continue
			}
			content[input.Key] = selected[0].Values[fieldBindings["/"]]
		case "record":
			if len(selected) > 1 {
				return nil, websiteapi.ErrUnavailable
			}
			if len(selected) == 0 {
				content[input.Key] = nil
				continue
			}
			value, err := projectRecordFields(selected[0], fieldBindings)
			if err != nil {
				return nil, err
			}
			content[input.Key] = value
		case "collection":
			values := make([]any, 0, len(selected))
			for _, record := range selected {
				value, err := projectRecordFields(record, fieldBindings)
				if err != nil {
					return nil, err
				}
				values = append(values, value)
			}
			content[input.Key] = values
		default:
			return nil, websiteapi.ErrUnavailable
		}
	}
	for key := range bindings {
		if !declaredInputs[key] {
			return nil, websiteapi.ErrUnavailable
		}
	}
	return content, nil
}

func selectedRecords(pageID, placementID, inputKey, inputKind string, entity dataModelEntity, projection ContentBuildProjection) ([]contracts.PublishedContentRecord, error) {
	var selected *contracts.PublishedContentSelection
	for index := range projection.Selections {
		selection := &projection.Selections[index]
		if selection.PageID == pageID && selection.PlacementID == placementID && selection.InputKey == inputKey {
			if selected != nil {
				return nil, websiteapi.ErrUnavailable
			}
			selected = selection
		}
	}
	byID := make(map[string]contracts.PublishedContentRecord)
	all := make([]contracts.PublishedContentRecord, 0)
	for _, record := range projection.Records {
		if record.EntityID == entity.ID {
			byID[record.ID] = record
			all = append(all, record)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].SortOrder == all[j].SortOrder {
			return all[i].ID < all[j].ID
		}
		return all[i].SortOrder < all[j].SortOrder
	})
	if selected == nil {
		if entity.Cardinality == "singleton" {
			if len(all) > 1 {
				return nil, websiteapi.ErrUnavailable
			}
			return all, nil
		}
		return nil, nil
	}
	switch selected.Mode {
	case "all":
		if inputKind != "collection" {
			return nil, websiteapi.ErrUnavailable
		}
		return all, nil
	case "ids":
		result := make([]contracts.PublishedContentRecord, 0, len(selected.RecordIDs))
		for _, id := range selected.RecordIDs {
			if record, exists := byID[id]; exists {
				result = append(result, record)
			}
		}
		if entity.Cardinality == "singleton" && len(result) > 1 {
			return nil, websiteapi.ErrUnavailable
		}
		return result, nil
	default:
		return nil, websiteapi.ErrUnavailable
	}
}

func projectRecordFields(record contracts.PublishedContentRecord, bindings map[string]string) (map[string]any, error) {
	result := make(map[string]any)
	for inputPath, fieldKey := range bindings {
		segments, valid := featureruntime.DataInputPathSegments(inputPath)
		if !valid {
			return nil, websiteapi.ErrUnavailable
		}
		value, exists := record.Values[fieldKey]
		if !exists {
			continue
		}
		current := result
		for _, segment := range segments[:len(segments)-1] {
			nested, ok := current[segment].(map[string]any)
			if !ok {
				nested = make(map[string]any)
				current[segment] = nested
			}
			current = nested
		}
		current[segments[len(segments)-1]] = value
	}
	return result, nil
}

func (resolver *ModuleBuildPlanResolver) stat(ctx context.Context, fileID string) (platform.File, error) {
	session, ok := importSession(ctx)
	if !ok {
		return platform.File{}, websiteapi.ErrUnauthorized
	}
	file, err := resolver.files.StatFile(ctx, session, fileID)
	if err != nil || file.ID != fileID || file.Size <= 0 || !sha256HexPattern.MatchString(file.SHA256) || strings.TrimSpace(file.ContentType) != file.ContentType {
		return platform.File{}, websiteapi.ErrUnavailable
	}
	return file, nil
}

type buildMetadata struct {
	Title       string
	Description string
	Robots      string
	OG          map[string]string
	OGImageID   string
}

func resolveBuildMetadata(raw json.RawMessage, pageID, fallbackTitle string) (buildMetadata, error) {
	var metadata struct {
		FormatVersion int                              `json:"formatVersion"`
		NoIndex       bool                             `json:"noIndex"`
		SiteName      string                           `json:"siteName"`
		Description   string                           `json:"description"`
		OGTitle       string                           `json:"ogTitle"`
		OGDescription string                           `json:"ogDescription"`
		OGImageID     string                           `json:"ogImageMediaId"`
		Pages         map[string]buildMetadataOverride `json:"pages"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &metadata) != nil {
		return buildMetadata{}, errors.New("invalid Website metadata")
	}
	if metadata.FormatVersion != 1 {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil || len(fields) != 0 {
			return buildMetadata{}, errors.New("invalid Website metadata version")
		}
	}
	page := metadata.Pages[pageID]
	title := firstBuildValue(page.SiteName, metadata.SiteName, fallbackTitle)
	description := firstBuildValue(page.Description, metadata.Description)
	ogTitle := firstBuildValue(page.OGTitle, metadata.OGTitle, title)
	ogDescription := firstBuildValue(page.OGDescription, metadata.OGDescription, description)
	ogImage := firstBuildValue(page.OGImageMediaID, metadata.OGImageID)
	result := buildMetadata{Title: title, Description: description, OGImageID: ogImage, OG: map[string]string{}}
	if metadata.NoIndex || page.NoIndex != nil && *page.NoIndex {
		result.Robots = "noindex,nofollow"
	} else {
		result.Robots = "index,follow"
	}
	if ogTitle != "" {
		result.OG["title"] = ogTitle
	}
	if ogDescription != "" {
		result.OG["description"] = ogDescription
	}
	if ogImage != "" {
		result.OG["image"] = ogImage
	}
	return result, nil
}

type buildMetadataOverride struct {
	NoIndex        *bool  `json:"noIndex"`
	SiteName       string `json:"siteName"`
	Description    string `json:"description"`
	OGTitle        string `json:"ogTitle"`
	OGDescription  string `json:"ogDescription"`
	OGImageMediaID string `json:"ogImageMediaId"`
}

func firstBuildValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func buildAssetExtension(mediaType string) string {
	switch mediaType {
	case "text/css":
		return ".css"
	case "text/javascript", "application/javascript", "application/ecmascript", "text/ecmascript":
		return ".mjs"
	case "application/octet-stream":
		return ".bin"
	case "font/woff2":
		return ".woff2"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/avif":
		return ".avif"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	default:
		return ""
	}
}

func validDocumentShellAssetType(mediaType string, usage documentshell.AssetUsage) bool {
	if usage.Stylesheet && mediaType != "text/css" {
		return false
	}
	if usage.Script && !isJavaScriptMediaType(mediaType) {
		return false
	}
	if usage.Image && !validDocumentShellImageType(mediaType) {
		return false
	}
	return true
}

func (resolver *ModuleBuildPlanResolver) resolvePreparedMedia(ctx context.Context, sourceID string, profile mediaprofile.Profile,
	addAssetPath func(platform.File, string, string) (string, error)) (map[string]string, error) {
	if resolver.mediaProcessorVersion == "" {
		return nil, websiteapi.ErrUnavailable
	}
	source, err := resolver.stat(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	profileDigest, err := mediaprofile.Digest(profile, resolver.mediaProcessorVersion)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	key, err := mediaPreparedKey(sourceID, strings.ToLower(source.SHA256), profileDigest, resolver.mediaProcessorVersion)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	record, err := resolver.store.Get(ctx, key)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	var prepared mediaPreparedRecord
	if record.PayloadVersion != mediaPayloadVersion || decodeStrictMediaRecord(record.Payload, &prepared) != nil ||
		prepared.RecordType != "media_prepared" || prepared.SourceFileID != sourceID ||
		!strings.EqualFold(prepared.SourceSHA256, source.SHA256) || prepared.ProfileDigest != profileDigest ||
		prepared.ProcessorVersion != resolver.mediaProcessorVersion {
		return nil, websiteapi.ErrUnavailable
	}
	names := mediaprofile.Outputs(profile)
	if len(names) != len(prepared.Outputs) {
		return nil, websiteapi.ErrUnavailable
	}
	identity, err := mediaFingerprint(sourceID, strings.ToLower(source.SHA256), profileDigest, resolver.mediaProcessorVersion)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	result := make(map[string]string, len(names))
	for _, name := range names {
		output, exists := prepared.Outputs[name]
		if !exists {
			return nil, websiteapi.ErrUnavailable
		}
		file, statErr := resolver.stat(ctx, output.FileID)
		if statErr != nil || !strings.EqualFold(file.SHA256, output.Checksum) || file.ContentType != output.ContentType || file.Size != output.Size {
			return nil, websiteapi.ErrUnavailable
		}
		contentType, typeErr := mediaArtifactContentType(profile, name, file.ContentType)
		if typeErr != nil {
			return nil, websiteapi.ErrUnavailable
		}
		extension := buildAssetExtension(contentType)
		if extension == "" {
			return nil, websiteapi.ErrUnavailable
		}
		assetPath := "media/" + identity + "/" + name + extension
		path, addErr := addAssetPath(file, assetPath, contentType)
		if addErr != nil {
			return nil, addErr
		}
		result[name] = path
	}
	return result, nil
}

func mediaArtifactContentType(profile mediaprofile.Profile, outputName, coreContentType string) (string, error) {
	mediaType, _, err := mime.ParseMediaType(coreContentType)
	if err != nil {
		return "", err
	}
	switch profile.Accept {
	case "file":
		if outputName != "original" {
			return "", websiteapi.ErrUnavailable
		}
		return "application/octet-stream", nil
	case "image":
		if outputName != "original" || !validStaticImageType(mediaType) {
			return "", websiteapi.ErrUnavailable
		}
		return mediaType, nil
	case "raster-image":
		if !validStaticImageType(mediaType) {
			return "", websiteapi.ErrUnavailable
		}
		return mediaType, nil
	case "video":
		if outputName == "video" && (mediaType == "video/mp4" || mediaType == "video/webm") {
			return mediaType, nil
		}
		if outputName == "poster" && validStaticImageType(mediaType) {
			return mediaType, nil
		}
	}
	return "", websiteapi.ErrUnavailable
}

func validStaticImageType(mediaType string) bool {
	switch mediaType {
	case "image/jpeg", "image/png", "image/webp", "image/avif", "image/gif":
		return true
	default:
		return false
	}
}

func validBuildAssetPath(value string) bool {
	if !strings.HasPrefix(value, "assets/") && !strings.HasPrefix(value, "design/") && !strings.HasPrefix(value, "media/") {
		return false
	}
	path, err := contracts.NormalizePath("/" + value)
	return err == nil && path == "/"+value
}

func routeAssetURL(routePath, assetPath string) string {
	return strings.TrimSuffix(routePath, "/") + "/" + assetPath
}

func mergePlacementMediaVariants(groups ...map[string]map[string]string) (map[string]map[string]string, error) {
	result := make(map[string]map[string]string)
	for _, group := range groups {
		for primary, variants := range group {
			if previous, exists := result[primary]; exists {
				if len(previous) != len(variants) {
					return nil, websiteapi.ErrUnavailable
				}
				for name, path := range variants {
					if previous[name] != path {
						return nil, websiteapi.ErrUnavailable
					}
				}
				continue
			}
			result[primary] = variants
		}
	}
	return result, nil
}

var _ BuildPlanResolver = (*ModuleBuildPlanResolver)(nil)
