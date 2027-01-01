//go:build website_acceptance
// +build website_acceptance

package application_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	"github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

func TestWebsiteScenarioPageRootCreation(t *testing.T) {
	t.Run("WEB-002", func(t *testing.T) {
		store, service, ctx := newWebsiteScenarioService(t)
		initialRecords := len(store.records)
		first := createScenarioPage(t, service, ctx, "Home", "scenario-page-root-home-001")
		second := createScenarioPage(t, service, ctx, "About", "scenario-page-root-about-001")

		if !scenarioUUID(first.ID) || !scenarioUUID(first.LatestSnapshotID) || first.ID == second.ID || first.LatestSnapshotID == second.LatestSnapshotID {
			t.Fatalf("page/root identities must be distinct server-generated UUIDs: first=%#v second=%#v", first, second)
		}
		for _, page := range []websiteapi.Page{first, second} {
			items, err := service.ListSnapshots(ctx, page.ID, "", 10)
			if err != nil {
				t.Fatalf("list roots for %s: %v", page.ID, err)
			}
			if len(items.Items) != 1 || items.Items[0].ID != page.LatestSnapshotID || items.Items[0].State != "ready" || items.Items[0].ParentID != "" || items.Items[0].Sequence != 1 {
				t.Fatalf("page %s must have one ready root: %#v", page.ID, items.Items)
			}
		}
		requestType := reflect.TypeOf(websiteapi.CreatePageRequest{})
		for _, field := range []string{"ID", "PageID", "SnapshotID", "RootSnapshotID"} {
			if _, exists := requestType.FieldByName(field); exists {
				t.Fatalf("CreatePageRequest must not let callers select %s", field)
			}
		}
		if len(store.records) != initialRecords+8 {
			t.Fatalf("two page creations must persist exactly page/root/tree/receipt records: %d", len(store.records))
		}
	})

	t.Run("WEB-003", func(t *testing.T) {
		store, service, ctx := newWebsiteScenarioService(t)
		first := createScenarioPage(t, service, ctx, "Home", "scenario-page-tree-home-001")
		second := createScenarioPage(t, service, ctx, "About", "scenario-page-tree-about-001")
		root, err := service.GetSnapshot(ctx, first.LatestSnapshotID)
		if err != nil {
			t.Fatal(err)
		}

		childRequest := scenarioSnapshotRequest(t, first.ID, root.ID, root.Revision, "Home child", "scenario-child-tree-home-001", scenarioPagePayload(t, first.ID, "Home child", nil))
		child, err := service.CreateSnapshot(ctx, childRequest)
		if err != nil {
			t.Fatal(err)
		}
		if child.PageID != first.ID || child.ParentID != root.ID || child.State != "provisioning" {
			t.Fatalf("child must stay in the exact page tree: %#v", child)
		}

		before := len(store.records)
		crossPage := childRequest
		crossPage.PageID = second.ID
		crossPage.IdempotencyKey = "scenario-child-cross-page-001"
		if _, err := service.CreateSnapshot(ctx, crossPage); err == nil {
			t.Fatal("cross-page parent was accepted")
		}
		directRoot := childRequest
		directRoot.ParentID = ""
		directRoot.IdempotencyKey = "scenario-child-direct-root-001"
		if _, err := service.CreateSnapshot(ctx, directRoot); !errors.Is(err, websiteapi.ErrInvalid) {
			t.Fatalf("direct root = %v, want invalid", err)
		}
		if len(store.records) != before {
			t.Fatalf("rejected parent/root requests changed Website records: before=%d after=%d", before, len(store.records))
		}
	})
}

