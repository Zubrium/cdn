package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/Zubrium/cdn/engines/content/application"
	"github.com/Zubrium/cdn/engines/content/domain"
	contentapi "github.com/Zubrium/cdn/engines/content/presentation"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestSaveReplaysGeneratedIDsAndRejectsSameKeyWithDifferentPayload(t *testing.T) {
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	schema := readySchema(false)
	ctx := context.Background()
	initial, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schema, snapshotID)
	if err != nil || initial.Revision != 0 {
		t.Fatalf("GetWorkspace() = revision %d, err %v", initial.Revision, err)
	}
	request := contentapi.SaveWorkspaceDraftRequest{
		SnapshotID: snapshotID, IdempotencyKey: "save-key-1", ExpectedRevision: 0, ExpectedSelectionRevision: initial.SelectionRevision,
		Records:    []contentapi.RecordInput{{ClientKey: "row-new", EntityID: entityID, SortOrder: 0, Values: map[string]any{"title": "One"}}},
		Selections: []contentapi.Selection{{PlacementID: "placement-one", InputKey: "articles", Mode: "ids", RecordIDs: []string{"row-new"}}},
	}
	first, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, request)
	if err != nil || first.Revision != 1 || len(first.ClientRecordIDs) != 1 {
		t.Fatalf("SaveWorkspaceDraft() = %#v, err %v", first, err)
	}
	firstID := first.ClientRecordIDs["row-new"]
	if firstID == "" || first.Records[0].ID != firstID || first.Selections[0].RecordIDs[0] != firstID {
		t.Fatalf("save did not resolve the request-local client key: %#v", first)
	}
	replayed, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, request)
	if err != nil || replayed.Revision != first.Revision || replayed.ClientRecordIDs["row-new"] != firstID {
		t.Fatalf("idempotent replay = %#v, err %v", replayed, err)
	}
	request.Records[0].Values["title"] = "Different"
	if _, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, request); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same key with different payload error = %v, want conflict", err)
	}
	request.Records[0].Values["title"] = "One"
	second, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, contentapi.SaveWorkspaceDraftRequest{
		SnapshotID: snapshotID, IdempotencyKey: "save-key-2", ExpectedRevision: first.Revision,
		ExpectedSelectionRevision: first.SelectionRevision, Records: request.Records, Selections: request.Selections,
	})
	if err != nil || second.Revision != 2 {
		t.Fatalf("later SaveWorkspaceDraft() = %#v, err %v", second, err)
	}
	if _, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, request); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("old idempotency key after a later mutation error = %v, want conflict", err)
	}
}

func TestContentWorkspaceCanBeCreatedAndPublishedWithoutPageOrSnapshot(t *testing.T) {
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	schema := readySchema(false)
	schema.State = "global"
	schema.PageSnapshotID = ""
	schema.PageID = ""
	schema.PageRevision = 0
	schema.PageDigest = ""
	schema.Placements = nil
	ctx := context.Background()
	workspace, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schema, "")
	if err != nil || workspace.Locale != "en-US" || workspace.SnapshotID != "" || workspace.PageSnapshotID != "" || len(workspace.Records) != 0 {
		t.Fatalf("global GetWorkspace() = %#v, err %v", workspace, err)
	}
	saved, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, contentapi.SaveWorkspaceDraftRequest{
		IdempotencyKey: "global-workspace-save", ExpectedRevision: workspace.Revision, Records: []contentapi.RecordInput{}, Selections: []contentapi.Selection{},
	})
	if err != nil || saved.Revision != workspace.Revision+1 {
		t.Fatalf("global SaveWorkspaceDraft() = %#v, err %v", saved, err)
	}
	published, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schema, contentapi.PublishWorkspaceRequest{
		IdempotencyKey: "global-workspace-publish", ExpectedRevision: saved.Revision,
	})
	if err != nil || published.PublishedRevision != 1 || published.SnapshotID != "" {
		t.Fatalf("global PublishWorkspace() = %#v, err %v", published, err)
	}
}

