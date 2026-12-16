//go:build website_acceptance

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	core "github.com/Zubrium/cdn/core/presentation"
	contentengine "github.com/Zubrium/cdn/engines/content"
	contentapp "github.com/Zubrium/cdn/engines/content/application"
	contentdomain "github.com/Zubrium/cdn/engines/content/domain"
	contentapi "github.com/Zubrium/cdn/engines/content/presentation"
	contentrepo "github.com/Zubrium/cdn/engines/content/repository"
	routesapp "github.com/Zubrium/cdn/engines/router/features/routes/application"
	routermodel "github.com/Zubrium/cdn/engines/router/features/routes/model"
	routesrepo "github.com/Zubrium/cdn/engines/router/features/routes/repository"
	routerapi "github.com/Zubrium/cdn/engines/router/presentation"
	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/composition"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	routerpresent "github.com/Zubrium/cdn/presentation/router"
	workerMedia "github.com/Zubrium/cdn/workers/media"
	prerender "github.com/Zubrium/cdn/workers/prerender"
	"github.com/google/uuid"
)

const (
	web031FeatureKey    = "web031card"
	web031FeatureVer    = "1.0.0"
	web031EntityID      = "aa310000-0000-4000-8000-000000000001"
	web031TitleFieldID  = "aa310000-0000-4000-8000-000000000002"
	web031ImageFieldID  = "aa310000-0000-4000-8000-000000000003"
	web031BaseTokenID   = "aa310000-0000-4000-8000-000000000004"
	web031ThemeGroupID  = "aa310000-0000-4000-8000-000000000005"
	web031PlacementID   = "web031-main-placement"
	web031ContentInput  = "items"
	web031ProcessorName = "ffmpeg-7.1-web019"
)

// Generated from original test glyph outlines; this is a valid, self-contained
// WOFF2 fixture and does not embed a third-party font.
const web031FontFixtureBase64 = "d09GMgABAAAAAAGsAAoAAAAABNwAAAFjAAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAABmAAgXIKQEoBNgIkAwYLBgAEIAWDZgcmGycEAI7DdGsnyxTlnLD5YsTD11j6/u4GECyDiiVHOD5CxQjUEb6y5xuhS7Yd3+qz6NoFydjRB0aDNneKr+hP3Tz/e5AHn6KvNBubpkDgA/MsDDiQEk+XcISRxJ7qSdbVK0TnIHt5lJxOgtQoEAvU7OEGxrinjKpFHvcJEP9SBeMgIaNbFmO++I2yFniqVjFOFMp326GQQEFCEzoABYQodU01LaXp+rKxaMweKlTx8O1rqR8Wvvh+IBBsTan/us37Xx/5L/xZQW1Ze+JbWQLBrfxYOsF8BgkAQKQTDIGkToAEAIBm7wKEDgRI6nQIkI3oF6AYsCJAjSYHOKjV55QUpUGY9DjHSatnnG36wMWi77hGbzQ3tWZjMq/s39z5cfzcVv9aMu7zxhd0U+DkY1tnIQFn3rZSp/aYvDqwbzeY7DpwLJboDD6rSswQ2rJhwaz56KCo4J5w2PfqUlOkjRA6rQmnAQA="