func TestWebsiteScenarioSnapshotCAS(t *testing.T) {
	t.Run("WEB-004", func(t *testing.T) {
		store, service, ctx := newWebsiteScenarioService(t)
		page := createScenarioPage(t, service, ctx, "Home", "scenario-snapshot-cas-page-001")
		parent, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
		if err != nil {
			t.Fatal(err)
		}
		parentConfig := append([]byte(nil), parent.Payload.Config...)
		request := scenarioSnapshotRequest(t, page.ID, parent.ID, parent.Revision, "Changed structure", "scenario-snapshot-cas-current-001", scenarioPagePayload(t, page.ID, "Changed structure", []any{map[string]any{"id": "hero-1", "build": map[string]any{"featureKey": "hero", "version": "1.2.0"}}}))
		if _, err := service.CreateSnapshot(ctx, request); err != nil {
			t.Fatalf("current structural save: %v", err)
		}

		before := len(store.records)
		stale := request
		stale.IdempotencyKey = "scenario-snapshot-cas-stale-001"
		if _, err := service.CreateSnapshot(ctx, stale); !errors.Is(err, websiteapi.ErrConflict) {
			t.Fatalf("stale structural save = %v, want conflict", err)
		}
		if len(store.records) != before {
			t.Fatalf("stale structural save wrote records: before=%d after=%d", before, len(store.records))
		}
		storedParent, err := service.GetSnapshot(ctx, parent.ID)
		if err != nil {
			t.Fatal(err)
		}
		if storedParent.Revision != parent.Revision || !bytes.Equal(storedParent.Payload.Config, parentConfig) || storedParent.ParentID != "" {
			t.Fatalf("stale structural save changed immutable parent: %#v", storedParent)
		}
		var config map[string]json.RawMessage
		if err := json.Unmarshal(storedParent.Payload.Config, &config); err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"route", "url", "dataModel", "records"} {
			if _, exists := config[forbidden]; exists {
				t.Fatalf("snapshot payload must not carry %q after structural save", forbidden)
			}
		}
	})
}

func TestWebsiteScenarioSiteEditorBindings(t *testing.T) {
	t.Run("WEB-006", func(t *testing.T) {
		store, service, ctx := newWebsiteScenarioService(t)
		page := createScenarioPage(t, service, ctx, "Catalog", "scenario-bindings-page-001")
		parent, err := service.GetSnapshot(ctx, page.LatestSnapshotID)
		if err != nil {
			t.Fatal(err)
		}
		const entityID = "11111111-1111-4111-8111-111111111111"
		const fieldID = "22222222-2222-4222-8222-222222222222"
		model := json.RawMessage(`{"formatVersion":1,"entities":[{"id":"11111111-1111-4111-8111-111111111111","key":"product","name":"Product","cardinality":"many","fields":[{"id":"22222222-2222-4222-8222-222222222222","key":"title","name":"Title","type":"text"}]}]}`)
		if _, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{ExpectedRevision: 0, DataModel: model}); err != nil {
			t.Fatalf("save direct-binding model: %v", err)
		}
		validPayload := scenarioPagePayload(t, page.ID, "Catalog", []any{map[string]any{
			"id": "catalog-1", "build": map[string]any{"featureKey": "catalog", "version": "1.2.0"},
			"arguments":    map[string]any{"label": "Products"},
			"dataBindings": []any{map[string]any{"inputKey": "items", "entityId": entityID, "fields": []any{map[string]any{"inputPath": "/title", "fieldId": fieldID}}}},
		}})
		valid := scenarioSnapshotRequest(t, page.ID, parent.ID, parent.Revision, "Catalog", "scenario-bindings-valid-001", validPayload)
		if _, err := service.CreateSnapshot(ctx, valid); err != nil {
			t.Fatalf("valid direct data binding: %v", err)
		}

		invalidPage := createScenarioPage(t, service, ctx, "Invalid catalog", "scenario-bindings-invalid-page-001")
		invalidParent, err := service.GetSnapshot(ctx, invalidPage.LatestSnapshotID)
		if err != nil {
			t.Fatal(err)
		}
		invalidPayload := scenarioPagePayload(t, invalidPage.ID, "Invalid catalog", []any{map[string]any{
			"id": "catalog-2", "build": map[string]any{"featureKey": "catalog", "version": "1.2.0"},
			"dataBindings": []any{map[string]any{
				"inputKey": "items", "entityId": entityID, "fields": []any{map[string]any{"inputPath": "/title", "fieldId": fieldID}},
				"relationIds": []string{"retired-relation"},
			}},
		}})
		before := len(store.records)
		invalid := scenarioSnapshotRequest(t, invalidPage.ID, invalidParent.ID, invalidParent.Revision, "Invalid catalog", "scenario-bindings-invalid-001", invalidPayload)
		if _, err := service.CreateSnapshot(ctx, invalid); !errors.Is(err, websiteapi.ErrInvalid) {
			t.Fatalf("relation traversal binding = %v, want invalid", err)
		}
		if len(store.records) != before {
			t.Fatalf("invalid data binding created partial Website records: before=%d after=%d", before, len(store.records))
		}
	})
}