func TestGlobalContentRecordsHistoryAndRestoreWithoutPage(t *testing.T) {
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatal(err)
	}
	schema := readySchema(false)
	schema.State = "global"
	schema.PageSnapshotID = ""
	schema.PageID = ""
	schema.PageRevision = 0
	schema.PageDigest = ""
	schema.Placements = nil
	ctx := context.Background()
	initial, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schema, "")
	if err != nil || initial.SnapshotID != "" || initial.Locale != schema.Locale {
		t.Fatalf("global initial workspace = %+v, %v", initial, err)
	}
	savedA, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, contentapi.SaveWorkspaceDraftRequest{
		IdempotencyKey: "global-record-a", ExpectedRevision: initial.Revision,
		Records:    []contentapi.RecordInput{{ClientKey: "global-record", EntityID: entityID, Values: map[string]any{"title": "A"}}},
		Selections: []contentapi.Selection{},
	})
	if err != nil || len(savedA.Records) != 1 {
		t.Fatalf("save global record A = %+v, %v", savedA, err)
	}
	publishedA, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schema, contentapi.PublishWorkspaceRequest{
		IdempotencyKey: "global-publish-a", ExpectedRevision: savedA.Revision,
	})
	if err != nil || publishedA.PublishedRevision != 1 {
		t.Fatalf("publish global record A = %+v, %v", publishedA, err)
	}
	savedB, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, contentapi.SaveWorkspaceDraftRequest{
		IdempotencyKey: "global-record-b", ExpectedRevision: publishedA.Revision,
		Records:    []contentapi.RecordInput{{ID: savedA.Records[0].ID, EntityID: entityID, Values: map[string]any{"title": "B"}}},
		Selections: []contentapi.Selection{},
	})
	if err != nil {
		t.Fatalf("save global record B: %v", err)
	}
	publishedB, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schema, contentapi.PublishWorkspaceRequest{
		IdempotencyKey: "global-publish-b", ExpectedRevision: savedB.Revision,
	})
	if err != nil || publishedB.PublishedRevision != 2 {
		t.Fatalf("publish global record B = %+v, %v", publishedB, err)
	}
	history, err := service.ListHistory(ctx, schema, "", "", 10)
	if err != nil || len(history.Items) != 2 {
		t.Fatalf("global history = %+v, %v", history, err)
	}
	var first domain.HistorySummary
	for _, item := range history.Items {
		if item.ContentRevision == 1 {
			first = item
		}
	}
	if first.ID == "" {
		t.Fatalf("first global publication missing from history: %+v", history.Items)
	}
	restored, err := service.RestoreHistory(ctx, contracts.AuthorizationSubject{}, schema, contentapi.RestoreHistoryRequest{
		HistoryID: first.ID, IdempotencyKey: "global-restore-a", ExpectedRevision: publishedB.Revision,
	})
	if err != nil || len(restored.Records) != 1 || restored.Records[0].Values["title"] != "A" || restored.PublishedRevision != 2 {
		t.Fatalf("restore global history A = %+v, %v", restored, err)
	}
	public, err := service.ReadPublishedContent(ctx, schema, "")
	if err != nil || public.ContentRevision != 2 || len(public.Records) != 1 || public.Records[0].Values["title"] != "B" {
		t.Fatalf("global published content after restore = %+v, %v", public, err)
	}
}

func TestPageSelectionsSurviveSnapshotChangesAndShareStablePageScope(t *testing.T) {
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	schemaA := readySchema(false)
	schemaB := schemaA
	schemaB.PageSnapshotID = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"

	initialA, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schemaA, schemaA.PageSnapshotID)
	if err != nil {
		t.Fatalf("initialize page A: %v", err)
	}
	initialB, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schemaB, schemaB.PageSnapshotID)
	if err != nil {
		t.Fatalf("initialize page B: %v", err)
	}
	if initialA.Revision != initialB.Revision || initialA.Revision != 0 {
		t.Fatalf("global revision changed during page initialization: A=%d B=%d", initialA.Revision, initialB.Revision)
	}

	requestA := contentapi.SavePageSelectionsRequest{
		SnapshotID: schemaA.PageSnapshotID, IdempotencyKey: "page-a-selection", ExpectedRevision: initialA.Revision,
		ExpectedSelectionRevision: initialA.SelectionRevision,
		Selections:                []contracts.PublishedContentSelection{{PlacementID: "placement-one", InputKey: "articles", Mode: "all"}},
	}
	firstA, err := service.SavePageSelections(ctx, contracts.AuthorizationSubject{}, schemaA, requestA)
	if err != nil {
		t.Fatalf("save page A selection: %v", err)
	}
	requestB := contentapi.SavePageSelectionsRequest{
		SnapshotID: schemaB.PageSnapshotID, IdempotencyKey: "page-b-selection", ExpectedRevision: firstA.Revision,
		ExpectedSelectionRevision: firstA.SelectionRevision,
		Selections:                []contracts.PublishedContentSelection{{PlacementID: "placement-one", InputKey: "articles", Mode: "ids", RecordIDs: []string{}}},
	}
	firstB, err := service.SavePageSelections(ctx, contracts.AuthorizationSubject{}, schemaB, requestB)
	if err != nil {
		t.Fatalf("same page selection save through a new snapshot: %v", err)
	}
	if firstA.Revision != initialA.Revision+1 || firstB.Revision != firstA.Revision+1 {
		t.Fatalf("global revision did not advance for page writes: A=%d B=%d initial=%d", firstA.Revision, firstB.Revision, initialA.Revision)
	}
	if firstA.SelectionRevision != initialA.SelectionRevision+1 || firstB.SelectionRevision != firstA.SelectionRevision+1 {
		t.Fatalf("stable page selection revision did not advance: A=%d B=%d", firstA.SelectionRevision, firstB.SelectionRevision)
	}

	if _, err := service.SavePageSelections(ctx, contracts.AuthorizationSubject{}, schemaA, requestA); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("old revision through prior snapshot = %v, want conflict", err)
	}
	changedA := requestA
	changedA.Selections = []contracts.PublishedContentSelection{}
	if _, err := service.SavePageSelections(ctx, contracts.AuthorizationSubject{}, schemaA, changedA); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("page A reused idempotency key with changed payload: %v, want conflict", err)
	}
	staleA := requestA
	staleA.IdempotencyKey = "page-a-stale-selection"
	if _, err := service.SavePageSelections(ctx, contracts.AuthorizationSubject{}, schemaA, staleA); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale same-page selection write: %v, want conflict", err)
	}

	latestA, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schemaA, schemaA.PageSnapshotID)
	if err != nil {
		t.Fatalf("read page A after writes: %v", err)
	}
	latestB, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schemaB, schemaB.PageSnapshotID)
	if err != nil {
		t.Fatalf("read page B after writes: %v", err)
	}
	if latestA.Selections[0].Mode != "ids" || latestB.Selections[0].Mode != "ids" || latestA.Revision != latestB.Revision || latestA.Selections[0].PageID != schemaA.PageID || latestB.Selections[0].PageID != schemaA.PageID {
		t.Fatalf("stable page selections did not survive snapshot change: A=%#v B=%#v", latestA, latestB)
	}
}

