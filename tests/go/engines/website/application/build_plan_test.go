package application

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	design "github.com/Zubrium/cdn/engines/website/features/design"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	prerender "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

type buildPlanTestContent struct{ projection ContentBuildProjection }

func TestBuildRecordPreservesPlanBytesAcrossJSONObjectRewrite(t *testing.T) {
	plan := []byte(`{"version":"render-plan/v4","input_digest":"example"}`)
	payload, _, err := buildModuleDataValue(buildRecord{Plan: plan, PlanDigest: prerender.HexDigest(plan)}, 1)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatal(err)
	}
	reordered, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	var reloaded buildRecord
	if err := json.Unmarshal(reordered, &reloaded); err != nil || !bytes.Equal(reloaded.Plan, plan) ||
		prerender.HexDigest(reloaded.Plan) != reloaded.PlanDigest {
		t.Fatalf("plan bytes changed during record round trip: %v", err)
	}
}

func TestBuildMetadataUsesPageTitleForEmptySnapshotMetadata(t *testing.T) {
	metadata, err := resolveBuildMetadata(json.RawMessage("{ }"), "page", "Catalog page")
	if err != nil || metadata.Title != "Catalog page" {
		t.Fatalf("valid empty snapshot metadata rejected: %#v, %v", metadata, err)
	}
	if _, err := resolveBuildMetadata(json.RawMessage(`{"formatVersion":2}`), "page", "Catalog page"); err == nil {
		t.Fatal("unknown metadata version accepted")
	}
}

func (content buildPlanTestContent) ResolveContentBuildProjection(context.Context, string, string) (ContentBuildProjection, error) {
	return content.projection, nil
}

func (content buildPlanTestContent) ResolveContentBuildProjectionPinned(_ context.Context, _, _ string, revision int64) (ContentBuildProjection, error) {
	if revision != content.projection.PublicationRevision {
		return ContentBuildProjection{}, websiteapi.ErrConflict
	}
	return content.projection, nil
}

type buildPlanTestFiles struct{ files map[string]platform.File }

func (files buildPlanTestFiles) StatFile(_ context.Context, _ platform.Session, id string) (platform.File, error) {
	file, exists := files.files[id]
	if !exists {
		return platform.File{}, websiteapi.ErrNotFound
	}
	return file, nil
}