// web031Run pins two real locale publications, resolves each through the
// production build plan and Coordinator workflow, then activates and reads the
// immutable output through Router's Core-backed public delivery adapter.
func web031Run(t *testing.T, ctx context.Context, runtime *core.Runtime, credential, prerenderImage string,
	websiteData, routerData contracts.RecordDataStore, files core.FilesCapability, serviceSession core.Session,
	ports composition.WebsiteCorePorts, tracking *web020WorkflowClient, worker *prerender.DockerWorker,
	owned *websiteOwnedKeys) {
	t.Helper()
	scenarioID := "web031-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	locale := "en-US"
	contentLocale, contentLocaleErr := contentdomain.CanonicalLocale(locale)
	routerLocale, routerLocaleErr := routermodel.CanonicalLocale(locale)
	if contentLocaleErr != nil || routerLocaleErr != nil || contentLocale != locale || routerLocale != locale {
		t.Fatalf("WEB-031 locale is not canonical across Content and Router: content=%q/%v router=%q/%v",
			contentLocale, contentLocaleErr, routerLocale, routerLocaleErr)
	}
	pageID, snapshotID := uuid.NewString(), uuid.NewString()

	if err := runtime.Registry.Register(contentengine.RecordDescriptor().OwnerID); err != nil {
		t.Fatalf("register Content module for WEB-031: %v", err)
	}
	contentData, err := websiteAcceptanceRecordStore(t, runtime, contentengine.RecordDescriptor())
	if err != nil {
		t.Fatalf("register Content module data for WEB-031: %v", err)
	}
	contentKeys := web031ContentRecordKeys(locale, pageID, 2)
	for _, key := range contentKeys {
		if _, err := contentData.Get(ctx, key); err == nil {
			t.Fatalf("random WEB-031 Content scope already exists: %+v", key)
		} else if !errorsIsRecordNotFound(err) {
			t.Fatalf("check WEB-031 Content scope before write: %+v: %v", key, err)
		}
	}
	contentOwned := &websiteOwnedKeys{store: contentData}
	contentOwned.add(contentKeys...)
	t.Cleanup(func() { contentOwned.deleteAll(t) })

	websiteService, err := websiteapp.NewService(websiteapp.Config{AccessGroup: "features", CoordinatorAccessGroup: "features"},
		websiteData, ports.Authority, ports.Sessions)
	if err != nil {
		t.Fatalf("construct Website model service for WEB-031: %v", err)
	}
	websiteCtx, err := websiteService.Authenticate(ctx, credential)
	if err != nil {
		t.Fatalf("authenticate Website service for WEB-031: %v", err)
	}
	originalModel, err := websiteService.GetContentModel(websiteCtx)
	if err != nil {
		t.Fatalf("read initial Website content model: %v", err)
	}
	modelChanged := false
	t.Cleanup(func() {
		if !modelChanged {
			return
		}
		baseCleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cleanupCtx, authErr := websiteService.Authenticate(baseCleanupCtx, credential)
		if authErr != nil {
			t.Errorf("authenticate Website model restoration after WEB-031: %v", authErr)
			return
		}
		current, readErr := websiteService.GetContentModel(cleanupCtx)
		if readErr != nil {
			t.Errorf("read Website model before WEB-031 restoration: %v", readErr)
			return
		}
		if _, restoreErr := websiteService.SaveContentModel(cleanupCtx, websiteapi.SaveContentModelRequest{
			ExpectedRevision: current.ModelRevision, DataModel: originalModel.DataModel,
		}); restoreErr != nil {
			t.Errorf("restore initial Website model after WEB-031: %v", restoreErr)
		}
	})
	model := contentdomain.DataModel{FormatVersion: 1, Entities: []contentdomain.Entity{{
		ID: web031EntityID, Key: "article", Name: "Article", Cardinality: "many",
		Fields: []contentdomain.Field{
			{ID: web031TitleFieldID, Key: "title", Name: "Title", Type: "text"},
			{ID: web031ImageFieldID, Key: "image", Name: "Image", Type: "media"},
		},
	}}}
	modelJSON, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	websiteModel, err := websiteService.SaveContentModel(websiteCtx, websiteapi.SaveContentModelRequest{
		ExpectedRevision: originalModel.ModelRevision, DataModel: modelJSON,
	})
	if err != nil {
		t.Fatalf("set WEB-031 Website data model: %v", err)
	}
	modelChanged = true
	model, err = contentdomain.ParseDataModel(websiteModel.DataModel)
	if err != nil {
		t.Fatalf("parse Website content model for Content: %v", err)
	}

	profile := mediaprofile.Profile{Accept: "raster-image", Renditions: []mediaprofile.Rendition{
		{Name: "card", Width: 240, Height: 240, Fit: "cover"},
		{Name: "detail", Width: 480, Height: 480, Fit: "contain"},
	}}
	profileRaw, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	featureManifest := web020JSON(map[string]any{
		"formatVersion": 3, "key": web031FeatureKey, "name": "WEB-031 Catalog card", "version": web031FeatureVer,
		"engineApi": "v1", "slots": []string{"main"}, "composition": map[string]any{"ui": true, "document": false, "modes": []string{"prerender", "client"}, "slots": []any{}, "exports": []string{}},
		"arguments": map[string]any{"type": "object", "properties": map[string]any{
			"hero": map[string]any{"type": "object", "properties": map[string]any{
				"image": map[string]any{"type": "string", "format": "media", "x-media": json.RawMessage(profileRaw)},
			}},
		}},
		"dataInputs": []any{map[string]any{"key": web031ContentInput, "kind": "collection", "fields": []any{
			map[string]any{"path": "/title", "type": "text"},
			map[string]any{"path": "/image", "type": "media", "profile": map[string]any{"x-media": json.RawMessage(profileRaw)}},
		}}},
		"designTokens": []any{map[string]any{"key": "accent", "label": "Accent", "group": "Brand", "kind": "color",
			"default": map[string]any{"color": map[string]any{"hex": "#334455", "opacity": 100}}}},
		"runtime": map[string]any{"abi": featureruntime.ABI, "entry": "assets/app.js", "styles": []string{"assets/card.css"}},
	})
	entry := []byte(`export function render(root, context) {
  const item = context.content.items[0];
  const card = document.createElement('article');
  card.dataset.argumentImage = context.arguments.hero.image;
  card.dataset.contentImage = item.image;
  card.dataset.cardImage = context.media.variant(item.image, 'card');
  card.dataset.detailImage = context.media.variant(item.image, 'detail');
  card.dataset.logo = context.systemAssets.logoUrl;
  card.textContent = item.title;
  root.append(card);
}
export function hydrate() {}
export function update() {}
export function dispose() {}
`)
	featureCSS := []byte(`article{color:var(--feature-web031card-accent);font-family:"Brand Sans",sans-serif}`)
	manifestFiles := map[string]struct{}{"assets/app.js": {}, "assets/card.css": {}}
	if _, err := featureruntime.ValidateManifest(featureManifest, manifestFiles); err != nil {
		t.Fatalf("validate WEB-031 feature ZIP manifest: %v", err)
	}
	zipBytes := web031FeatureZIP(t, featureManifest, map[string][]byte{"assets/app.js": entry, "assets/card.css": featureCSS})
	zipID := web031CreateFile(t, ctx, files, serviceSession, "application/zip", zipBytes, "WEB-031 feature archive")
	web020TrackFile(t, files, serviceSession, zipID)
	web031CheckFeatureZIP(t, zipBytes, featureManifest, map[string][]byte{"assets/app.js": entry, "assets/card.css": featureCSS})
	entryID := web031CreateFile(t, ctx, files, serviceSession, "text/javascript", entry, "WEB-031 feature entry")
	styleID := web031CreateFile(t, ctx, files, serviceSession, "text/css", featureCSS, "WEB-031 feature stylesheet")
	web020TrackFile(t, files, serviceSession, entryID)
	web020TrackFile(t, files, serviceSession, styleID)
	featureKey := websiterepo.FeatureVersionKey(web031FeatureKey, web031FeatureVer)
	owned.add(featureKey)
	featurePayload := web020JSON(map[string]any{
		"record_type": "feature_version", "feature_id": web031FeatureKey, "version": web031FeatureVer,
		"manifest": featureManifest, "files": map[string]string{"assets/app.js": entryID, "assets/card.css": styleID},
		"file_set_id": uuid.NewString(), "digest": prerendercontract.HexDigest(featureManifest),
		"artifact_size": len(zipBytes), "state": "ready", "created_at": time.Now().UTC(),
	})
	if _, err := websiteData.Put(ctx, featureKey, contracts.RecordValue{Payload: featurePayload, PayloadVersion: 1,
		IndexData: web020JSON(map[string]any{"record_type": "feature_version", "feature_id": web031FeatureKey,
			"version": web031FeatureVer, "state": "ready"})}, 0); err != nil {
		t.Fatalf("pin WEB-031 feature version: %v", err)
	}

	logoBytes := web019PNG(112)
	logoID := web031CreateFile(t, ctx, files, serviceSession, "image/png", logoBytes, "WEB-031 design logo")
	fontBytes := web031FontBytes(t)
	fontID := web031CreateFile(t, ctx, files, serviceSession, "font/woff2", fontBytes, "WEB-031 design font")
	web020TrackFile(t, files, serviceSession, logoID)
	web020TrackFile(t, files, serviceSession, fontID)
	sourceOne := web031CreateFile(t, ctx, files, serviceSession, "image/png", web019PNG(71), "WEB-031 source one")
	sourceTwo := web031CreateFile(t, ctx, files, serviceSession, "image/png", web019PNG(173), "WEB-031 source two")
	web020TrackFile(t, files, serviceSession, sourceOne)
	web020TrackFile(t, files, serviceSession, sourceTwo)
	theme := designtokens.EmptyTheme()
	theme.Groups = []designtokens.Group{{ID: web031ThemeGroupID, Name: "Brand"}}
	baseColor := designtokens.Color{Hex: "#224466", Opacity: 100}
	theme.BaseTokens = []designtokens.BaseToken{{ID: web031BaseTokenID, Name: "Primary", GroupID: web031ThemeGroupID,
		Kind: "color", Value: designtokens.Value{Color: &baseColor}}}
	theme.FeatureValues[web031FeatureKey+"/accent"] = designtokens.Value{BaseTokenID: web031BaseTokenID}
	theme.Fonts = []designtokens.Font{{Family: "Brand Sans", MediaID: fontID, Weight: "400", Style: "normal"}}
	theme.BrandLogoMediaID = logoID

	pageConfig := web020JSON(map[string]any{"format_version": 3, "page": map[string]any{
		"id": pageID, "name": "WEB-031 catalog",
		"placements": []any{map[string]any{
			"id": web031PlacementID, "slot": "main", "build": map[string]any{"featureKey": web031FeatureKey, "version": web031FeatureVer},
			"arguments": map[string]any{"hero": map[string]any{"image": sourceOne}},
			"dataBindings": []any{map[string]any{"inputKey": web031ContentInput, "entityId": web031EntityID, "fields": []any{
				map[string]any{"inputPath": "/title", "fieldId": web031TitleFieldID},
				map[string]any{"inputPath": "/image", "fieldId": web031ImageFieldID},
			}}},
		}},
	}})
	metadata := json.RawMessage(`{"formatVersion":1,"siteName":"WEB-031"}`)
	pageDigest := prerendercontract.HexDigest(pageConfig)
	snapshotKey := websiteSnapshotKey(pageID, snapshotID)
	owned.add(snapshotKey)
	t.Cleanup(func() { web031DeleteOwnedWebsiteKey(t, websiteData, snapshotKey) })
	snapshotPayload := web020JSON(map[string]any{
		"id": snapshotID, "page_id": pageID, "name": "WEB-031 catalog", "sequence": 1,
		"revision": 1, "content_revision": 2, "digest": pageDigest,
		"feature_pins": map[string]string{web031FeatureKey: web031FeatureVer}, "state": "ready", "created_at": time.Now().UTC(),
		"payload": map[string]any{"config": json.RawMessage(pageConfig), "metadata": metadata, "designSystem": theme},
	})
	seedWebsiteRecord(t, ctx, websiteData, snapshotKey, snapshotPayload, map[string]any{
		"record_type": "snapshot", "snapshot_id": snapshotID, "page_id": pageID, "state": "ready", "parent_id": "",
	})
	snapshot, err := websiteService.GetSnapshot(websiteCtx, snapshotID)
	if err != nil || snapshot.State != "ready" || snapshot.Payload == nil || snapshot.Payload.DesignSystem == nil {
		t.Fatalf("read WEB-031 v2 Website snapshot: %+v, %v", snapshot, err)
	}

	contentRepository, err := contentrepo.New(contentData)
	if err != nil {
		t.Fatalf("construct Content repository: %v", err)
	}
	contentService, err := contentapp.New(contentRepository, web031ContentFiles{files: testCoreFilesAdapter{files: files, session: serviceSession}})
	if err != nil {
		t.Fatalf("construct Content service: %v", err)
	}
	localeConfig, err := contentService.ReplaceLocaleConfig(ctx, contentapi.ReplaceLocaleConfigRequest{
		ExpectedRevision: 0, IdempotencyKey: scenarioID + "-locale-catalog",
		Locales: []string{locale}, DefaultLocale: locale,
	})
	if err != nil || localeConfig.Revision != 1 {
		t.Fatalf("initialize WEB-031 Content locale catalog: result=%+v err=%v", localeConfig, err)
	}
	scenarioCatalog := &web020LocaleCatalog{}
	scenarioCatalog.revision.Store(localeConfig.Revision)
	pageSchema := contentdomain.Schema{
		State: "ready", PageSnapshotID: snapshotID, PageID: pageID, Locale: locale, LocaleCatalogRevision: localeConfig.Revision,
		ModelRevision: websiteModel.ModelRevision, ModelDigest: websiteModel.Digest, PageRevision: snapshot.Revision,
		PageDigest: snapshot.Digest, DataModel: websiteModel.DataModel, Model: model,
		Placements: []contentdomain.PlacementView{{ID: web031PlacementID, Inputs: []contentdomain.PlacementInput{{
			InputKey: web031ContentInput, Kind: "collection", EntityID: web031EntityID,
			Fields: []contentdomain.PlacementField{{InputPath: "/title", FieldID: web031TitleFieldID}, {InputPath: "/image", FieldID: web031ImageFieldID}},
		}}}},
	}
	globalSchema := pageSchema
	globalSchema.State, globalSchema.PageSnapshotID, globalSchema.PageID = "global", "", ""
	globalSchema.PageRevision, globalSchema.PageDigest, globalSchema.Placements = 0, "", nil
	globalContent, err := contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema, "")
	if err != nil {
		t.Fatalf("initialize locale-global Content workspace: %v", err)
	}
	if _, err := contentService.GetLocaleConfig(ctx); err != nil {
		t.Fatalf("reread WEB-031 Content locale catalog after workspace initialization: %v", err)
	}
	if _, err := contentRepository.Get(ctx, locale); err != nil {
		t.Fatalf("reread WEB-031 Content workspace before first draft: %v", err)
	}
	if _, err := files.StatFile(ctx, serviceSession, sourceOne); err != nil {
		t.Fatalf("verify WEB-031 source media before Content draft: %v", err)
	}

	processorImage := os.Getenv("WEBSITE_TEST_MEDIA_IMAGE")
	if processorImage == "" {
		t.Fatal("set WEBSITE_TEST_MEDIA_IMAGE to a pinned media worker image")
	}
	dockerBinary := os.Getenv("WEBSITE_TEST_DOCKER_BINARY")
	if dockerBinary == "" {
		t.Fatal("set WEBSITE_TEST_DOCKER_BINARY to the run-scoped Docker wrapper")
	}
	mediaStaging := t.TempDir()
	if err := os.Chmod(mediaStaging, 0o700); err != nil {
		t.Fatalf("secure WEB-031 media staging: %v", err)
	}
	mediaSandbox, err := workerMedia.NewDockerSandbox(ctx, workerMedia.DockerSandboxConfig{
		Image: processorImage, Executor: websiteTestExecutor(t), StagingRoot: mediaStaging,
		CPUs: "1", MemoryLimitBytes: 256 << 20, PIDsLimit: 16,
		MaxInputBytes: 4 << 20, MaxOutputBytes: 4 << 20,
		MaxPixels: 4096, MaxStreams: 4, MaxFrames: 300, Timeout: 60 * time.Second,
	})
	if err != nil {
		t.Fatalf("construct pinned WEB-031 media processor: %v", err)
	}
	if !mediaSandbox.Isolated() {
		t.Fatal("WEB-031 media processor did not prove kernel isolation")
	}
	preparedOne := web031PrepareMedia(t, ctx, files, serviceSession, websiteData, owned, mediaSandbox, snapshotID, sourceOne, profile)
	preparedTwo := web031PrepareMedia(t, ctx, files, serviceSession, websiteData, owned, mediaSandbox, snapshotID, sourceTwo, profile)

	globalContent, err = contentService.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, globalSchema,
		contentapi.SaveWorkspaceDraftRequest{IdempotencyKey: scenarioID + "-records-one", ExpectedRevision: globalContent.Revision,
			Records: []contentapi.RecordInput{{ClientKey: "first", EntityID: web031EntityID, SortOrder: 0,
				Values: map[string]any{"title": "First published card", "image": sourceOne}}}, Selections: []contentapi.Selection{}})
	if err != nil {
		t.Fatalf("save first locale-global records: %v", err)
	}
	firstRecordID := globalContent.ClientRecordIDs["first"]
	pageContent, err := contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, pageSchema, snapshotID)
	if err != nil {
		t.Fatalf("initialize page-scoped Content selections: %v", err)
	}
	pageContent, err = contentService.SavePageSelections(ctx, contracts.AuthorizationSubject{}, pageSchema,
		contentapi.SavePageSelectionsRequest{SnapshotID: snapshotID, IdempotencyKey: scenarioID + "-selection-one",
			ExpectedRevision: pageContent.Revision, ExpectedSelectionRevision: pageContent.SelectionRevision,
			Selections: []contracts.PublishedContentSelection{{PageID: pageID, PlacementID: web031PlacementID,
				InputKey: web031ContentInput, Mode: "ids", RecordIDs: []string{firstRecordID}}}})
	if err != nil {
		t.Fatalf("save first stable page selection: %v", err)
	}
	globalContent, err = contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema, "")
	if err != nil {
		t.Fatalf("read locale workspace before first publish: %v", err)
	}
	firstPublished, err := contentService.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema,
		contentapi.PublishWorkspaceRequest{IdempotencyKey: scenarioID + "-publish-one", ExpectedRevision: globalContent.Revision})
	if err != nil || firstPublished.PublishedRevision != 1 {
		t.Fatalf("publish first locale revision = %+v, %v", firstPublished, err)
	}

	secondSource := sourceTwo
	secondRecordInput := contentapi.RecordInput{ClientKey: "second", EntityID: web031EntityID, SortOrder: 1,
		Values: map[string]any{"title": "Second published card", "image": secondSource}}
	globalContent, err = contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema, "")
	if err != nil {
		t.Fatalf("read locale workspace before second draft: %v", err)
	}
	globalContent, err = contentService.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, globalSchema,
		contentapi.SaveWorkspaceDraftRequest{IdempotencyKey: scenarioID + "-records-two", ExpectedRevision: globalContent.Revision,
			Records: []contentapi.RecordInput{
				{ID: firstRecordID, EntityID: web031EntityID, SortOrder: 0, Values: map[string]any{"title": "First published card", "image": sourceOne}},
				secondRecordInput,
			}, Selections: []contentapi.Selection{}})
	if err != nil {
		t.Fatalf("save second locale-global records: %v", err)
	}
	secondRecordID := globalContent.ClientRecordIDs["second"]
	pageContent, err = contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, pageSchema, snapshotID)
	if err != nil {
		t.Fatalf("read page selections before second selection: %v", err)
	}
	pageContent, err = contentService.SavePageSelections(ctx, contracts.AuthorizationSubject{}, pageSchema,
		contentapi.SavePageSelectionsRequest{SnapshotID: snapshotID, IdempotencyKey: scenarioID + "-selection-two",
			ExpectedRevision: pageContent.Revision, ExpectedSelectionRevision: pageContent.SelectionRevision,
			Selections: []contracts.PublishedContentSelection{{PageID: pageID, PlacementID: web031PlacementID,
				InputKey: web031ContentInput, Mode: "ids", RecordIDs: []string{secondRecordID}}}})
	if err != nil {
		t.Fatalf("save second stable page selection: %v", err)
	}
	globalContent, err = contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema, "")
	if err != nil {
		t.Fatalf("read locale workspace before second publish: %v", err)
	}
	secondPublished, err := contentService.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema,
		contentapi.PublishWorkspaceRequest{IdempotencyKey: scenarioID + "-publish-two", ExpectedRevision: globalContent.Revision})
	if err != nil || secondPublished.PublishedRevision != 2 {
		t.Fatalf("publish second locale revision = %+v, %v", secondPublished, err)
	}
	globalContent, err = contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema, "")
	if err != nil {
		t.Fatalf("read locale workspace before post-publication draft edit: %v", err)
	}
	globalContent, err = contentService.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, globalSchema,
		contentapi.SaveWorkspaceDraftRequest{IdempotencyKey: scenarioID + "-draft-after-publish", ExpectedRevision: globalContent.Revision,
			Records: []contentapi.RecordInput{
				{ID: firstRecordID, EntityID: web031EntityID, SortOrder: 0, Values: map[string]any{"title": "First published card", "image": sourceOne}},
				{ID: secondRecordID, EntityID: web031EntityID, SortOrder: 1, Values: map[string]any{"title": "Draft-only edit", "image": sourceOne}},
			}, Selections: []contentapi.Selection{}})
	if err != nil {
		t.Fatalf("edit Content draft after publication: %v", err)
	}
	globalContent, err = contentService.GetWorkspace(ctx, contracts.AuthorizationSubject{}, globalSchema, "")
	if err != nil {
		t.Fatalf("reread latest Content draft: %v", err)
	}
	draftUpdated := false
	for _, record := range globalContent.Records {
		if record.ID == secondRecordID && record.Values["title"] == "Draft-only edit" && record.Values["image"] == sourceOne {
			draftUpdated = true
		}
	}
	if !draftUpdated || globalContent.PublishedRevision != secondPublished.PublishedRevision {
		t.Fatalf("post-publication draft reread = revision %d, published %d, records=%+v",
			globalContent.Revision, globalContent.PublishedRevision, globalContent.Records)
	}
	currentModel, err := websiteService.GetContentModel(websiteCtx)
	if err != nil || currentModel.ModelRevision != websiteModel.ModelRevision || currentModel.Digest != websiteModel.Digest {
		t.Fatalf("reread Website model after Content draft edit = revision %d digest %q, err=%v",
			currentModel.ModelRevision, currentModel.Digest, err)
	}
	currentLocaleConfig, err := contentService.GetLocaleConfig(ctx)
	if err != nil || currentLocaleConfig.Revision != localeConfig.Revision || currentLocaleConfig.DefaultLocale != locale {
		t.Fatalf("reread Content locale config = %+v, err=%v", currentLocaleConfig, err)
	}
	expectedHistory := map[int64]struct {
		recordID string
		title    string
		image    string
		count    int
	}{
		1: {recordID: firstRecordID, title: "First published card", image: sourceOne, count: 1},
		2: {recordID: secondRecordID, title: "Second published card", image: sourceTwo, count: 2},
	}
	for revision, expected := range expectedHistory {
		published, readErr := contentService.ReadPublishedContentAt(ctx, pageSchema, snapshotID, revision)
		if readErr != nil || published.ContentRevision != revision || len(published.Records) != expected.count ||
			len(published.Selections) != 1 || len(published.Selections[0].RecordIDs) != 1 ||
			published.Selections[0].RecordIDs[0] != expected.recordID {
			t.Fatalf("immutable Content publication %d = %+v, %v", revision, published, readErr)
		}
		foundPublishedValue := false
		for _, record := range published.Records {
			if record.ID == expected.recordID && record.Values["title"] == expected.title && record.Values["image"] == expected.image {
				foundPublishedValue = true
			}
		}
		if !foundPublishedValue {
			t.Fatalf("Content publication %d changed after draft edit; expected record %s title=%q image=%q, got %+v",
				revision, expected.recordID, expected.title, expected.image, published.Records)
		}
	}

	routerRepository, err := routesrepo.NewModuleDataRepository(routerData)
	if err != nil {
		t.Fatalf("construct WEB-031 Router repository: %v", err)
	}
	routerFiles := testCoreFilesAdapter{files: files, session: serviceSession}
	targetValidator, err := routerpresent.NewCoreTargetValidator(routerFiles, nil)
	if err != nil {
		t.Fatalf("construct WEB-031 Router target validator: %v", err)
	}
	routerAccess, err := composition.NewCoreAccess(runtime, credential, []string{"router_routes"})
	if err != nil {
		t.Fatalf("construct WEB-031 Router Core access: %v", err)
	}
	routeService, err := routesapp.New(routerRepository, routerAccess, routerAccess, targetValidator,
		routesapp.Config{AccessGroup: "router_routes", DefaultPageSize: 10, MaxPageSize: 100})
	if err != nil {
		t.Fatalf("construct WEB-031 Router service: %v", err)
	}
	routerAdapter, err := routerapi.NewAPIAdapter(routeService, nil)
	if err != nil {
		t.Fatalf("construct WEB-031 Router adapter: %v", err)
	}
	routerCtx, err := routerAdapter.Authenticate(ctx, credential)
	if err != nil {
		t.Fatalf("authenticate WEB-031 Router: %v", err)
	}
	initialManifest := web032StaticManifest(t, ctx, files, serviceSession, scenarioID+"-initial",
		"<!doctype html><html><body>WEB-031 initial target</body></html>")
	routePath := "/" + scenarioID
	initialTarget, err := routermodel.NewStaticArtifactTarget(locale, []routermodel.LocaleArtifactTarget{{
		Locale: locale, Revision: 1, ArtifactManifestFileID: initialManifest,
	}})
	if err != nil {
		t.Fatalf("construct initial WEB-031 route target: %v", err)
	}
	createRouteKey := scenarioID + "-route-create"
	route, err := routerAdapter.CreateRoute(routerCtx, routerapi.CreateRouteRequest{
		Path: routePath, Match: routermodel.MatchPrefix, Target: initialTarget, IdempotencyKey: createRouteKey,
	})
	if err != nil {
		t.Fatalf("create WEB-031 path-only Router route: %v", err)
	}
	routerOwned := &websiteOwnedKeys{store: routerData}
	routerOwned.add(web032RouteRecordKey(routePath), web032RouteIdempotencyKey(createRouteKey))
	t.Cleanup(func() { routerOwned.deleteAll(t) })

	contentProjection := web031ContentProjection{service: contentService, schema: pageSchema}
	routeProjection := web031RouteProjectionResolver{api: routerAdapter, authCtx: routerCtx}
	inputResolver, err := websiteapp.NewModuleBuildInputResolver(websiteData, contentProjection, routeProjection, prerenderImage)
	if err != nil {
		t.Fatalf("construct WEB-031 pinned build-input resolver: %v", err)
	}
	planResolver, err := websiteapp.NewModuleBuildPlanResolver(websiteData, contentProjection, ports.Files, web031ProcessorName)
	if err != nil {
		t.Fatalf("construct WEB-031 build-plan resolver: %v", err)
	}
	service, err := websiteapp.NewService(websiteapp.Config{
		AccessGroup: "features", CoordinatorAccessGroup: "features", BuildWorkflow: tracking,
		LocaleCatalog: scenarioCatalog, BuildInputResolver: inputResolver, BuildPlanResolver: planResolver, BuildFiles: ports.Files,
		BuildOperationID: websiteworkflow.OperationID, BuildContractVersion: websiteworkflow.ContractVersion, PrerenderImageDigest: prerenderImage,
	}, websiteData, ports.Authority, ports.Sessions)
	if err != nil {
		t.Fatalf("construct production Website build service for WEB-031: %v", err)
	}
	serviceCtx, err := service.Authenticate(ctx, credential)
	if err != nil {
		t.Fatalf("authenticate production Website build service: %v", err)
	}

	firstInput, firstPlan := web031ResolvePlan(t, serviceCtx, snapshot, route, locale, firstPublished.PublishedRevision, scenarioCatalog, inputResolver, planResolver)
	web031AssertPreparedVariantAssets(t, firstPlan, routePath, firstPlan.Page.Placements[0].Context.Arguments["hero"].(map[string]any)["image"].(string), preparedOne)
	if firstPlan.Content.Revision != firstPublished.PublishedRevision || len(firstPlan.Page.Placements) != 1 ||
		firstPlan.Page.Placements[0].Context.Content[web031ContentInput].([]any)[0].(map[string]any)["title"] != "First published card" {
		t.Fatalf("first plan did not pin the first immutable publication: %+v", firstPlan.Content)
	}
	firstJob := web031Build(t, ctx, serviceCtx, service, snapshot, route, locale, firstPublished.PublishedRevision,
		scenarioID+"-build-one", owned)
	firstDigest, err := prerendercontract.InputDigest(firstInput)
	if err != nil || firstJob.InputDigest != firstDigest {
		t.Fatalf("first build input digest = %s; expected plan input digest", firstJob.InputDigest)
	}
	firstReady := web020AwaitBuild(t, serviceCtx, service, firstJob.ID)
	if firstReady.State != "ready" || firstReady.ArtifactManifestFileID == "" {
		planBytes, marshalErr := json.Marshal(firstPlan)
		if marshalErr != nil {
			t.Fatalf("marshal first WEB-031 plan for direct worker diagnostics: %v", marshalErr)
		}
		directRequest := prerender.Request{TaskID: uuid.NewString(), IdempotencyKey: scenarioID + "-direct-debug",
			Plan: planBytes, PlanDigest: prerendercontract.HexDigest(planBytes), InputDigest: firstDigest}
		directResult, directErr := worker.Render(ctx, directRequest)
		if directErr == nil {
			web020TrackFile(t, files, serviceSession, directResult.Manifest.FileID)
			for _, artifact := range directResult.Artifacts {
				web020TrackFile(t, files, serviceSession, artifact.FileID)
			}
		}
		t.Fatalf("first Content build did not reach ready: job=%+v diagnostics=%+v", firstReady,
			map[string]any{"tasks": web031WorkflowTaskDiagnostics(serviceCtx, tracking, firstJob.ID),
				"direct_worker_error": directErr, "direct_worker_result": directResult})
	}
	firstRouterManifestID, firstRouterManifest, firstArtifactManifest := web031PersistRouterManifest(t, ctx, files,
		serviceSession, firstReady, scenarioID+"-router-one")
	web031TrackBuildArtifacts(t, ctx, files, serviceSession, firstReady)
	firstRoute, err := routerAdapter.GetRoute(routerCtx, route.ID)
	if err != nil {
		t.Fatalf("read WEB-031 route before first activation: %v", err)
	}
	firstSlot, ok := firstRoute.Target.LocaleTarget(locale)
	if !ok || firstSlot.Revision != 1 || firstSlot.ArtifactManifestFileID != initialManifest {
		t.Fatalf("unexpected initial WEB-031 route slot: %+v", firstRoute.Target)
	}
	firstCASKey := scenarioID + "-route-cas-one"
	routerOwned.add(web032RouteIdempotencyKey(firstCASKey))
	if _, err := routerAdapter.ReplaceLocaleTarget(routerCtx, routerapi.ReplaceLocaleTargetRequest{
		RouteID: route.ID, Locale: locale, ArtifactManifestFileID: firstRouterManifestID,
		ExpectedRouteRevision: firstRoute.Revision, ExpectedRevision: firstSlot.Revision, IdempotencyKey: firstCASKey,
	}); err != nil {
		t.Fatalf("activate first WEB-031 immutable artifact by Router CAS: %v", err)
	}
	routerHTTP := web031RouterServer(t, routerAdapter, routerCtx, route.ID, routerFiles)
	web031AssertPublicArtifact(t, ctx, routerHTTP.Client(), routerHTTP.URL, routePath, locale, files, serviceSession,
		firstPlan, firstRouterManifest, firstArtifactManifest, sourceOne, sourceTwo, logoID, fontID)

	secondInput, secondPlan := web031ResolvePlan(t, serviceCtx, snapshot, route, locale, secondPublished.PublishedRevision, scenarioCatalog, inputResolver, planResolver)
	secondPlacement := secondPlan.Page.Placements[0].Context
	web031AssertPreparedVariantAssets(t, secondPlan, routePath, secondPlacement.Arguments["hero"].(map[string]any)["image"].(string), preparedOne)
	secondItem := secondPlacement.Content[web031ContentInput].([]any)[0].(map[string]any)
	web031AssertPreparedVariantAssets(t, secondPlan, routePath, secondItem["image"].(string), preparedTwo)
	if secondPlan.Content.Revision != secondPublished.PublishedRevision || secondPlan.Content.Digest == firstPlan.Content.Digest ||
		firstInput.ContentDataDigest == secondInput.ContentDataDigest || firstInput.LocaleSelectionDigest == secondInput.LocaleSelectionDigest {
		t.Fatalf("second plan did not pin changed Content data and selection: first=%+v second=%+v", firstInput, secondInput)
	}
	secondContext := secondItem
	if secondContext["title"] != "Second published card" || secondContext["image"] == firstPlan.Page.Placements[0].Context.Content[web031ContentInput].([]any)[0].(map[string]any)["image"] {
		t.Fatalf("second plan did not project the later selected media record: %#v", secondContext)
	}
	secondJob := web031Build(t, ctx, serviceCtx, service, snapshot, route, locale, secondPublished.PublishedRevision,
		scenarioID+"-build-two", owned)
	if secondJob.InputDigest == firstJob.InputDigest {
		t.Fatal("later Content publication reused the first build input digest")
	}
	secondReady := web020AwaitBuild(t, serviceCtx, service, secondJob.ID)
	if secondReady.State != "ready" || secondReady.ArtifactManifestFileID == "" {
		t.Fatalf("second Content build did not reach ready: job=%+v workflow=%+v", secondReady,
			web031WorkflowTaskDiagnostics(serviceCtx, tracking, secondJob.ID))
	}
	secondRouterManifestID, secondRouterManifest, secondArtifactManifest := web031PersistRouterManifest(t, ctx, files,
		serviceSession, secondReady, scenarioID+"-router-two")
	web031TrackBuildArtifacts(t, ctx, files, serviceSession, secondReady)
	currentRoute, err := routerAdapter.GetRoute(routerCtx, route.ID)
	if err != nil {
		t.Fatalf("read WEB-031 route before second activation: %v", err)
	}
	currentSlot, ok := currentRoute.Target.LocaleTarget(locale)
	if !ok || currentSlot.Revision != 2 || currentSlot.ArtifactManifestFileID != firstRouterManifestID {
		t.Fatalf("first Router CAS was not retained before second build: %+v", currentRoute.Target)
	}
	secondCASKey := scenarioID + "-route-cas-two"
	routerOwned.add(web032RouteIdempotencyKey(secondCASKey))
	if _, err := routerAdapter.ReplaceLocaleTarget(routerCtx, routerapi.ReplaceLocaleTargetRequest{
		RouteID: route.ID, Locale: locale, ArtifactManifestFileID: secondRouterManifestID,
		ExpectedRouteRevision: currentRoute.Revision, ExpectedRevision: currentSlot.Revision, IdempotencyKey: secondCASKey,
	}); err != nil {
		t.Fatalf("activate second WEB-031 immutable artifact by Router CAS: %v", err)
	}
	web031AssertPublicArtifact(t, ctx, routerHTTP.Client(), routerHTTP.URL, routePath, locale, files, serviceSession,
		secondPlan, secondRouterManifest, secondArtifactManifest, sourceOne, sourceTwo, logoID, fontID)
	if _, err := files.StatFile(ctx, serviceSession, firstArtifactManifest.Artifacts[0].FileID); err != nil {
		t.Fatalf("first publication artifact was not immutable after second CAS: %v", err)
	}
}

