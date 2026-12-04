package contentapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	engine "github.com/Zubrium/cdn/pkg/contracts"
)

const (
	contentTestPageID     = "11111111-1111-4111-8111-111111111111"
	contentTestSnapshotID = "22222222-2222-4222-8222-222222222222"
	contentTestRecordID   = "33333333-3333-4333-8333-333333333333"
	contentTestPlacement  = "44444444-4444-4444-8444-444444444444"
)

type contentHandlerAPI struct {
	engine.AdminContentAPI
	workspace engine.AdminContentWorkspace
	saved     engine.AdminContentSavePageSelectionsRequest
	published []engine.AdminContentPublishWorkspaceRequest
	receipts  map[string]engine.AdminContentWorkspace
}

func (api *contentHandlerAPI) Authenticate(ctx context.Context, _ string) (context.Context, error) {
	return ctx, nil
}

func (api *contentHandlerAPI) GetWorkspace(context.Context, engine.AdminContentProjections) (engine.AdminContentWorkspace, error) {
	return api.workspace, nil
}

func (api *contentHandlerAPI) SavePageSelections(_ context.Context, _ engine.AdminContentProjections, request engine.AdminContentSavePageSelectionsRequest) (engine.AdminContentWorkspace, error) {
	api.saved = request
	api.workspace.Revision++
	api.workspace.SelectionRevision++
	api.workspace.Selections = request.Selections
	return api.workspace, nil
}

func (api *contentHandlerAPI) PublishWorkspace(_ context.Context, _ engine.AdminContentProjections, request engine.AdminContentPublishWorkspaceRequest) (engine.AdminContentWorkspace, error) {
	api.published = append(api.published, request)
	if result, exists := api.receipts[request.IdempotencyKey]; exists {
		return result, nil
	}
	if api.receipts == nil {
		api.receipts = make(map[string]engine.AdminContentWorkspace)
	}
	api.workspace.PublishedRevision++
	api.receipts[request.IdempotencyKey] = api.workspace
	return api.workspace, nil
}

type contentHandlerSchemas struct {
	projections engine.AdminContentProjections
}

func (schemas contentHandlerSchemas) GetContentProjections(_ context.Context, pageSnapshotID string) (engine.AdminContentProjections, error) {
	projections := schemas.projections
	if pageSnapshotID == "" {
		projections.Page = engine.AdminContentPagePlacementProjection{}
	}
	return projections, nil
}

func (schemas contentHandlerSchemas) GetContentProjectionsForPage(_ context.Context, pageID, locale string) (engine.AdminContentProjections, error) {
	projections := schemas.projections
	projections.Locale = locale
	projections.Page.PageID = pageID
	projections.Page.PageSnapshotID = contentTestSnapshotID
	projections.Page.Revision = 3
	projections.Page.State = "ready"
	projections.Page.Placements = []engine.AdminContentPlacement{{ID: contentTestPlacement, PageID: pageID, PageName: "Home", FeatureKey: "hero", FeatureName: "Hero", Version: "1.0.0", Inputs: []engine.AdminContentPlacementInput{}}}
	projections.Page.Digest, _ = projections.Page.ComputeDigest()
	return projections, nil
}