func TestResolveDocumentShellBuildPinUsesPublishedPointerOrExactRevision(t *testing.T) {
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{}}
	first := documentshell.Standard()
	first.Head = []documentshell.HeadNode{{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#101010"}, {Kind: documentshell.HeadSEO}}
	firstDigest, _ := documentshell.Digest(first)
	second := documentshell.Standard()
	second.Head = []documentshell.HeadNode{{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#202020"}, {Kind: documentshell.HeadSEO}}
	secondDigest, _ := documentshell.Digest(second)
	for revision, configuration := range map[int64]documentshell.DocumentShell{1: first, 2: second} {
		digest := firstDigest
		if revision == 2 {
			digest = secondDigest
		}
		stored := documentShellRevision{RecordType: "document_shell_revision", Revision: revision, Digest: digest,
			Configuration: configuration, CreatedAt: time.Unix(revision, 0).UTC()}
		value, err := documentShellRevisionValue(stored)
		if err != nil {
			t.Fatal(err)
		}
		store.records[websiterepo.DocumentShellRevisionKey(revision)] = recorddata.Record{Payload: value.Payload, PayloadVersion: 1, IndexData: value.IndexData, Revision: revision + 10}
	}
	current := documentShellCurrent{RecordType: "document_shell_current", DraftRevision: 2, DraftDigest: secondDigest,
		PublishedRevision: 1, PublishedDigest: firstDigest, UpdatedAt: time.Unix(3, 0).UTC()}
	currentValue, err := documentShellCurrentValue(current)
	if err != nil {
		t.Fatal(err)
	}
	store.records[websiterepo.DocumentShellCurrentKey()] = recorddata.Record{Payload: currentValue.Payload, PayloadVersion: 1, IndexData: currentValue.IndexData, Revision: 20}

	revision, digest, configuration, err := resolveDocumentShellBuildPin(context.Background(), store, nil)
	if err != nil || revision != 1 || digest != firstDigest || configuration.Head[0].Content != "#101010" {
		t.Fatalf("default build did not use the published immutable shell: revision=%d digest=%q shell=%+v err=%v", revision, digest, configuration, err)
	}
	exact := int64(2)
	revision, digest, configuration, err = resolveDocumentShellBuildPin(context.Background(), store, &exact)
	if err != nil || revision != 2 || digest != secondDigest || configuration.Head[0].Content != "#202020" {
		t.Fatalf("explicit build did not use its exact draft revision: revision=%d digest=%q shell=%+v err=%v", revision, digest, configuration, err)
	}
	baseline := int64(0)
	revision, digest, configuration, err = resolveDocumentShellBuildPin(context.Background(), store, &baseline)
	baselineDigest, _ := documentshell.Digest(documentshell.Standard())
	if err != nil || revision != 0 || digest != baselineDigest || len(configuration.Head) != 1 || configuration.Head[0].Kind != documentshell.HeadSEO {
		t.Fatalf("explicit revision zero was not resolved to the built-in shell: revision=%d digest=%q shell=%+v err=%v", revision, digest, configuration, err)
	}
}

func validBuildPlanForTest(input prerender.TrustedInput) prerender.Plan {
	manifest := json.RawMessage(`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	fileID := "33333333-3333-4333-8333-333333333333"
	inputDigest, _ := prerender.InputDigest(input)
	return prerender.Plan{Version: prerender.PlanVersion, InputDigest: inputDigest, Input: input,
		Page: prerender.PagePlan{Title: "Catalog", DocumentShell: documentshell.Standard(), Placements: []prerender.PlacementPlan{{ID: "placement-1", Slot: "main", Region: "main",
			FeatureKey: "catalog-card", Version: "1.0.0", Context: prerender.FeatureContextPlan{
				Arguments: map[string]any{}, Content: map[string]any{}, Route: prerender.RouteContext{Path: input.RoutePath, Params: map[string]string{}},
				SDK: []string{}, Locale: input.Locale,
			}}}},
		Features: []prerender.FeaturePackage{{Key: "catalog-card", Version: "1.0.0", Digest: strings.Repeat("a", 64), Manifest: manifest,
			Files: []prerender.FeatureFile{{Path: "entry.mjs", FileID: fileID, MediaType: "text/javascript", SHA256: strings.Repeat("d", 64), Size: 128}}}},
		Content: prerender.ContentProjection{Revision: input.ContentPublicationRevision, Digest: input.ContentDataDigest,
			Records: []recorddata.PublishedContentRecord{}, Selections: []recorddata.PublishedContentSelection{}}, Assets: []prerender.InputAsset{}}
}

func buildPlanFeatureDigests(manifest json.RawMessage, fileID string) (string, string) {
	packageHash, _ := prerender.FeatureManifestDigest(manifest, []string{fileID})
	files := map[string]string{"entry.mjs": fileID}
	lockPayload, _ := json.Marshal(struct {
		FeatureID string            `json:"feature_id"`
		Version   string            `json:"version"`
		Digest    string            `json:"digest"`
		Kind      string            `json:"kind"`
		Files     map[string]string `json:"files"`
	}{FeatureID: "catalog-card", Version: "1.0.0", Digest: strings.Repeat("a", 64), Kind: "placement", Files: files})
	packages, _ := prerender.MergeInputDigests(map[string]string{"catalog-card": packageHash})
	locks, _ := prerender.MergeInputDigests(map[string]string{"catalog-card": prerender.HexDigest(lockPayload)})
	return packages, locks
}

func TestModuleBuildPlanResolverIncludesPinnedFeatureContentAndDesignTokens(t *testing.T) {
	ctx := context.WithValue(context.Background(), actorContextKey{}, actor{session: platform.Session{Credential: "build-plan-test"}})
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{}}
	shellCSSID := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	shellConfiguration := documentshell.Standard()
	shellConfiguration.Head = []documentshell.HeadNode{{Kind: documentshell.HeadStylesheet, FileID: shellCSSID}, {Kind: documentshell.HeadSEO}}
	shellDigest, err := documentshell.Digest(shellConfiguration)
	if err != nil {
		t.Fatal(err)
	}
	shellRevision := documentShellRevision{RecordType: "document_shell_revision", Revision: 1, Digest: shellDigest,
		Configuration: shellConfiguration, CreatedAt: time.Unix(1, 0).UTC()}
	shellValue, err := documentShellRevisionValue(shellRevision)
	if err != nil {
		t.Fatal(err)
	}
	store.records[websiterepo.DocumentShellRevisionKey(1)] = recorddata.Record{Payload: shellValue.Payload, PayloadVersion: 1, IndexData: shellValue.IndexData, Revision: 7}
	dataModel, _ := canonicalJSONObject(json.RawMessage(`{"formatVersion":1,"entities":[{"id":"88888888-8888-4888-8888-888888888888","key":"products","name":"Products","cardinality":"many","fields":[{"id":"99999999-9999-4999-8999-999999999999","key":"title","name":"Title","type":"text"},{"id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","key":"image","name":"Image","type":"media"}]}]}`))
	model := websiteapi.ContentModel{Version: websiteapi.ContentProjectionVersion, ModelRevision: 1, DataModel: dataModel}
	model.Digest, _ = contentModelDigest(model)
	modelPayload, _ := json.Marshal(contentModelRecord{DataModel: dataModel, Digest: model.Digest})
	modelIndex, _ := json.Marshal(map[string]any{"record_type": "content_model", "revision": 1, "digest": model.Digest})
	store.records[contentModelKey()] = recorddata.Record{Payload: modelPayload, PayloadVersion: 1, IndexData: modelIndex, Revision: 7}
	featureID, featureVersion := "catalog-card", "1.0.0"
	fileID := "33333333-3333-4333-8333-333333333333"
	sourceID, smallOutputID, largeOutputID := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333334"
	logoID, fontID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	mediaProfile := mediaprofile.Profile{Accept: "raster-image", Renditions: []mediaprofile.Rendition{
		{Name: "card", Width: 640, Height: 480, Fit: "cover"},
		{Name: "detail", Width: 1600, Height: 1200, Fit: "contain"},
	}}
	profileRaw, _ := json.Marshal(mediaProfile)
	manifest := json.RawMessage(`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{"type":"object","properties":{"hero":{"type":"object","properties":{"image":{"type":"string","format":"media","x-media":` + string(profileRaw) + `}}}}},"dataInputs":[{"key":"items","kind":"collection","fields":[{"path":"/title","type":"text"},{"path":"/image","type":"media","profile":{"x-media":` + string(profileRaw) + `}}]}],"designTokens":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	feature := featureVersionRecord{RecordType: "feature_version", FeatureID: featureID, Version: featureVersion,
		Manifest: manifest, FileSetID: "44444444-4444-4444-8444-444444444444", Files: map[string]string{"entry.mjs": fileID},
		Digest: strings.Repeat("a", 64), ArtifactSize: 128, State: importStateReady, CreatedAt: time.Unix(1, 0).UTC()}
	featurePayload, err := json.Marshal(feature)
	if err != nil {
		t.Fatal(err)
	}
	featureIndex, err := json.Marshal(map[string]any{"record_type": "feature_version", "feature_id": featureID, "version": featureVersion, "state": importStateReady})
	if err != nil {
		t.Fatal(err)
	}
	store.records[websiterepo.FeatureVersionKey(featureID, featureVersion)] = recorddata.Record{Payload: featurePayload, PayloadVersion: 1, IndexData: featureIndex, Revision: 7}

	contentRecords := []recorddata.PublishedContentRecord{{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", TranslationID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		Locale: "en-US", EntityID: "88888888-8888-4888-8888-888888888888", SortOrder: 1,
		Values: map[string]any{"title": "Published item", "image": sourceID}}}
	contentSelections := []recorddata.PublishedContentSelection{{PageID: "77777777-7777-4777-8777-777777777777", PlacementID: "placement-1",
		InputKey: "items", Mode: "ids", RecordIDs: []string{"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}}}
	selectionDigest, _ := recorddata.ContentSelectionDigest(contentSelections)
	contentDigest, _ := recorddata.ContentDataDigest(contentRecords, contentSelections)
	profileDigest, err := mediaprofile.Digest(mediaProfile, "processor-v1")
	if err != nil {
		t.Fatal(err)
	}
	prepared := mediaPreparedRecord{RecordType: "media_prepared", SourceFileID: sourceID,
		SourceSHA256: strings.Repeat("1", 64), ProfileDigest: profileDigest, ProcessorVersion: "processor-v1",
		Outputs: map[string]mediaOutputRecord{
			"card":   {FileID: smallOutputID, Checksum: strings.Repeat("2", 64), ContentType: "image/webp", Size: 32},
			"detail": {FileID: largeOutputID, Checksum: strings.Repeat("3", 64), ContentType: "image/webp", Size: 64},
		}}
	preparedPayload, preparedIndex, err := mediaPreparedDataValue(prepared)
	if err != nil {
		t.Fatal(err)
	}
	preparedKey, err := mediaPreparedKey(sourceID, prepared.SourceSHA256, profileDigest, prepared.ProcessorVersion)
	if err != nil {
		t.Fatal(err)
	}
	store.records[preparedKey] = recorddata.Record{Payload: preparedPayload, PayloadVersion: mediaPayloadVersion, IndexData: preparedIndex, Revision: 7}
	content := buildPlanTestContent{projection: ContentBuildProjection{PublicationRevision: 4, SelectionDigest: selectionDigest,
		ContentDigest: contentDigest, Records: contentRecords, Selections: contentSelections}}
	inputResolver := &ModuleBuildInputResolver{store: store}
	packageDigest, lockDigest, err := inputResolver.resolveFeaturePins(ctx, map[string]string{featureID: featureVersion}, []recorddata.AdminWebsiteFeatureDependencyLockEntry{})
	if err != nil {
		t.Fatal(err)
	}
	input := prerender.TrustedInput{Version: prerender.TrustedInputVersion, SnapshotID: "22222222-2222-4222-8222-222222222222",
		SnapshotRevision: 3, SnapshotDigest: strings.Repeat("b", 64), SystemModelRevision: 1, SystemModelDigest: model.Digest,
		Locale: "en-US", LocaleCatalogRevision: 2, ContentPublicationRevision: 4, DocumentShellRevision: 1, DocumentShellDigest: shellDigest, LocaleSelectionDigest: selectionDigest,
		ContentDataDigest: contentDigest, FeaturePackageDigest: packageDigest, DependencyLockDigest: lockDigest,
		RuntimeABI: prerender.RuntimeABI, RuntimeAPIVersion: prerender.RuntimeAPIVersion,
		RouteID: "11111111-1111-4111-8111-111111111111", RoutePath: "/catalog", RouteRevision: 5}
	theme := designtokens.EmptyTheme()
	theme.Groups = []designtokens.Group{{ID: "55555555-5555-4555-8555-555555555555", Name: "Brand"}}
	color := designtokens.Color{Hex: "#224466", Opacity: 100}
	theme.BaseTokens = []designtokens.BaseToken{{ID: "66666666-6666-4666-8666-666666666666", Name: "Primary", GroupID: theme.Groups[0].ID,
		Kind: "color", Value: designtokens.Value{Color: &color}}}
	theme.BrandLogoMediaID = logoID
	theme.Fonts = []designtokens.Font{{Family: "Brand Sans", MediaID: fontID, Weight: "400", Style: "normal"}}
	if _, err := design.CSS(theme, nil); err != nil {
		t.Fatalf("compile valid v2 theme fixture: %v", err)
	}
	snapshot := websiteapi.Snapshot{ID: input.SnapshotID, PageID: "77777777-7777-4777-8777-777777777777", Revision: input.SnapshotRevision,
		Digest: input.SnapshotDigest, State: "ready", FeaturePins: map[string]string{featureID: featureVersion}, DependencyLock: []recorddata.AdminWebsiteFeatureDependencyLockEntry{},
		Payload: &websiteapi.SnapshotPayload{
			Config:   json.RawMessage(`{"format_version":1,"pages":[{"id":"77777777-7777-4777-8777-777777777777","name":"Catalog","placements":[{"id":"placement-1","slot":"main","build":{"featureKey":"catalog-card","version":"1.0.0"},"arguments":{"hero":{"image":"` + sourceID + `"}},"dataBindings":[{"inputKey":"items","entityId":"88888888-8888-4888-8888-888888888888","fields":[{"inputPath":"/title","fieldId":"99999999-9999-4999-8999-999999999999"},{"inputPath":"/image","fieldId":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"}]}]}]}]}`),
			Metadata: json.RawMessage(`{"formatVersion":1,"siteName":"Catalog"}`), DesignSystem: &theme,
		}}
	fileStat := buildPlanTestFiles{files: map[string]platform.File{
		fileID:        {ID: fileID, ContentType: "text/javascript", SHA256: strings.Repeat("d", 64), Size: 128},
		sourceID:      {ID: sourceID, ContentType: "image/png", SHA256: prepared.SourceSHA256, Size: 128},
		smallOutputID: {ID: smallOutputID, ContentType: "image/webp", SHA256: strings.Repeat("2", 64), Size: 32},
		largeOutputID: {ID: largeOutputID, ContentType: "image/webp", SHA256: strings.Repeat("3", 64), Size: 64},
		logoID:        {ID: logoID, ContentType: "image/png", SHA256: strings.Repeat("4", 64), Size: 48},
		fontID:        {ID: fontID, ContentType: "font/woff2", SHA256: strings.Repeat("5", 64), Size: 64},
		shellCSSID:    {ID: shellCSSID, ContentType: "text/css", SHA256: strings.Repeat("6", 64), Size: 48},
	}}
	resolver, err := NewModuleBuildPlanResolver(store, content, fileStat, "processor-v1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.resolveContentProjection(ctx, snapshot.ID, input.Locale, input); err != nil {
		t.Fatalf("content fixture: %v", err)
	}
	if _, _, _, err := resolver.resolveFeaturePackages(ctx, snapshot.FeaturePins, snapshot.DependencyLock, input.FeaturePackageDigest, input.DependencyLockDigest); err != nil {
		t.Fatalf("feature fixture: %v", err)
	}
	loadedModel, err := decodeContentModelRecord(store.records[contentModelKey()])
	if err != nil || loadedModel.ModelRevision != input.SystemModelRevision || loadedModel.Digest != input.SystemModelDigest {
		t.Fatalf("model fixture = revision %d digest %q err %v; want %d %q", loadedModel.ModelRevision, loadedModel.Digest, err, input.SystemModelRevision, input.SystemModelDigest)
	}
	plan, err := resolver.ResolveBuildPlan(ctx, snapshot, input)
	if err != nil {
		t.Fatalf("ResolveBuildPlan(): %v", err)
	}
	if err := prerender.ValidatePlan(plan); err != nil {
		t.Fatalf("resolved plan is invalid: %v", err)
	}
	if plan.Input.DocumentShellRevision != 1 || plan.Input.DocumentShellDigest != shellDigest ||
		plan.Page.DocumentShell.Head[0].FileID != shellCSSID {
		t.Fatalf("plan did not preserve the pinned shell revision and tree: input=%+v shell=%+v", plan.Input, plan.Page.DocumentShell)
	}
	foundShellAsset := false
	for _, asset := range plan.Assets {
		if asset.FileID == shellCSSID {
			foundShellAsset = asset.Path == "assets/document-shell/"+strings.Repeat("6", 64)+".css" && asset.ContentType == "text/css"
		}
	}
	if !foundShellAsset {
		t.Fatal("custom shell CSS was not copied into the route artifact plan")
	}
	if len(plan.Features) != 1 || plan.Features[0].Files[0].FileID != fileID || plan.Content.Revision != 4 || plan.Content.Digest != contentDigest {
		t.Fatalf("resolved feature or Content pins are incomplete: %+v", plan)
	}
	if !strings.Contains(plan.Page.DesignCSS, "--base-66666666-6666-4666-8666-666666666666") {
		t.Fatalf("v2 design tokens were not compiled into the page plan: %q", plan.Page.DesignCSS)
	}
	fontURL := routeAssetURL(input.RoutePath, "design/"+strings.Repeat("5", 64)+".woff2")
	if strings.Contains(plan.Page.DesignCSS, fontID) || !strings.Contains(plan.Page.DesignCSS, `url("`+fontURL+`")`) {
		t.Fatalf("design CSS must reference the verified route-scoped font asset, not its Core ID or a relative URL: %q", plan.Page.DesignCSS)
	}
	if strings.Contains(plan.Page.Placements[0].Context.SystemAssets.LogoURL, logoID) ||
		plan.Page.Placements[0].Context.SystemAssets.LogoURL != routeAssetURL(input.RoutePath, "assets/"+strings.Repeat("4", 64)+".png") {
		t.Fatalf("public logo URL must not expose its Core ID: %q", plan.Page.Placements[0].Context.SystemAssets.LogoURL)
	}
	for _, asset := range plan.Assets {
		if asset.FileID == fontID || asset.FileID == logoID {
			if strings.Contains(asset.Path, asset.FileID) {
				t.Fatalf("public asset path %q exposes Core file ID %q", asset.Path, asset.FileID)
			}
		}
	}
	items, ok := plan.Page.Placements[0].Context.Content["items"].([]any)
	if !ok || len(items) != 1 || items[0].(map[string]any)["title"] != "Published item" {
		t.Fatalf("published Content was not projected through the pinned selection and binding: %#v", plan.Page.Placements[0].Context.Content)
	}
	placementPlan := plan.Page.Placements[0].Context
	primary := routeAssetURL(input.RoutePath, "media/"+mustMediaIdentity(t, sourceID, prepared.SourceSHA256, profileDigest, prepared.ProcessorVersion)+"/card.webp")
	argumentHero := placementPlan.Arguments["hero"].(map[string]any)
	projectedItems := placementPlan.Content["items"].([]any)
	projectedHero := projectedItems[0].(map[string]any)
	if argumentHero["image"] != primary || projectedHero["image"] != primary ||
		placementPlan.Media[primary]["card"] != primary || placementPlan.Media[primary]["detail"] == "" {
		t.Fatalf("public media projection is incomplete: arguments=%#v content=%#v variants=%#v", argumentHero, projectedHero, placementPlan.Media)
	}
	publicContext, _ := json.Marshal(placementPlan)
	if strings.Contains(string(publicContext), sourceID) {
		t.Fatalf("Core source ID leaked into feature context: %s", publicContext)
	}
}

func mustMediaIdentity(t *testing.T, sourceID, sourceSHA256, profileDigest, processorVersion string) string {
	t.Helper()
	identity, err := mediaFingerprint(sourceID, strings.ToLower(sourceSHA256), profileDigest, processorVersion)
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func TestModuleBuildPlanResolverRejectsChangedContentBehindPin(t *testing.T) {
	// The resolver must fetch the exact publication pinned by TrustedInput.
	selectionDigest, _ := recorddata.ContentSelectionDigest([]recorddata.PublishedContentSelection{})
	contentDigest, _ := recorddata.ContentDataDigest([]recorddata.PublishedContentRecord{}, []recorddata.PublishedContentSelection{})
	resolver, err := NewModuleBuildPlanResolver(&globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{}},
		buildPlanTestContent{projection: ContentBuildProjection{PublicationRevision: 5, SelectionDigest: selectionDigest,
			ContentDigest: contentDigest, Records: []recorddata.PublishedContentRecord{}, Selections: []recorddata.PublishedContentSelection{}}},
		buildPlanTestFiles{files: map[string]platform.File{}}, "")
	if err != nil {
		t.Fatal(err)
	}
	input := prerender.TrustedInput{ContentPublicationRevision: 4}
	if _, err := resolver.resolveContentProjection(context.Background(), "snapshot", "en-US", input); err == nil {
		t.Fatal("resolver accepted a newer Content publication than the build pin")
	}
}

func TestSiteBindingPathsUseTheFeatureJSONPointerContract(t *testing.T) {
	for _, value := range []string{"/title", "/author/name", "/image~1card", "/label~0alt"} {
		if !validInputPath(value) {
			t.Errorf("valid feature JSON pointer %q was rejected", value)
		}
	}
	for _, value := range []string{"title", "author.name", "/", "/author//name", "/bad~2escape"} {
		if validInputPath(value) {
			t.Errorf("invalid feature JSON pointer %q was accepted", value)
		}
	}
}