type web031ContentFiles struct{ files testCoreFilesAdapter }

func (adapter web031ContentFiles) StatFile(ctx context.Context, _ contracts.AuthorizationSubject, fileID string) (contracts.File, error) {
	return adapter.files.StatFile(ctx, fileID)
}

type web031ContentProjection struct {
	service *contentapp.Service
	schema  contentdomain.Schema
}

func (projection web031ContentProjection) ResolveContentBuildProjection(ctx context.Context, snapshotID, locale string) (websiteapp.ContentBuildProjection, error) {
	return projection.ResolveContentBuildProjectionPinned(ctx, snapshotID, locale, 0)
}

func (projection web031ContentProjection) ResolveContentBuildProjectionPinned(ctx context.Context, snapshotID, locale string, revision int64) (websiteapp.ContentBuildProjection, error) {
	if projection.service == nil || locale != projection.schema.Locale || snapshotID != projection.schema.PageSnapshotID {
		return websiteapp.ContentBuildProjection{}, websiteapi.ErrUnavailable
	}
	publication, err := projection.service.ReadPublishedContentAt(ctx, projection.schema, snapshotID, revision)
	if err != nil {
		return websiteapp.ContentBuildProjection{}, err
	}
	records := make([]contracts.PublishedContentRecord, len(publication.Records))
	for index, record := range publication.Records {
		records[index] = contracts.PublishedContentRecord{ID: record.ID, TranslationID: record.TranslationID, Locale: record.Locale,
			EntityID: record.EntityID, SortOrder: record.SortOrder, Values: record.Values}
	}
	selections := make([]contracts.PublishedContentSelection, len(publication.Selections))
	for index, selection := range publication.Selections {
		selections[index] = contracts.PublishedContentSelection{PageID: selection.PageID, PlacementID: selection.PlacementID,
			InputKey: selection.InputKey, Mode: selection.Mode, RecordIDs: selection.RecordIDs}
	}
	selectionDigest, err := contracts.ContentSelectionDigest(selections)
	if err != nil {
		return websiteapp.ContentBuildProjection{}, err
	}
	contentDigest, err := contracts.ContentDataDigest(records, selections)
	if err != nil {
		return websiteapp.ContentBuildProjection{}, err
	}
	return websiteapp.ContentBuildProjection{PublicationRevision: publication.ContentRevision, SelectionDigest: selectionDigest,
		ContentDigest: contentDigest, Records: records, Selections: selections}, nil
}