func TestLocalePublicationIsSharedAcrossSnapshotsOfStablePage(t *testing.T) {
	ctx := context.Background()
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatal(err)
	}
	schemaA := readySchema(false)
	schemaB := schemaA
	schemaB.PageSnapshotID = "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	initialA, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schemaA, schemaA.PageSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	initialB, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schemaB, schemaB.PageSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if initialB.Revision != initialA.Revision || initialB.SelectionRevision != initialA.SelectionRevision {
		t.Fatalf("workspace was not shared across snapshots of one page: A=%+v B=%+v", initialA, initialB)
	}
	requestA := contentapi.PublishWorkspaceRequest{SnapshotID: schemaA.PageSnapshotID, IdempotencyKey: "publish-page-a", ExpectedRevision: initialA.Revision, ExpectedSelectionRevision: initialA.SelectionRevision}
	first, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schemaA, requestA)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schemaB, contentapi.PublishWorkspaceRequest{
		SnapshotID: schemaB.PageSnapshotID, IdempotencyKey: "publish-page-b", ExpectedRevision: first.Revision, ExpectedSelectionRevision: first.SelectionRevision,
	})
	if err != nil || second.PublishedRevision <= first.PublishedRevision {
		t.Fatalf("publish B: %+v %v", second, err)
	}
	if replay, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schemaA, requestA); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("old receipt returned newer publication: revision=%d err=%v", replay.PublishedRevision, err)
	}
}

