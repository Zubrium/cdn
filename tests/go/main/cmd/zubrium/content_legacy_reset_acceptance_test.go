//go:build full && website_acceptance

package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	core "github.com/Zubrium/cdn/core/presentation"
	contentengine "github.com/Zubrium/cdn/engines/content"
	"github.com/Zubrium/cdn/engines/content/domain"
	contentapi "github.com/Zubrium/cdn/engines/content/presentation"
	"github.com/Zubrium/cdn/engines/content/repository"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

type contentResetIdentity struct{}

func (contentResetIdentity) Authenticate(context.Context, string) (contracts.AuthorizationSubject, contracts.Principal, error) {
	return contracts.AuthorizationSubject{}, contracts.Principal{}, nil
}

type contentResetSessions struct{}

func (contentResetSessions) AuthenticateSession(context.Context, string) (contracts.AuthorizationSubject, contracts.Principal, error) {
	return contracts.AuthorizationSubject{}, contracts.Principal{}, nil
}

type contentResetAuthorization struct{}

func (contentResetAuthorization) RequireGroupLevel(context.Context, contracts.AuthorizationSubject, []string, contracts.AccessLevel) error {
	return nil
}

type contentResetFiles struct{}

func (contentResetFiles) StatFile(context.Context, contracts.AuthorizationSubject, string) (contracts.File, error) {
	return contracts.File{}, nil
}

type contentResetProjections struct{}

func (contentResetProjections) GetContentProjections(context.Context, string) (contentapi.Projections, error) {
	return contentapi.Projections{}, nil
}