func TestWebsiteScenarioPageDeletion(t *testing.T) {
	t.Run("WEB-022", func(t *testing.T) {
		// The executable durable-flow check lives in the disposable main
		// acceptance suite; this contract guard keeps the Website facade
		// honest: no retirement state or operation may disappear silently.
		apiType := reflect.TypeOf((*websiteapi.API)(nil)).Elem()
		if _, exists := apiType.MethodByName("RetirePage"); !exists {
			t.Fatal("Website API must expose the typed RetirePage operation")
		}
		pageType := reflect.TypeOf(websiteapi.Page{})
		for _, field := range []string{"Revision", "LifecycleState", "RetirementJobID"} {
			if _, exists := pageType.FieldByName(field); !exists {
				t.Fatalf("Website Page must expose %s for durable retirement", field)
			}
		}
	})
}

func TestWebsiteScenarioLocaleProjection(t *testing.T) {
	t.Run("WEB-005", func(t *testing.T) {
		t.Skip("gap: Website projection has no locale/catalog-revision input or authoritative locale Content fixture")
	})
}

func TestWebsiteScenarioDataModelCardinality(t *testing.T) {
	t.Run("WEB-007", func(t *testing.T) {
		t.Skip("gap: singleton draft/publication lifecycle belongs to the unavailable Content authority fixture")
	})
}

func TestWebsiteScenarioTemplateMaterialization(t *testing.T) {
	t.Run("WEB-008", func(t *testing.T) {
		_, service, ctx := newWebsiteScenarioService(t)
		base, child, pinned := createScenarioInheritedPage(t, service, ctx, "Landing")
		if !base.TemplateEnabled || child.TemplateEnabled || child.ID == base.ID ||
			pinned.Inheritance == nil || pinned.Inheritance.Parent.PageID != base.ID ||
			pinned.Inheritance.Parent.SnapshotID != base.LatestSnapshotID {
			t.Fatalf("invalid inherited page: base=%+v child=%+v config=%+v", base, child, pinned)
		}
		pinned.Page.ID = ""
		pinned.Page.Name = "Stale child"
		pinned.Inheritance.Parent.Revision++
		if _, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Stale child", FeatureConfig: &pinned,
			IdempotencyKey: "scenario-stale-parent-001"}); !errors.Is(err, websiteapi.ErrConflict) {
			t.Fatalf("stale parent = %v, want conflict", err)
		}
	})
}