type web031RouteProjectionResolver struct {
	api     routerapi.Contract
	authCtx context.Context
}

func (resolver web031RouteProjectionResolver) ResolveBuildRouteProjection(ctx context.Context, routeID string) (websiteapp.BuildRouteProjection, error) {
	if resolver.api == nil || resolver.authCtx == nil {
		return websiteapp.BuildRouteProjection{}, websiteapi.ErrUnavailable
	}
	route, err := resolver.api.GetRoute(resolver.authCtx, routeID)
	if err != nil {
		return websiteapp.BuildRouteProjection{}, err
	}
	return websiteapp.BuildRouteProjection{ID: route.ID, Path: route.Path, Revision: route.Revision, State: route.State}, nil
}

func web031ContentRecordKeys(locale, pageID string, revisions int) []contracts.RecordKey {
	keys := []contracts.RecordKey{
		{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: "locale-catalog"},
		{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: "workspace/" + locale},
		{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: "page-index/" + locale + "/" + pageID},
		{Namespace: "content/workspaces", ScopeType: "page", ScopeID: pageID, RecordKey: "page-selections/" + locale},
	}
	for revision := 1; revision <= revisions; revision++ {
		keys = append(keys,
			contracts.RecordKey{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: fmt.Sprintf("history/%s/%020d", locale, revision)},
			contracts.RecordKey{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: fmt.Sprintf("publication-intent/%s/%020d", locale, revision)},
		)
	}
	return keys
}