func TestLocalePublicationCapturesSelectionsForEveryPage(t *testing.T) {
	ctx := context.Background()
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatal(err)
	}
	schemaA := readySchema(false)
	initial, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schemaA, schemaA.PageSnapshotID)
	if err != nil {
		t.Fatalf("initialize locale workspace: %v", err)
	}
	pageB := "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	if _, err := repo.CommitPageSelections(ctx, pageB, schemaA.Locale, 0,
		[]domain.Selection{{PlacementID: "placement-b", InputKey: "articles", Mode: "all"}}, []domain.Selection{}, nil); err != nil {
		t.Fatalf("save another page's draft selections: %v", err)
	}
	workspace, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schemaA, contentapi.SaveWorkspaceDraftRequest{
		SnapshotID: schemaA.PageSnapshotID, IdempotencyKey: "save-page-a-selection",
		ExpectedRevision: initial.Revision, ExpectedSelectionRevision: initial.SelectionRevision,
		Records:    []contentapi.RecordInput{{ClientKey: "published-article", EntityID: entityID, Values: map[string]any{"title": "Published article"}}},
		Selections: []contentapi.Selection{{PlacementID: "placement-one", InputKey: "articles", Mode: "all"}},
	})
	if err != nil {
		t.Fatalf("save page A draft selections: %v", err)
	}
	published, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schemaA, contentapi.PublishWorkspaceRequest{
		SnapshotID: schemaA.PageSnapshotID, IdempotencyKey: "publish-all-pages-en-us",
		ExpectedRevision: workspace.Revision, ExpectedSelectionRevision: workspace.SelectionRevision,
	})
	if err != nil {
		t.Fatalf("publish locale: %v", err)
	}
	history, err := repo.GetHistoryByContentRevision(ctx, schemaA.Locale, published.PublishedRevision)
	if err != nil || len(history.Records) != 1 || history.Records[0].Values["title"] != "Published article" || len(history.Selections) != 2 {
		t.Fatalf("publication history records=%#v selections=%#v, err %v", history.Records, history.Selections, err)
	}
	if history.Selections[0].PageID == "" || history.Selections[1].PageID == "" || history.Selections[0].PageID == history.Selections[1].PageID {
		t.Fatalf("publication selections did not retain distinct page IDs: %#v", history.Selections)
	}
	pageBSchema := schemaA
	pageBSchema.PageID = pageB
	pageBSchema.PageSnapshotID = "ffffffff-ffff-4fff-8fff-ffffffffffff"
	pageBContent, err := service.ReadPublishedContent(ctx, pageBSchema, pageBSchema.PageSnapshotID)
	if err != nil || len(pageBContent.Selections) != 1 || pageBContent.Selections[0].PageID != pageB {
		t.Fatalf("runtime projection for page B = %#v, err %v", pageBContent, err)
	}
	if len(published.Selections) != 1 || published.Selections[0].PageID != schemaA.PageID {
		t.Fatalf("workspace response exposed another page's selection as current: %#v", published.Selections)
	}
}

func TestConcurrentPageSelectionSaveAndLocalePublicationUseOneCASWinner(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	base := newMemoryRepository()
	setup, err := application.New(base, inertFiles{})
	if err != nil {
		t.Fatal(err)
	}
	schema := readySchema(false)
	initial, err := setup.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schema, schema.PageSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	repository := &pagePublicationCommitBarrier{memoryRepository: base, ready: make(chan struct{})}
	service, err := application.New(repository, inertFiles{})
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		operation string
		err       error
	}
	results := make(chan result, 2)
	go func() {
		_, err := service.SavePageSelections(ctx, contracts.AuthorizationSubject{}, schema, contentapi.SavePageSelectionsRequest{
			SnapshotID: schema.PageSnapshotID, IdempotencyKey: "race-selection-save", ExpectedRevision: initial.Revision,
			ExpectedSelectionRevision: initial.SelectionRevision,
			Selections:                []contracts.PublishedContentSelection{{PlacementID: "placement-one", InputKey: "articles", Mode: "all"}},
		})
		results <- result{operation: "selection save", err: err}
	}()
	go func() {
		_, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schema, contentapi.PublishWorkspaceRequest{
			SnapshotID: schema.PageSnapshotID, IdempotencyKey: "race-locale-publish", ExpectedRevision: initial.Revision,
			ExpectedSelectionRevision: initial.SelectionRevision,
		})
		results <- result{operation: "locale publication", err: err}
	}()
	var succeeded, conflicted string
	for range 2 {
		select {
		case outcome := <-results:
			if outcome.err == nil {
				succeeded = outcome.operation
			} else if errors.Is(outcome.err, domain.ErrConflict) {
				conflicted = outcome.operation
			} else {
				t.Fatalf("%s error = %v, want success or CAS conflict", outcome.operation, outcome.err)
			}
		case <-ctx.Done():
			t.Fatalf("concurrent operations did not reach a stable result: %v", ctx.Err())
		}
	}
	if succeeded == "" || conflicted == "" || succeeded == conflicted {
		t.Fatalf("CAS outcomes: success=%q conflict=%q", succeeded, conflicted)
	}
	latest, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schema, schema.PageSnapshotID)
	if err != nil || latest.Revision != initial.Revision+1 {
		t.Fatalf("workspace after concurrent CAS = revision %d, err %v", latest.Revision, err)
	}
	if succeeded == "selection save" {
		if latest.PublishedRevision != initial.PublishedRevision || len(latest.Selections) != 1 || latest.Selections[0].Mode != "all" {
			t.Fatalf("selection winner produced a partial publication state: %+v", latest)
		}
		if _, err := base.GetHistoryByContentRevision(ctx, schema.Locale, 1); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("losing publication wrote history: %v", err)
		}
		return
	}
	if latest.PublishedRevision != initial.PublishedRevision+1 || len(latest.Selections) != 0 {
		t.Fatalf("publication winner included losing selection write: %+v", latest)
	}
	history, err := base.GetHistoryByContentRevision(ctx, schema.Locale, latest.PublishedRevision)
	if err != nil || len(history.Selections) != 0 {
		t.Fatalf("publication history after losing selection save = %+v, %v", history, err)
	}
}