func newContentHandlerFixture(t *testing.T) (*Handler, *contentHandlerAPI) {
	t.Helper()
	model := engine.AdminContentModelProjection{Version: 1, ModelRevision: 1, DataModel: json.RawMessage(`{"formatVersion":1,"entities":[]}`)}
	model.Digest, _ = model.ComputeDigest()
	page := engine.AdminContentPagePlacementProjection{Version: 1, PageSnapshotID: contentTestSnapshotID, PageID: contentTestPageID, Revision: 3, State: "ready", Placements: []engine.AdminContentPlacement{}}
	page.Digest, _ = page.ComputeDigest()
	projections := engine.AdminContentProjections{ContentModel: model, Page: page, Locale: "ru"}
	api := &contentHandlerAPI{workspace: engine.AdminContentWorkspace{
		SnapshotID: contentTestSnapshotID, PageSnapshotID: contentTestSnapshotID, Locale: "ru",
		LocaleCatalogRevision: 1, ModelRevision: 1, ModelDigest: model.Digest, PageRevision: 3, PageDigest: page.Digest,
		DataModel: model.DataModel, Revision: 7, SelectionRevision: 2, PublishedRevision: 4,
		Records:    []engine.PublishedContentRecord{{ID: contentTestRecordID, TranslationID: "55555555-5555-4555-8555-555555555555", Locale: "ru", EntityID: "66666666-6666-4666-8666-666666666666", SortOrder: 0, Values: map[string]any{"title": "Product"}}},
		Selections: []engine.PublishedContentSelection{{PageID: contentTestPageID, PlacementID: "77777777-7777-4777-8777-777777777777", InputKey: "old", Mode: "ids", RecordIDs: []string{contentTestRecordID}}},
		Placements: []engine.AdminContentPlacement{},
	}}
	handler, err := NewHandler(api, contentHandlerSchemas{projections: projections}, Config{MaxJSONBytes: 1 << 20, MaxPageSize: 100, DefaultPageSize: 25, AllowedOrigins: []string{"https://admin.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	return handler, api
}

func TestPageSelectionsAreReadByStablePageIDAndReportOrphans(t *testing.T) {
	handler, _ := newContentHandlerFixture(t)
	request := httptest.NewRequest(http.MethodGet, apiPrefix+"/pages/"+contentTestPageID+"/selections?locale=ru", nil)
	request.Header.Set("Authorization", "Bearer credential")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	var result engine.AdminContentPageSelections
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.PageID != contentTestPageID || result.PageSnapshotID != contentTestSnapshotID || result.Revision != 7 || result.SelectionRevision != 2 || len(result.OrphanedSelections) != 1 {
		t.Fatalf("page selections response = %+v", result)
	}
}

func TestPageSelectionSaveUsesLocaleAndPageCASAndTrustedSnapshotScope(t *testing.T) {
	handler, api := newContentHandlerFixture(t)
	body := `{"expected_revision":7,"expected_selection_revision":2,"selections":[{"placement_id":"` + contentTestPlacement + `","input_key":"items","mode":"ids","record_ids":["` + contentTestRecordID + `"]}]}`
	request := httptest.NewRequest(http.MethodPut, apiPrefix+"/pages/"+contentTestPageID+"/selections?locale=ru", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer credential")
	request.Header.Set("Idempotency-Key", "content-page-selection-0001")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	if api.saved.SnapshotID != contentTestSnapshotID || api.saved.ExpectedRevision != 7 || api.saved.ExpectedSelectionRevision != 2 || len(api.saved.Selections) != 1 || api.saved.Selections[0].PageID != contentTestPageID {
		t.Fatalf("selection save request = %+v", api.saved)
	}
}

func TestWorkspacePublishAcceptsAndForwardsShortIdempotencyKeyReplay(t *testing.T) {
	handler, api := newContentHandlerFixture(t)
	api.workspace.SnapshotID = ""
	api.workspace.PageSnapshotID = ""
	body := `{"expected_revision":7}`
	responses := make([]engine.AdminContentWorkspace, 0, 2)
	for range 2 {
		request := httptest.NewRequest(http.MethodPost, apiPrefix+"/workspace/publish?locale=ru", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer credential")
		request.Header.Set("Idempotency-Key", "x")
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("publish status = %d body=%s", response.Code, response.Body.String())
		}
		var result engine.AdminContentWorkspace
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		responses = append(responses, result)
	}
	if len(api.published) != 2 || api.published[0].IdempotencyKey != "x" || api.published[1].IdempotencyKey != "x" {
		t.Fatalf("publish API requests = %+v", api.published)
	}
	if responses[0].PublishedRevision != 5 || responses[1].PublishedRevision != responses[0].PublishedRevision {
		t.Fatalf("short-key replay revisions = %d, %d", responses[0].PublishedRevision, responses[1].PublishedRevision)
	}
}