func web031DeleteOwnedWebsiteKey(t *testing.T, store contracts.RecordDataStore, key contracts.RecordKey) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	record, err := store.Get(ctx, key)
	if errors.Is(err, contracts.ErrRecordNotFound) {
		return
	}
	if err != nil {
		t.Errorf("read WEB-031 snapshot during model restoration: %v", err)
		return
	}
	if err := store.Delete(ctx, key, record.Revision); err != nil && !errors.Is(err, contracts.ErrRecordNotFound) {
		t.Errorf("delete WEB-031 snapshot before model restoration: %v", err)
	}
}

func web031CreateFile(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session, contentType string, body []byte, note string) string {
	t.Helper()
	id, err := files.CreateFileVerified(ctx, session, uuid.NewString(), []string{"features"}, map[string]string{"scenario": note},
		contentType, int64(len(body)), prerendercontract.HexDigest(body), bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create %s: %v", note, err)
	}
	return id
}

func web031FeatureZIP(t *testing.T, manifest []byte, assets map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entries := map[string][]byte{"manifest.json": manifest}
	for name, body := range assets {
		entries[name] = body
	}
	for _, name := range []string{"manifest.json", "assets/app.js", "assets/card.css"} {
		body, exists := entries[name]
		if !exists {
			t.Fatalf("WEB-031 ZIP is missing required fixture entry %q", name)
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatalf("create WEB-031 ZIP entry %s: %v", name, err)
		}
		if _, err := entry.Write(body); err != nil {
			t.Fatalf("write WEB-031 ZIP entry %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close WEB-031 feature ZIP: %v", err)
	}
	return buffer.Bytes()
}

func web031CheckFeatureZIP(t *testing.T, encoded, manifest []byte, expected map[string][]byte) {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(encoded), int64(len(encoded)))
	if err != nil {
		t.Fatalf("open WEB-031 feature ZIP: %v", err)
	}
	seenManifest := false
	seenAssets := make(map[string]bool)
	for _, file := range reader.File {
		body, readErr := file.Open()
		if readErr != nil {
			t.Fatalf("open WEB-031 ZIP entry %s: %v", file.Name, readErr)
		}
		content, readErr := io.ReadAll(io.LimitReader(body, 1<<20))
		_ = body.Close()
		if readErr != nil {
			t.Fatalf("read WEB-031 ZIP entry %s: %v", file.Name, readErr)
		}
		if file.Name == "manifest.json" {
			seenManifest = bytes.Equal(content, manifest)
			continue
		}
		if !bytes.Equal(content, expected[file.Name]) {
			t.Fatalf("WEB-031 ZIP entry %s differs from pinned extracted file", file.Name)
		}
		seenAssets[file.Name] = true
	}
	if !seenManifest || !seenAssets["assets/app.js"] || !seenAssets["assets/card.css"] {
		t.Fatalf("WEB-031 ZIP is incomplete: manifest=%t assets=%v", seenManifest, seenAssets)
	}
}