type pagePublicationCommitBarrier struct {
	*memoryRepository
	ready    chan struct{}
	mu       sync.Mutex
	commitMu sync.Mutex
	arrived  int
}

func (repo *pagePublicationCommitBarrier) Get(ctx context.Context, locale string) (domain.StoredWorkspace, error) {
	repo.commitMu.Lock()
	defer repo.commitMu.Unlock()
	return repo.memoryRepository.Get(ctx, locale)
}

func (repo *pagePublicationCommitBarrier) Commit(ctx context.Context, expected int64, value domain.StoredWorkspace, publication *domain.Publication) (domain.StoredWorkspace, error) {
	repo.mu.Lock()
	repo.arrived++
	if repo.arrived == 2 {
		close(repo.ready)
	}
	repo.mu.Unlock()
	select {
	case <-repo.ready:
	case <-ctx.Done():
		return domain.StoredWorkspace{}, ctx.Err()
	}
	repo.commitMu.Lock()
	defer repo.commitMu.Unlock()
	return repo.memoryRepository.Commit(ctx, expected, value, publication)
}

func TestPublishCreatesImmutableHistoryAndRestoreOnlyChangesDraft(t *testing.T) {
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	schema := readySchema(false)
	initial, err := service.GetWorkspace(ctx, contracts.AuthorizationSubject{}, schema, snapshotID)
	if err != nil {
		t.Fatalf("GetWorkspace() error = %v", err)
	}
	savedA, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, contentapi.SaveWorkspaceDraftRequest{
		SnapshotID: snapshotID, IdempotencyKey: "save-a", ExpectedRevision: 0, ExpectedSelectionRevision: initial.SelectionRevision,
		Records:    []contentapi.RecordInput{{ClientKey: "a", EntityID: entityID, Values: map[string]any{"title": "A"}}},
		Selections: []contentapi.Selection{},
	})
	if err != nil {
		t.Fatalf("Save A: %v", err)
	}
	publishedA, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schema, contentapi.PublishWorkspaceRequest{SnapshotID: snapshotID, IdempotencyKey: "publish-a", ExpectedRevision: savedA.Revision, ExpectedSelectionRevision: savedA.SelectionRevision})
	if err != nil || publishedA.Revision != 2 || publishedA.PublishedRevision != 1 {
		t.Fatalf("Publish A = %#v, err %v", publishedA, err)
	}
	if repo.lastIntent == nil || repo.lastIntent.Locale != schema.Locale || repo.lastIntent.ContentRevision != 1 ||
		repo.lastIntent.SystemModelRevision != schema.ModelRevision || repo.lastIntent.WorkflowKey != contracts.ContentPublicationTriggerKey("publish-a") || repo.lastIntent.State != "pending" {
		t.Fatalf("publication intent = %+v", repo.lastIntent)
	}
	replayedPublish, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schema, contentapi.PublishWorkspaceRequest{SnapshotID: snapshotID, IdempotencyKey: "publish-a", ExpectedRevision: savedA.Revision, ExpectedSelectionRevision: savedA.SelectionRevision})
	if err != nil || replayedPublish.Revision != publishedA.Revision {
		t.Fatalf("idempotent Publish A = %#v, err %v", replayedPublish, err)
	}
	savedB, err := service.SaveWorkspaceDraft(ctx, contracts.AuthorizationSubject{}, schema, contentapi.SaveWorkspaceDraftRequest{
		SnapshotID: snapshotID, IdempotencyKey: "save-b", ExpectedRevision: publishedA.Revision,
		ExpectedSelectionRevision: publishedA.SelectionRevision, Records: []contentapi.RecordInput{{ID: savedA.Records[0].ID, EntityID: entityID, Values: map[string]any{"title": "B"}}},
		Selections: []contentapi.Selection{},
	})
	if err != nil {
		t.Fatalf("Save B: %v", err)
	}
	publishedB, err := service.PublishWorkspace(ctx, contracts.AuthorizationSubject{}, schema, contentapi.PublishWorkspaceRequest{SnapshotID: snapshotID, IdempotencyKey: "publish-b", ExpectedRevision: savedB.Revision, ExpectedSelectionRevision: savedB.SelectionRevision})
	if err != nil || publishedB.PublishedRevision != 2 {
		t.Fatalf("Publish B = %#v, err %v", publishedB, err)
	}
	history, err := service.ListHistory(ctx, schema, snapshotID, "", 10)
	if err != nil || len(history.Items) != 2 {
		t.Fatalf("ListHistory() = %#v, err %v", history, err)
	}
	var firstPublication domain.HistorySummary
	for _, item := range history.Items {
		if item.ContentRevision == 1 {
			firstPublication = item
		}
	}
	restored, err := service.RestoreHistory(ctx, contracts.AuthorizationSubject{}, schema, contentapi.RestoreHistoryRequest{
		SnapshotID: snapshotID, HistoryID: firstPublication.ID, IdempotencyKey: "restore-a", ExpectedRevision: publishedB.Revision,
		ExpectedSelectionRevision: publishedB.SelectionRevision,
	})
	if err != nil || restored.Revision != 5 || restored.PublishedRevision != 2 || restored.Records[0].Values["title"] != "A" {
		t.Fatalf("RestoreHistory() = %#v, err %v", restored, err)
	}
	replayedRestore, err := service.RestoreHistory(ctx, contracts.AuthorizationSubject{}, schema, contentapi.RestoreHistoryRequest{
		SnapshotID: snapshotID, HistoryID: firstPublication.ID, IdempotencyKey: "restore-a", ExpectedRevision: publishedB.Revision,
		ExpectedSelectionRevision: publishedB.SelectionRevision,
	})
	if err != nil || replayedRestore.Revision != restored.Revision {
		t.Fatalf("idempotent RestoreHistory() = %#v, err %v", replayedRestore, err)
	}
	public, err := service.ReadPublishedContent(ctx, schema, snapshotID)
	if err != nil || public.ContentRevision != 2 || public.Records[0].Values["title"] != "B" {
		t.Fatalf("ReadPublishedContent() = %#v, err %v", public, err)
	}
	pinned, err := service.ReadPublishedContentAt(ctx, schema, snapshotID, 1)
	if err != nil || pinned.ContentRevision != 1 || len(pinned.Records) != 1 || pinned.Records[0].Values["title"] != "A" {
		t.Fatalf("pinned publication = %#v, err %v", pinned, err)
	}
	if _, err := service.ReadPublishedContentAt(ctx, schema, snapshotID, 3); err == nil {
		t.Fatal("missing publication revision was accepted")
	}
}