func TestContentStartupRemovesOnlyLegacySnapshotSelectionsOnDisposablePostgres(t *testing.T) {
	env := websitePersistenceEnvironment(t)
	if db := assertDisposableDatabase(t, "WEBSITE_TEST_POSTGRES_DSN", env.runtimeDSN); db.Port() == "" || db.Port() != os.Getenv("QA_PG_PORT") {
		t.Fatal("requires the run-specific disposable PostgreSQL stack on an explicit loopback port")
	}
	websiteProxyPrivateS3Checks(t, &env)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	runtime, _, err := core.Start(ctx, websiteRuntimeConfig(env, websiteRunBootstrapSecret(env.runID)))
	if err != nil {
		t.Fatalf("start disposable Core: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, finish := context.WithTimeout(context.Background(), 15*time.Second)
		defer finish()
		if err := runtime.CloseContext(closeCtx); err != nil {
			t.Errorf("close disposable Core: %v", err)
		}
	})
	if err := runtime.Registry.Register(contentengine.RecordDescriptor().OwnerID); err != nil {
		t.Fatal(err)
	}
	store, err := websiteAcceptanceRecordStore(t, runtime, contentengine.RecordDescriptor())
	if err != nil {
		t.Fatalf("register Content module data: %v", err)
	}
	repo, err := repository.New(store)
	if err != nil {
		t.Fatal(err)
	}
	const locale = "en-US"
	legacySnapshotID, unrelatedSnapshotID := uuid.NewString(), uuid.NewString()
	keys := []contracts.RecordKey{
		{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: "workspace/" + locale},
		{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: "history/" + locale + "/00000000000000000001"},
		{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: "publication-intent/" + locale + "/00000000000000000001"},
		{Namespace: "content/workspaces", ScopeType: "global", ScopeID: "global", RecordKey: "page-index/" + locale + "/" + legacySnapshotID},
		{Namespace: "content/workspaces", ScopeType: "page_snapshot", ScopeID: legacySnapshotID, RecordKey: "page-selections/" + locale},
		{Namespace: "content/workspaces", ScopeType: "page_snapshot", ScopeID: unrelatedSnapshotID, RecordKey: "unrelated"},
	}
	t.Cleanup(func() {
		for _, key := range keys {
			record, getErr := store.Get(context.Background(), key)
			if getErr == nil {
				if deleteErr := store.Delete(context.Background(), key, record.Revision); deleteErr != nil {
					t.Errorf("clean Content acceptance key %q: %v", key.RecordKey, deleteErr)
				}
			}
		}
	})
	initial, err := repo.Create(ctx, domain.StoredWorkspace{Aggregate: domain.Aggregate{
		SnapshotID: domain.GlobalScopeID, Locale: locale, Revision: 0, PublishedRevision: 0, Records: []domain.Record{},
	}})
	if err != nil {
		t.Fatalf("seed global locale workspace: %v", err)
	}
	history := domain.Publication{ID: uuid.NewString(), Locale: locale, DraftRevision: 1, ContentRevision: 1,
		CreatedAt: time.Now().UTC(), Records: []domain.Record{}, Selections: []domain.Selection{}}
	initial.Aggregate.Revision, initial.Aggregate.PublishedRevision = 1, 1
	initial.PublicationIntent = &domain.PublicationIntent{
		Locale: locale, ContentRevision: 1, SystemModelRevision: 1, WorkflowKey: "legacy-reset-" + env.runID, State: "pending",
	}
	if _, err := repo.Commit(ctx, initial.StoreRevision, initial, &history); err != nil {
		t.Fatalf("seed global publication and pending delivery intent: %v", err)
	}
	if _, err := store.Put(ctx, keys[3], contracts.RecordValue{PayloadVersion: domain.PayloadVersion,
		Payload:   json.RawMessage(`{"page_snapshot_id":"` + legacySnapshotID + `","locale":"` + locale + `"}`),
		IndexData: json.RawMessage(`{"record_type":"page-index","content_revision":0,"locale":"` + locale + `"}`)}, 0); err != nil {
		t.Fatalf("seed legacy page index: %v", err)
	}
	if _, err := store.Put(ctx, keys[4], contracts.RecordValue{PayloadVersion: domain.PayloadVersion,
		Payload:   json.RawMessage(`{"draft":[],"published":[]}`),
		IndexData: json.RawMessage(`{"record_type":"page-selections","content_revision":0,"page_snapshot_id":"` + legacySnapshotID + `","locale":"` + locale + `"}`)}, 0); err != nil {
		t.Fatalf("seed legacy snapshot selections: %v", err)
	}
	if _, err := store.Put(ctx, keys[5], contracts.RecordValue{PayloadVersion: domain.PayloadVersion,
		Payload: json.RawMessage(`{"keep":true}`), IndexData: json.RawMessage(`{"record_type":"unrelated"}`)}, 0); err != nil {
		t.Fatalf("seed unrelated snapshot record: %v", err)
	}
	if _, err := contentengine.New(contentengine.Dependencies{
		Identity: contentResetIdentity{}, Sessions: contentResetSessions{}, Authorization: contentResetAuthorization{},
		Files: contentResetFiles{}, Data: store, Projections: contentResetProjections{},
	}); err != nil {
		t.Fatalf("start Content with legacy cleanup: %v", err)
	}
	for _, key := range keys[3:5] {
		if _, err := store.Get(ctx, key); err == nil {
			t.Fatalf("legacy snapshot selection key survived startup cleanup: %q", key.RecordKey)
		}
	}
	for _, key := range []contracts.RecordKey{keys[0], keys[1], keys[2], keys[5]} {
		if _, err := store.Get(ctx, key); err != nil {
			t.Fatalf("startup cleanup removed preserved record %q: %v", key.RecordKey, err)
		}
	}
	workspace, err := repo.Get(ctx, locale)
	if err != nil || workspace.Aggregate.PublishedRevision != 1 || workspace.Aggregate.Revision != 1 {
		t.Fatalf("global locale workspace changed during cleanup: %+v, %v", workspace.Aggregate, err)
	}
	persistedHistory, err := repo.GetHistoryByContentRevision(ctx, locale, 1)
	if err != nil || persistedHistory.ID != history.ID {
		t.Fatalf("global publication history changed during cleanup: %+v, %v", persistedHistory, err)
	}
	pending, _, err := repo.ListPendingPublicationIntents(ctx, "", 8)
	if err != nil || len(pending) != 1 || pending[0].Intent != *initial.PublicationIntent {
		t.Fatalf("global delivery intent changed during cleanup: %+v, %v", pending, err)
	}
}