func web031PrepareMedia(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session,
	store contracts.RecordDataStore, owned *websiteOwnedKeys, sandbox *workerMedia.DockerSandbox,
	snapshotID, sourceID string, profile mediaprofile.Profile) map[string]map[string]any {
	t.Helper()
	source, err := files.StatFile(ctx, session, sourceID)
	if err != nil {
		t.Fatalf("stat WEB-031 media source: %v", err)
	}
	profileDigest, err := mediaprofile.Digest(profile, web031ProcessorName)
	if err != nil {
		t.Fatalf("digest WEB-031 media profile: %v", err)
	}
	outputs := make(map[string]map[string]any, len(profile.Renditions))
	for _, rendition := range profile.Renditions {
		reader, _, err := files.ReadFile(ctx, session, sourceID)
		if err != nil {
			t.Fatalf("read WEB-031 media source: %v", err)
		}
		request := mediaprofile.WorkRequest{
			Version: mediaprofile.WorkContractVersion, JobID: uuid.NewString(), SnapshotID: snapshotID,
			PlacementID: web031PlacementID, FieldPath: "/hero/image", SourceFileID: sourceID,
			SourceSHA256: source.SHA256, ProfileDigest: profileDigest, ProcessorVersion: web031ProcessorName,
			OutputName: rendition.Name, IdempotencyKey: uuid.NewString(),
			InputDigest: prerendercontract.HexDigest([]byte(sourceID + ":" + rendition.Name)), Profile: profile,
		}
		processed, processErr := sandbox.Process(ctx, request, profile, reader)
		_ = reader.Close()
		if processErr != nil || processed.Body == nil {
			t.Fatalf("process WEB-031 %s media rendition: %v", rendition.Name, processErr)
		}
		outputBytes, readErr := io.ReadAll(io.LimitReader(processed.Body, 4<<20))
		_ = processed.Body.Close()
		if readErr != nil || int64(len(outputBytes)) != processed.Size || prerendercontract.HexDigest(outputBytes) != processed.SHA256 {
			t.Fatalf("verify WEB-031 %s rendition bytes: size=%d metadata=%d err=%v", rendition.Name, len(outputBytes), processed.Size, readErr)
		}
		outputID := web031CreateFile(t, ctx, files, session, processed.ContentType, outputBytes, "WEB-031 "+rendition.Name+" rendition")
		web020TrackFile(t, files, session, outputID)
		outputs[rendition.Name] = map[string]any{"file_id": outputID, "checksum": processed.SHA256,
			"content_type": processed.ContentType, "size": processed.Size}
	}
	identityPayload, err := json.Marshal([]string{sourceID, strings.ToLower(source.SHA256), profileDigest, web031ProcessorName})
	if err != nil {
		t.Fatal(err)
	}
	identity := sha256.Sum256(identityPayload)
	identityHex := hex.EncodeToString(identity[:])
	key := websiterepo.MediaPreparedKey(identityHex)
	owned.add(key)
	prepared := web020JSON(map[string]any{"record_type": "media_prepared", "source_file_id": sourceID,
		"source_sha256": strings.ToLower(source.SHA256), "profile_digest": profileDigest,
		"processor_version": web031ProcessorName, "outputs": outputs})
	index := web020JSON(map[string]any{"record_type": "media_prepared", "source_file_id": sourceID,
		"profile_digest": profileDigest, "processor_version": web031ProcessorName})
	if _, err := store.Put(ctx, key, contracts.RecordValue{Payload: prepared, PayloadVersion: 1, IndexData: index}, 0); err != nil {
		t.Fatalf("persist canonical WEB-031 prepared-media receipt: %v", err)
	}
	return outputs
}