func TestLocaleConfigServiceValidatesAndDelegates(t *testing.T) {
	repo := newMemoryRepository()
	service, err := application.New(repo, inertFiles{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	request := domain.ReplaceLocaleConfigRequest{
		ExpectedRevision: 0, Locales: []string{"EN-us", "fr"}, DefaultLocale: "en-us", IdempotencyKey: "locale-key-1",
	}
	config, err := service.ReplaceLocaleConfig(ctx, request)
	if err != nil || config.Revision != 1 || config.DefaultLocale != "en-US" {
		t.Fatalf("ReplaceLocaleConfig() = %#v, err %v", config, err)
	}
	loaded, err := service.GetLocaleConfig(ctx)
	if err != nil || loaded.Revision != 1 || len(loaded.Locales) != 2 || loaded.Locales[0] != "en-US" {
		t.Fatalf("GetLocaleConfig() = %#v, err %v", loaded, err)
	}
	request.Locales = []string{"en-US", "EN-us"}
	if _, err := service.ReplaceLocaleConfig(ctx, request); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("duplicate canonical locale error = %v, want invalid", err)
	}
}

const (
	snapshotID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	entityID   = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	fieldID    = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
)

func readySchema(singleton bool) domain.Schema {
	cardinality := "many"
	if singleton {
		cardinality = "singleton"
	}
	raw := json.RawMessage(`{"formatVersion":1,"entities":[{"id":"` + entityID + `","key":"article","name":"Article","cardinality":"` + cardinality + `","fields":[{"id":"` + fieldID + `","key":"title","name":"Title","type":"text"}]}]}`)
	model, err := domain.ParseDataModel(raw)
	if err != nil {
		panic(err)
	}
	return domain.Schema{
		State: "ready", PageSnapshotID: snapshotID, PageID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", Locale: "en-US", LocaleCatalogRevision: 1,
		ModelRevision: 1, ModelDigest: "model-digest", PageRevision: 1, PageDigest: "page-digest",
		DataModel: raw, Model: model,
		Placements: []domain.PlacementView{{ID: "placement-one", Inputs: []domain.PlacementInput{{InputKey: "articles", Kind: "collection", EntityID: entityID}}}},
	}
}

type inertFiles struct{}

func (inertFiles) StatFile(context.Context, contracts.AuthorizationSubject, string) (contracts.File, error) {
	return contracts.File{}, contracts.ErrFileNotFound
}

const memoryGlobalKey = "global"

type memoryRepository struct {
	workspaces   map[string]domain.StoredWorkspace
	histories    map[string]map[string]domain.Publication
	markers      map[string]domain.StoredCopyMarker
	localeConfig domain.LocaleConfig
	lastIntent   *domain.PublicationIntent
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{workspaces: map[string]domain.StoredWorkspace{}, histories: map[string]map[string]domain.Publication{}, markers: map[string]domain.StoredCopyMarker{}}
}
func (repo *memoryRepository) GetLocaleConfig(context.Context) (domain.LocaleConfig, error) {
	return repo.localeConfig, nil
}
func (repo *memoryRepository) ReplaceLocaleConfig(_ context.Context, request domain.ReplaceLocaleConfigRequest, _, _ string) (domain.LocaleConfig, error) {
	config, err := domain.NormalizeLocaleConfig(request, request.ExpectedRevision+1)
	if err != nil {
		return domain.LocaleConfig{}, err
	}
	repo.localeConfig = config
	return config, nil
}
func (*memoryRepository) MaxPageSize() int     { return 100 }
func (*memoryRepository) MaxPayloadBytes() int { return 1 << 20 }
func (repo *memoryRepository) Get(_ context.Context, locale string) (domain.StoredWorkspace, error) {
	value, exists := repo.workspaces[locale]
	if !exists {
		return domain.StoredWorkspace{}, domain.ErrNotFound
	}
	return cloneStored(value), nil
}
func (repo *memoryRepository) Create(_ context.Context, value domain.StoredWorkspace) (domain.StoredWorkspace, error) {
	locale := value.Aggregate.Locale
	if _, exists := repo.workspaces[locale]; exists {
		return domain.StoredWorkspace{}, domain.ErrConflict
	}
	if value.PageSelections == nil {
		value.PageSelections = map[string]domain.StoredPageSelections{}
	}
	for pageID, page := range value.PageSelections {
		page.StoreRevision = 1
		value.PageSelections[pageID] = page
	}
	value.StoreRevision = 1
	repo.workspaces[locale] = cloneStored(value)
	return cloneStored(value), nil
}
func (repo *memoryRepository) Commit(_ context.Context, expected int64, value domain.StoredWorkspace, publication *domain.Publication) (domain.StoredWorkspace, error) {
	locale := value.Aggregate.Locale
	current, exists := repo.workspaces[locale]
	if !exists || current.StoreRevision != expected {
		return domain.StoredWorkspace{}, domain.ErrConflict
	}
	if publication != nil {
		if value.PublicationIntent == nil {
			return domain.StoredWorkspace{}, domain.ErrInvalid
		}
		intent := *value.PublicationIntent
		repo.lastIntent = &intent
		if repo.histories[locale] == nil {
			repo.histories[locale] = map[string]domain.Publication{}
		}
		if _, exists := repo.histories[locale][publication.ID]; exists {
			return domain.StoredWorkspace{}, domain.ErrConflict
		}
		repo.histories[locale][publication.ID] = clonePublication(*publication)
	}
	for _, pageID := range value.ChangedPageSelectionIDs {
		page, ok := value.PageSelections[pageID]
		if !ok {
			return domain.StoredWorkspace{}, domain.ErrConflict
		}
		if page.StoreRevision != current.PageSelections[pageID].StoreRevision {
			return domain.StoredWorkspace{}, domain.ErrConflict
		}
		page.StoreRevision++
		value.PageSelections[pageID] = page
	}
	value.StoreRevision = expected + 1
	repo.workspaces[locale] = cloneStored(value)
	return cloneStored(value), nil
}
func (repo *memoryRepository) CommitPageSelections(_ context.Context, pageID, locale string, expected int64, draft, published []domain.Selection, receipt *domain.MutationReceipt) (domain.StoredPageSelections, error) {
	stored, exists := repo.workspaces[locale]
	if !exists {
		return domain.StoredPageSelections{}, domain.ErrNotFound
	}
	if stored.PageSelections == nil {
		stored.PageSelections = map[string]domain.StoredPageSelections{}
	}
	if stored.PageSelections[pageID].StoreRevision != expected {
		return domain.StoredPageSelections{}, domain.ErrConflict
	}
	page := domain.StoredPageSelections{Draft: cloneSelections(draft), Published: cloneSelections(published), StoreRevision: expected + 1, LastMutation: receipt}
	stored.PageSelections[pageID] = page
	repo.workspaces[locale] = cloneStored(stored)
	return page, nil
}
func (repo *memoryRepository) GetHistoryByID(_ context.Context, locale, id string) (domain.Publication, error) {
	value, exists := repo.histories[locale][id]
	if !exists {
		return domain.Publication{}, domain.ErrNotFound
	}
	return clonePublication(value), nil
}
func (repo *memoryRepository) GetHistoryByContentRevision(_ context.Context, locale string, revision int64) (domain.Publication, error) {
	for _, value := range repo.histories[locale] {
		if value.ContentRevision == revision {
			return clonePublication(value), nil
		}
	}
	return domain.Publication{}, domain.ErrNotFound
}
func (repo *memoryRepository) ListHistory(_ context.Context, locale, after string, limit int) ([]domain.Publication, string, error) {
	items := make([]domain.Publication, 0, len(repo.histories[locale]))
	for _, value := range repo.histories[locale] {
		if fmt.Sprintf("history/%020d", value.ContentRevision) > after {
			items = append(items, clonePublication(value))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ContentRevision < items[j].ContentRevision })
	if len(items) > limit {
		return items[:limit], fmt.Sprintf("history/%020d", items[limit-1].ContentRevision), nil
	}
	return items, "", nil
}
func (repo *memoryRepository) GetCopyMarker(_ context.Context) (domain.StoredCopyMarker, error) {
	marker, exists := repo.markers[memoryGlobalKey]
	if !exists {
		return domain.StoredCopyMarker{}, domain.ErrNotFound
	}
	return marker, nil
}
func (repo *memoryRepository) BeginCopy(_ context.Context, marker domain.CopyMarker) (domain.StoredCopyMarker, error) {
	if _, exists := repo.markers[memoryGlobalKey]; exists {
		return domain.StoredCopyMarker{}, domain.ErrConflict
	}
	stored := domain.StoredCopyMarker{Marker: marker, StoreRevision: 1}
	repo.markers[memoryGlobalKey] = stored
	return stored, nil
}
func (repo *memoryRepository) PutCopiedHistory(_ context.Context, publication domain.Publication) error {
	locale := publication.Locale
	if repo.histories[locale] == nil {
		repo.histories[locale] = map[string]domain.Publication{}
	}
	if previous, exists := repo.histories[locale][publication.ID]; exists {
		if !jsonEquivalent(previous, publication) {
			return domain.ErrConflict
		}
		return nil
	}
	repo.histories[locale][publication.ID] = clonePublication(publication)
	return nil
}
func (repo *memoryRepository) CompleteCopy(_ context.Context, markerRevision int64, value domain.StoredWorkspace, marker domain.CopyMarker) (domain.StoredWorkspace, error) {
	current := repo.markers[memoryGlobalKey]
	if current.StoreRevision != markerRevision || current.Marker.State != "copying" {
		return domain.StoredWorkspace{}, domain.ErrConflict
	}
	locale := value.Aggregate.Locale
	if _, exists := repo.workspaces[locale]; exists {
		return domain.StoredWorkspace{}, domain.ErrConflict
	}
	current.Marker = marker
	current.StoreRevision++
	repo.markers[memoryGlobalKey] = current
	value.StoreRevision = 1
	repo.workspaces[locale] = cloneStored(value)
	return cloneStored(value), nil
}

func cloneStored(value domain.StoredWorkspace) domain.StoredWorkspace {
	value.Aggregate.Records = cloneRecords(value.Aggregate.Records)
	if value.Aggregate.LastMutation != nil {
		receipt := *value.Aggregate.LastMutation
		receipt.ClientRecordIDs = cloneStringMap(receipt.ClientRecordIDs)
		value.Aggregate.LastMutation = &receipt
	}
	sourcePages := value.PageSelections
	value.PageSelections = make(map[string]domain.StoredPageSelections, len(sourcePages))
	for pageID, page := range sourcePages {
		page.Draft = cloneSelections(page.Draft)
		page.Published = cloneSelections(page.Published)
		if page.LastMutation != nil {
			receipt := *page.LastMutation
			receipt.ClientRecordIDs = cloneStringMap(receipt.ClientRecordIDs)
			page.LastMutation = &receipt
		}
		value.PageSelections[pageID] = page
	}
	value.ChangedPageSelectionIDs = append([]string(nil), value.ChangedPageSelectionIDs...)
	return value
}
func clonePublication(value domain.Publication) domain.Publication {
	value.Records = cloneRecords(value.Records)
	value.Selections = cloneSelections(value.Selections)
	return value
}
func cloneRecords(records []domain.Record) []domain.Record {
	result := make([]domain.Record, len(records))
	for index, record := range records {
		values := map[string]any{}
		for key, value := range record.Values {
			values[key] = value
		}
		record.Values = values
		result[index] = record
	}
	return result
}
func cloneSelections(selections []domain.Selection) []domain.Selection {
	result := make([]domain.Selection, len(selections))
	for index, selection := range selections {
		selection.RecordIDs = append([]string(nil), selection.RecordIDs...)
		result[index] = selection
	}
	return result
}
func cloneStringMap(values map[string]string) map[string]string {
	if values == nil {
		return nil
	}
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}
func jsonEquivalent(a, b domain.Publication) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}