// createScenarioInheritedPage pins a template page's exact ready snapshot.
func createScenarioInheritedPage(t *testing.T, service interface {
	CreatePage(context.Context, websiteapi.CreatePageRequest) (websiteapi.Page, error)
	GetSnapshot(context.Context, string) (websiteapi.Snapshot, error)
}, ctx context.Context, name string) (websiteapi.Page, websiteapi.Page, wire.PageConfig) {
	t.Helper()
	request := treePageRequest(name+" base", "scenario-base-"+name+"-001")
	request.TemplateEnabled = true
	base, err := service.CreatePage(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.GetSnapshot(ctx, base.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	var config wire.PageConfig
	if err := json.Unmarshal(snapshot.Payload.Config, &config); err != nil {
		t.Fatal(err)
	}
	config.Page.ID, config.Page.Name = "", name
	config.Inheritance = &wire.Inheritance{
		Parent: wire.ParentPin{PageID: base.ID, SnapshotID: snapshot.ID, Revision: snapshot.Revision},
		Edits:  wire.Edits{Inserts: []wire.Insert{}, Overrides: []wire.Override{}},
	}
	child, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: name, FeatureConfig: &config,
		IdempotencyKey: "scenario-child-" + name + "-001"})
	if err != nil {
		t.Fatal(err)
	}
	childSnapshot, err := service.GetSnapshot(ctx, child.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(childSnapshot.Payload.Config, &config); err != nil {
		t.Fatal(err)
	}
	return base, child, config
}

func TestFeaturePageCopiesIndependentCustomFields(t *testing.T) {
	t.Run("WEB-044", func(t *testing.T) {
		_, service, ctx := newWebsiteScenarioService(t)
		request := treePageRequest("Typed base", "scenario-typed-base-001")
		request.TemplateEnabled = true
		base, err := service.CreatePage(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		root, err := service.GetSnapshot(ctx, base.LatestSnapshotID)
		if err != nil {
			t.Fatal(err)
		}
		payload := *root.Payload
		theme := designtokens.EmptyTheme()
		theme.Groups = []designtokens.Group{{ID: "11111111-1111-4111-8111-111111111111", Name: "Layout"}}
		size := 12.0
		theme.BaseTokens = []designtokens.BaseToken{{ID: "22222222-2222-4222-8222-222222222222",
			GroupID: theme.Groups[0].ID, Name: "Spacing", Kind: "number", Value: designtokens.Value{Number: &size}}}
		payload.DesignSystem = &theme
		payload.Metadata, err = json.Marshal(map[string]any{
			"formatVersion": 1, "siteName": "Typed base",
			"pages": map[string]any{base.ID: map[string]any{"siteName": "Base SEO",
				"customFields": map[string]any{
					"schema": []any{map[string]any{"key": "enabled", "label": "Enabled", "type": "boolean"},
						map[string]any{"key": "count", "label": "Count", "type": "number"}},
					"values": map[string]any{"enabled": false, "count": 0},
				}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		saved, err := service.CreateSnapshot(ctx, websiteapi.CreateSnapshotRequest{PageID: base.ID,
			ParentID: root.ID, ExpectedRevision: root.Revision, Name: "Typed base",
			IdempotencyKey: "scenario-typed-save-001", Payload: payload})
		if err != nil {
			t.Fatal(err)
		}
		ready, err := service.MarkSnapshotReady(ctx, saved.ID, saved.Revision)
		if err != nil {
			t.Fatal(err)
		}
		var config wire.PageConfig
		if err := json.Unmarshal(ready.Payload.Config, &config); err != nil {
			t.Fatal(err)
		}
		config.Page.ID, config.Page.Name = "", "Typed child"
		config.Inheritance = &wire.Inheritance{Parent: wire.ParentPin{PageID: base.ID, SnapshotID: ready.ID, Revision: ready.Revision},
			Edits: wire.Edits{Inserts: []wire.Insert{}, Overrides: []wire.Override{}}}
		child, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Typed child", FeatureConfig: &config, IdempotencyKey: "scenario-typed-child-001"})
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := service.GetSnapshot(ctx, child.LatestSnapshotID)
		if err != nil {
			t.Fatal(err)
		}
		var metadata struct {
			Pages map[string]struct {
				SiteName     string `json:"siteName"`
				CustomFields struct {
					Schema []websiteapi.PageCustomField `json:"schema"`
					Values map[string]any               `json:"values"`
				} `json:"customFields"`
			} `json:"pages"`
		}
		if err := json.Unmarshal(snapshot.Payload.Metadata, &metadata); err != nil {
			t.Fatal(err)
		}
		fields := metadata.Pages[child.ID]
		if child.ID == base.ID || len(fields.CustomFields.Schema) != 2 || fields.CustomFields.Values["enabled"] != false ||
			fields.CustomFields.Values["count"] != float64(0) || fields.SiteName != "" ||
			snapshot.Payload.DesignSystem == nil || !reflect.DeepEqual(*snapshot.Payload.DesignSystem, theme) {
			t.Fatalf("independent typed fields and SEO: %+v", metadata)
		}
		// Editing the source creates a new revision and cannot change the child.
		changed := *ready.Payload
		newTheme := designtokens.EmptyTheme()
		changed.DesignSystem = &newTheme
		changed.Metadata = json.RawMessage(`{"formatVersion":1,"siteName":"Changed"}`)
		next, err := service.CreateSnapshot(ctx, websiteapi.CreateSnapshotRequest{PageID: base.ID,
			ParentID: ready.ID, ExpectedRevision: ready.Revision, Name: "Changed",
			IdempotencyKey: "scenario-typed-change-001", Payload: changed})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.MarkSnapshotReady(ctx, next.ID, next.Revision); err != nil {
			t.Fatal(err)
		}
		unchanged, err := service.GetSnapshot(ctx, snapshot.ID)
		if err != nil || !bytes.Equal(unchanged.Payload.Metadata, snapshot.Payload.Metadata) ||
			!reflect.DeepEqual(unchanged.Payload.DesignSystem, snapshot.Payload.DesignSystem) {
			t.Fatalf("source edit changed child: %+v, %v", unchanged, err)
		}
	})
}

func TestWebsiteScenarioFeatureImportPreflight(t *testing.T) {
	t.Run("WEB-011", func(t *testing.T) {
		limits := runtime.DefaultArchiveLimits()
		for _, test := range []struct {
			name string
			data []byte
		}{
			{name: "malformed", data: []byte("not a zip")},
			{name: "windows traversal", data: scenarioArchive(t, []scenarioArchiveEntry{{name: "manifest.json", data: scenarioManifest(t, "static-lifecycle")}, {name: "assets\\escape.js", data: []byte("export {}")}})},
			{name: "symlink", data: scenarioArchive(t, []scenarioArchiveEntry{{name: "manifest.json", data: scenarioManifest(t, "static-lifecycle")}, {name: "link.js", data: []byte("index.js"), mode: os.ModeSymlink | 0o777}})},
			{name: "retired ABI", data: scenarioArchive(t, []scenarioArchiveEntry{{name: "manifest.json", data: scenarioManifest(t, "static-lifecycle-v2")}, {name: "index.js", data: []byte("export {}")}})},
		} {
			t.Run(test.name, func(t *testing.T) {
				files, manifest, err := runtime.PreflightArchive(test.data, limits)
				if err == nil {
					t.Fatal("unsafe archive was accepted")
				}
				if files != nil || !reflect.DeepEqual(manifest, runtime.Manifest{}) {
					t.Fatalf("rejected archive exposed partial output: files=%#v manifest=%#v", files, manifest)
				}
			})
		}
		valid := scenarioArchive(t, []scenarioArchiveEntry{{name: "manifest.json", data: scenarioManifest(t, "static-lifecycle")}, {name: "index.js", data: []byte("export {}")}})
		files, manifest, err := runtime.PreflightArchive(valid, limits)
		if err != nil || len(files) != 2 || manifest.Runtime.ABI != runtime.ABI {
			t.Fatalf("valid preflight = files=%#v manifest=%#v err=%v", files, manifest, err)
		}
	})
}

func TestWebsiteScenarioArtifactValidation(t *testing.T) {
	t.Run("WEB-014", func(t *testing.T) {
		valid := scenarioArtifact(t, map[string]any{
			"format":   "static-page-artifact/v1",
			"document": map[string]any{"file_id": "11111111-1111-4111-8111-111111111111", "content_type": "text/html; charset=utf-8", "sha256": strings.Repeat("a", 64), "size": 32},
			"assets":   map[string]any{"assets/app.js": map[string]any{"file_id": "22222222-2222-4222-8222-222222222222", "content_type": "text/javascript; charset=utf-8", "sha256": strings.Repeat("b", 64), "size": 16, "cache_class": "immutable"}},
		})
		first, err := runtime.ValidateArtifact(valid, 4, 1024)
		if err != nil {
			t.Fatalf("valid artifact: %v", err)
		}
		second, err := runtime.ValidateArtifact(valid, 4, 1024)
		if err != nil || !reflect.DeepEqual(first, second) {
			t.Fatalf("artifact validation must be deterministic: first=%#v second=%#v err=%v", first, second, err)
		}
		if err := runtime.VerifyArtifactFiles(first, map[string]runtime.CoreFileMetadata{
			first.Document.FileID:                {ContentType: first.Document.ContentType, SHA256: first.Document.SHA256, Size: first.Document.Size},
			first.Assets["assets/app.js"].FileID: {ContentType: first.Assets["assets/app.js"].ContentType, SHA256: first.Assets["assets/app.js"].SHA256, Size: first.Assets["assets/app.js"].Size},
		}); err != nil {
			t.Fatalf("trusted Core metadata: %v", err)
		}
		for _, payload := range [][]byte{
			scenarioArtifact(t, map[string]any{"format": "static-page-artifact/v1", "route": "/visitor-selected", "document": map[string]any{"file_id": "11111111-1111-4111-8111-111111111111", "content_type": "text/html", "sha256": strings.Repeat("a", 64), "size": 32}, "assets": map[string]any{}}),
			scenarioArtifact(t, map[string]any{"format": "static-page-artifact/v1", "document": map[string]any{"file_id": "11111111-1111-4111-8111-111111111111", "content_type": "text/plain", "sha256": strings.Repeat("a", 64), "size": 32}, "assets": map[string]any{}}),
			scenarioArtifact(t, map[string]any{"format": "static-page-artifact/v1", "document": map[string]any{"file_id": "11111111-1111-4111-8111-111111111111", "content_type": "text/html", "sha256": strings.Repeat("a", 64), "size": 32}, "assets": map[string]any{"../escape.js": map[string]any{"file_id": "22222222-2222-4222-8222-222222222222", "content_type": "text/javascript", "sha256": strings.Repeat("b", 64), "size": 16}}}),
		} {
			if _, err := runtime.ValidateArtifact(payload, 4, 1024); err == nil {
				t.Fatalf("invalid artifact was accepted: %s", payload)
			}
		}
	})
}

func newWebsiteScenarioService(t *testing.T) (*memoryStore, interface {
	CreatePage(context.Context, websiteapi.CreatePageRequest) (websiteapi.Page, error)
	CreateSnapshot(context.Context, websiteapi.CreateSnapshotRequest) (websiteapi.Snapshot, error)
	GetSnapshot(context.Context, string) (websiteapi.Snapshot, error)
	MarkSnapshotReady(context.Context, string, int64) (websiteapi.Snapshot, error)
	ListSnapshots(context.Context, string, string, int) (websiteapi.SnapshotPage, error)
	SaveContentModel(context.Context, websiteapi.SaveContentModelRequest) (websiteapi.ContentModel, error)
	CreatePageTemplate(context.Context, websiteapi.CreatePageTemplateRequest) (websiteapi.PageTemplate, error)
	UpdatePageTemplate(context.Context, websiteapi.UpdatePageTemplateRequest) (websiteapi.PageTemplate, error)
	GetPageTemplate(context.Context, string) (websiteapi.PageTemplate, error)
}, context.Context) {
	t.Helper()
	store := newMemoryStore()
	seedScenarioDocument(t, store)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	return store, service, ctx
}

func createScenarioPage(t *testing.T, service interface {
	CreatePage(context.Context, websiteapi.CreatePageRequest) (websiteapi.Page, error)
}, ctx context.Context, name, idempotencyKey string) websiteapi.Page {
	t.Helper()
	page, err := service.CreatePage(ctx, treePageRequest(name, idempotencyKey))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return page
}

func createScenarioPageFromTemplate(t *testing.T, service interface {
	CreatePage(context.Context, websiteapi.CreatePageRequest) (websiteapi.Page, error)
}, ctx context.Context, name, templateID string, templateRevision int64, idempotencyKey string) websiteapi.Page {
	t.Helper()
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: name, TemplateID: templateID, TemplateRevision: templateRevision, IdempotencyKey: idempotencyKey})
	if err != nil {
		t.Fatalf("create template page: %v", err)
	}
	return page
}

func scenarioSnapshotRequest(t *testing.T, pageID, parentID string, revision int64, name, idempotencyKey string, payload websiteapi.SnapshotPayload) websiteapi.CreateSnapshotRequest {
	t.Helper()
	return websiteapi.CreateSnapshotRequest{PageID: pageID, ParentID: parentID, ExpectedRevision: revision, Name: name, IdempotencyKey: idempotencyKey, Payload: payload}
}

// The document fixture declares a typed collection for binding acceptance.
func seedScenarioDocument(t *testing.T, store *memoryStore) {
	t.Helper()
	seedTreeDocumentRecord(t, store)
	key := websiterepo.FeatureVersionKey("document", "1.0.0")
	record := store.records[key]
	var value map[string]json.RawMessage
	if err := json.Unmarshal(record.Payload, &value); err != nil {
		t.Fatal(err)
	}
	var manifest []byte
	if err := json.Unmarshal(value["manifest"], &manifest); err != nil {
		t.Fatal(err)
	}
	manifest = []byte(strings.Replace(string(manifest), `"dataInputs":[]`,
		`"dataInputs":[{"key":"items","kind":"collection","fields":[{"path":"/title","type":"text"}]}]`, 1))
	var err error
	value["manifest"], err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	record.Payload, err = json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	store.records[key] = record
}

func scenarioPagePayload(t *testing.T, pageID, name string, placements []any) websiteapi.SnapshotPayload {
	t.Helper()
	config := *treePageRequest(name, "scenario-payload-001").FeatureConfig
	config.Page.ID = pageID
	config.DependencyLock = []wire.LibraryPin{}
	if len(placements) > 0 {
		if placement, ok := placements[0].(map[string]any); ok {
			if bindings, ok := placement["dataBindings"].([]any); ok {
				values := map[string]any{}
				for _, item := range bindings {
					binding, ok := item.(map[string]any)
					if !ok {
						t.Fatal("invalid binding fixture")
					}
					key, _ := binding["inputKey"].(string)
					values[key] = binding
				}
				raw, err := json.Marshal(values)
				if err != nil {
					t.Fatal(err)
				}
				config.Tree.Placements[0].Bindings = raw
			}
		}
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	return websiteapi.SnapshotPayload{Config: raw, Metadata: json.RawMessage(`{}`)}
}

func scenarioUUID(value string) bool {
	if len(value) != 36 || value[14] != '4' || value[19] != '8' && value[19] != '9' && value[19] != 'a' && value[19] != 'b' {
		return false
	}
	for index, character := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if character != '-' {
				return false
			}
			continue
		}
		if !(character >= '0' && character <= '9' || character >= 'a' && character <= 'f') {
			return false
		}
	}
	return true
}

type scenarioArchiveEntry struct {
	name string
	data []byte
	mode os.FileMode
}

func scenarioArchive(t *testing.T, entries []scenarioArchiveEntry) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		handle, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := handle.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func scenarioManifest(t *testing.T, abi string) []byte {
	t.Helper()
	manifest, err := json.Marshal(map[string]any{
		"formatVersion": 3,
		"key":           "hero",
		"name":          "Hero",
		"version":       "1.0.0",
		"engineApi":     "website-runtime-api/v2", "composition": map[string]any{"ui": true, "document": false, "modes": []string{"prerender", "client"}, "slots": []any{}, "exports": []string{}},
		"arguments":  map[string]any{},
		"dataInputs": []any{},
		"runtime": map[string]any{
			"abi": abi, "entry": "index.js", "styles": []string{}, "sharedStyles": []string{}, "origins": []string{"https://api.example.test"}, "sdk": []string{},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func scenarioArtifact(t *testing.T, payload map[string]any) []byte {
	t.Helper()
	withoutDigest, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(withoutDigest)
	payload["digest"] = "sha256:" + hex.EncodeToString(digest[:])
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