func web031ResolvePlan(t *testing.T, ctx context.Context, snapshot websiteapi.Snapshot, route routerapi.Route, locale string,
	revision int64, catalog websiteapp.LocaleCatalogResolver, inputResolver websiteapp.BuildInputResolver,
	planResolver websiteapp.BuildPlanResolver) (prerendercontract.TrustedInput, prerendercontract.Plan) {
	t.Helper()
	pinned, ok := inputResolver.(websiteapp.PinnedBuildInputResolver)
	if !ok {
		t.Fatal("WEB-031 build input resolver does not support immutable Content revision pins")
	}
	catalogRevision, err := catalog.LocaleCatalogRevision(ctx, locale)
	if err != nil {
		t.Fatalf("read WEB-031 locale catalog: %v", err)
	}
	input, err := pinned.ResolveBuildInputPinned(ctx, snapshot, route.ID, locale, catalogRevision, revision)
	if err != nil {
		t.Fatalf("resolve WEB-031 pinned input revision %d: %v", revision, err)
	}
	plan, err := planResolver.ResolveBuildPlan(ctx, snapshot, input)
	if err != nil {
		t.Fatalf("resolve WEB-031 render plan revision %d: %v", revision, err)
	}
	if err := prerendercontract.ValidatePlan(plan); err != nil {
		t.Fatalf("validate WEB-031 render plan revision %d: %v", revision, err)
	}
	return input, plan
}

func web031AssertPreparedVariantAssets(t *testing.T, plan prerendercontract.Plan, routePath, primaryURL string,
	outputs map[string]map[string]any) {
	t.Helper()
	if len(plan.Page.Placements) != 1 {
		t.Fatalf("WEB-031 plan has %d placements; want 1", len(plan.Page.Placements))
	}
	variants, exists := plan.Page.Placements[0].Context.Media[primaryURL]
	if !exists || len(variants) != len(outputs) {
		t.Fatalf("WEB-031 media context for %q = %#v; want %d prepared variants", primaryURL, variants, len(outputs))
	}
	base := strings.TrimSuffix(routePath, "/") + "/"
	for name, output := range outputs {
		fileID, ok := output["file_id"].(string)
		if !ok || fileID == "" {
			t.Fatalf("WEB-031 prepared %s output has invalid file_id: %#v", name, output["file_id"])
		}
		variantURL, ok := variants[name]
		if !ok || !strings.HasPrefix(variantURL, base) {
			t.Fatalf("WEB-031 prepared %s URL = %q; want route-scoped URL under %q", name, variantURL, base)
		}
		assetPath := strings.TrimPrefix(variantURL, base)
		if assetPath == "" || path.Clean(assetPath) != assetPath {
			t.Fatalf("WEB-031 prepared %s URL has unsafe asset path %q", name, assetPath)
		}
		found := false
		for _, asset := range plan.Assets {
			if asset.Path == assetPath && asset.FileID == fileID {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("WEB-031 prepared %s output %s is absent from route plan asset %q", name, fileID, assetPath)
		}
	}
}

func web031Build(t *testing.T, ctx, authCtx context.Context, service *websiteapp.Service, snapshot websiteapi.Snapshot,
	route routerapi.Route, locale string, contentRevision int64, idempotencyKey string, owned *websiteOwnedKeys) websiteapi.BuildJob {
	t.Helper()
	job, err := service.BuildSnapshot(authCtx, websiteapi.BuildSnapshotRequest{SnapshotID: snapshot.ID,
		ExpectedSnapshotRevision: snapshot.Revision, RouteID: route.ID, Locale: locale,
		ExpectedContentRevision: contentRevision, IdempotencyKey: idempotencyKey})
	if err != nil || job.ID == "" {
		t.Fatalf("start production WEB-031 build for Content revision %d: %+v, %v", contentRevision, job, err)
	}
	owned.add(websiterepo.BuildKey(job.ID))
	joined := strings.Join([]string{snapshot.ID, route.ID, locale, job.InputDigest, idempotencyKey}, "\x00")
	owned.add(websiterepo.BuildIdempotencyKey(joined), websiterepo.BuildIdempotencyKey("caller/"+idempotencyKey))
	return job
}

func web031WorkflowTaskDiagnostics(ctx context.Context, tracking *web020WorkflowClient, buildID string) any {
	started, found := tracking.startedFor(buildID)
	if !found {
		return "workflow start receipt not found"
	}
	detail, err := tracking.control.Get(ctx, started.receipt.WorkflowID, core.WorkflowDetailFilter{Limit: 100})
	if err != nil {
		return fmt.Sprintf("read workflow task diagnostics: %v", err)
	}
	return map[string]any{"state": detail.Workflow.State, "tasks": detail.TaskPage.Items}
}

func web031PersistRouterManifest(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session,
	build websiteapi.BuildJob, key string) (string, featureruntime.ArtifactManifest, prerendercontract.Manifest) {
	t.Helper()
	encoded := web020ReadCoreFile(t, ctx, files, session, build.ArtifactManifestFileID, 1<<20)
	source, err := prerendercontract.VerifyManifest(encoded, build.InputDigest)
	if err != nil {
		t.Fatalf("verify WEB-031 immutable prerender manifest: %v", err)
	}
	manifest := featureruntime.ArtifactManifest{Format: "static-page-artifact/v1", Assets: map[string]featureruntime.ArtifactFile{}}
	for _, artifact := range source.Artifacts {
		entry := featureruntime.ArtifactFile{FileID: artifact.FileID, ContentType: artifact.MediaType, SHA256: artifact.SHA256, Size: artifact.Size}
		if artifact.Path == "index.html" {
			manifest.Document = entry
		} else {
			manifest.Assets[artifact.Path] = entry
		}
	}
	if manifest.Document.FileID == "" || len(manifest.Assets) == 0 {
		t.Fatal("WEB-031 prerender artifact is missing its document or declared assets")
	}
	encoded, err = json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode WEB-031 Router artifact manifest: %v", err)
	}
	manifest.Digest, err = featureruntime.ArtifactDigest(encoded)
	if err != nil {
		t.Fatalf("digest WEB-031 Router artifact manifest: %v", err)
	}
	encoded, err = json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode digest-pinned WEB-031 Router manifest: %v", err)
	}
	id := web031CreateFile(t, ctx, files, session, "application/json", encoded, key+" Router manifest")
	web020TrackFile(t, files, session, id)
	return id, manifest, source
}

func web031TrackBuildArtifacts(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session, build websiteapi.BuildJob) {
	t.Helper()
	web020TrackFile(t, files, session, build.ArtifactManifestFileID)
	encoded := web020ReadCoreFile(t, ctx, files, session, build.ArtifactManifestFileID, 1<<20)
	manifest, err := prerendercontract.VerifyManifest(encoded, build.InputDigest)
	if err != nil {
		t.Fatalf("read WEB-031 build artifact list for cleanup: %v", err)
	}
	for _, artifact := range manifest.Artifacts {
		web020TrackFile(t, files, session, artifact.FileID)
	}
}

func web031FontBytes(t *testing.T) []byte {
	t.Helper()
	font, err := base64.StdEncoding.DecodeString(web031FontFixtureBase64)
	if err != nil {
		t.Fatalf("decode WEB-031 WOFF2 fixture: %v", err)
	}
	if len(font) < 48 || string(font[:4]) != "wOF2" || int(binary.BigEndian.Uint32(font[8:12])) != len(font) ||
		binary.BigEndian.Uint16(font[12:14]) == 0 || binary.BigEndian.Uint32(font[16:20]) == 0 {
		t.Fatalf("WEB-031 font fixture has an invalid WOFF2 header: len=%d signature=%q", len(font), font[:min(len(font), 4)])
	}
	return font
}

func web031RouterServer(t *testing.T, api routerapi.Contract, authCtx context.Context, routeID string,
	files testCoreFilesAdapter) *httptest.Server {
	t.Helper()
	delivery, err := routerpresent.NewCoreDelivery(files, web032RouteResolver{api: api, authCtx: authCtx, routeID: routeID}, nil)
	if err != nil {
		t.Fatalf("construct WEB-031 Router public delivery: %v", err)
	}
	handler, err := routerpresent.NewHandler(web032RouterHTTPAPI{Contract: api, delivery: delivery},
		routerpresent.Config{MaxJSONBytes: 1 << 20, DefaultPageSize: 10, MaxPageSize: 100})
	if err != nil {
		t.Fatalf("construct WEB-031 Router HTTP handler: %v", err)
	}
	server := httptest.NewServer(handler.PublicHTTPHandler())
	t.Cleanup(server.Close)
	return server
}

func web031AssertPublicArtifact(t *testing.T, ctx context.Context, client *http.Client, origin, routePath, locale string,
	files core.FilesCapability, session core.Session,
	plan prerendercontract.Plan, routeManifest featureruntime.ArtifactManifest, prerenderManifest prerendercontract.Manifest,
	sourceOne, sourceTwo, logoID, fontID string) {
	t.Helper()
	response, body := web031GET(t, client, origin+routePath)
	if response.StatusCode != http.StatusOK || !strings.Contains(response.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("public WEB-031 document status/cache = %d/%q body=%s", response.StatusCode, response.Header.Get("Cache-Control"), body)
	}
	contentType, _, parseErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if parseErr != nil || contentType != "text/html" {
		t.Fatalf("public WEB-031 document content type = %q (%v)", response.Header.Get("Content-Type"), parseErr)
	}
	placement := plan.Page.Placements[0].Context
	item := placement.Content[web031ContentInput].([]any)[0].(map[string]any)
	primaryContent := item["image"].(string)
	argument := placement.Arguments["hero"].(map[string]any)["image"].(string)
	variants := placement.Media[primaryContent]
	if !strings.Contains(string(body), "data-argument-image=\""+argument+"\"") ||
		!strings.Contains(string(body), "data-content-image=\""+primaryContent+"\"") ||
		!strings.Contains(string(body), "data-card-image=\""+variants["card"]+"\"") ||
		!strings.Contains(string(body), "data-detail-image=\""+variants["detail"]+"\"") ||
		!strings.Contains(string(body), "data-logo=\""+placement.SystemAssets.LogoURL+"\"") || !strings.Contains(string(body), item["title"].(string)) {
		t.Fatalf("public WEB-031 document omitted pinned feature context: %s", body)
	}
	for _, forbidden := range []string{sourceOne, sourceTwo, logoID, fontID} {
		if strings.Contains(string(body), forbidden) {
			t.Fatalf("public WEB-031 document exposes Core file ID %s: %s", forbidden, body)
		}
	}

	assetPaths := make([]string, 0, len(routeManifest.Assets))
	for assetPath := range routeManifest.Assets {
		assetPaths = append(assetPaths, assetPath)
	}
	for assetPath, entry := range routeManifest.Assets {
		if strings.Contains(assetPath, sourceOne) || strings.Contains(assetPath, sourceTwo) || strings.Contains(assetPath, logoID) || strings.Contains(assetPath, fontID) {
			t.Fatalf("WEB-031 artifact asset path exposes Core ID: %q", assetPath)
		}
		assetResponse, assetBody := web031GET(t, client, origin+strings.TrimSuffix(routePath, "/")+"/"+assetPath)
		mediaType, _, typeErr := mime.ParseMediaType(assetResponse.Header.Get("Content-Type"))
		checksum := prerendercontract.HexDigest(assetBody)
		if assetResponse.StatusCode != http.StatusOK || typeErr != nil || mediaType != entry.ContentType ||
			checksum != entry.SHA256 || int64(len(assetBody)) != entry.Size {
			t.Fatalf("Router asset %s metadata/body mismatch: status=%d type=%q size=%d digest=%s want=%+v",
				assetPath, assetResponse.StatusCode, assetResponse.Header.Get("Content-Type"), len(assetBody), checksum, entry)
		}
		if strings.HasPrefix(assetPath, "theme.") {
			fontPath := ""
			for _, inputAsset := range plan.Assets {
				if inputAsset.MediaType == "font/woff2" {
					fontPath = inputAsset.Path
				}
			}
			if !strings.Contains(string(assetBody), "--feature-"+web031FeatureKey+"-accent:var(--base-"+web031BaseTokenID+")") ||
				fontPath == "" || !strings.Contains(string(assetBody), routePath+"/"+fontPath) {
				t.Fatalf("compiled v2 CSS lost base-token link or route-scoped WOFF2 URL: %s", assetBody)
			}
		}
	}
	if len(assetPaths) != len(prerenderManifest.Artifacts)-1 {
		t.Fatalf("Router artifact asset count %d does not match prerender artifacts %d", len(assetPaths), len(prerenderManifest.Artifacts)-1)
	}
	logoFile, err := files.StatFile(ctx, session, logoID)
	if err != nil {
		t.Fatalf("stat WEB-031 logo: %v", err)
	}
	fontFile, err := files.StatFile(ctx, session, fontID)
	if err != nil {
		t.Fatalf("stat WEB-031 WOFF2: %v", err)
	}
	var hasLogo, hasCard, hasDetail bool
	for assetPath := range routeManifest.Assets {
		hasLogo = hasLogo || assetPath == "assets/"+strings.ToLower(logoFile.SHA256)+".png"
		hasCard = hasCard || strings.HasPrefix(assetPath, "media/") && strings.HasSuffix(assetPath, "/card.webp")
		hasDetail = hasDetail || strings.HasPrefix(assetPath, "media/") && strings.HasSuffix(assetPath, "/detail.webp")
	}
	expectedFontPath := "design/" + strings.ToLower(fontFile.SHA256) + ".woff2"
	hasFont := routeManifest.Assets[expectedFontPath].ContentType == "font/woff2"
	if !hasLogo || !hasFont || !hasCard || !hasDetail {
		t.Fatalf("Router artifact omitted a verified theme/media asset: logo=%t font=%t card=%t detail=%t assets=%v",
			hasLogo, hasFont, hasCard, hasDetail, assetPaths)
	}
	for _, asset := range plan.Assets {
		if _, ok := routeManifest.Assets[asset.Path]; !ok {
			t.Fatalf("Router manifest omitted pinned Website input asset %q", asset.Path)
		}
	}
	if _, exists := routeManifest.Assets["manifest.json"]; exists {
		t.Fatal("Router manifest exposed itself as a public artifact asset")
	}
	for _, candidate := range []string{sourceOne, sourceTwo, logoID, fontID} {
		missing, _ := web031GET(t, client, origin+strings.TrimSuffix(routePath, "/")+"/"+candidate)
		if missing.StatusCode != http.StatusNotFound {
			t.Fatalf("Core ID URL %s was publicly served with status %d", candidate, missing.StatusCode)
		}
	}
	other, _ := web031GET(t, client, origin+"/unconfigured-web031-route")
	if other.StatusCode != http.StatusNotFound {
		t.Fatalf("unconfigured WEB-031 route status = %d, want 404", other.StatusCode)
	}
}

func web031GET(t *testing.T, client *http.Client, url string) (*http.Response, []byte) {
	t.Helper()
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("construct WEB-031 public request: %v", err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("request WEB-031 public URL %s: %v", url, err)
	}
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	_ = response.Body.Close()
	if readErr != nil {
		t.Fatalf("read WEB-031 public URL %s: %v", url, readErr)
	}
	return response, body
}

func errorsIsRecordNotFound(err error) bool { return errors.Is(err, contracts.ErrRecordNotFound) }
