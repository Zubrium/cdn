package forms_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	schemamodel "github.com/Zubrium/cdn/engines/forms/features/schemas/model"
	sessionapp "github.com/Zubrium/cdn/engines/forms/features/sessions/application"
	"github.com/Zubrium/cdn/engines/forms/features/sessions/model"
	"github.com/Zubrium/cdn/engines/forms/features/sessions/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
)

type cleanupCountingStore struct {
	*fakeDataStore
	sessionGets int
}

func (s *cleanupCountingStore) Get(ctx context.Context, key recorddata.RecordKey) (recorddata.Record, error) {
	if key.Namespace == "forms/sessions" {
		s.sessionGets++
	}
	return s.fakeDataStore.Get(ctx, key)
}

type cleanupSchemas struct {
	version int64
	gets    int
}

func (s *cleanupSchemas) Get(_ context.Context, id string) (schemamodel.Schema, int64, error) {
	s.gets++
	return schemamodel.Schema{ID: id, Version: s.version}, 1, nil
}

type unusedCleanupSubmissions struct{ sessionapp.Submissions }
type unusedCleanupFiles struct{ sessionapp.Files }

func TestSessionCleanupAvoidsPerSessionReadsAndStillCancelsStaleSchemas(t *testing.T) {
	ctx := context.Background()
	store := &cleanupCountingStore{fakeDataStore: newFakeDataStore()}
	repo, err := repository.New(store)
	if err != nil {
		t.Fatal(err)
	}
	schemas := &cleanupSchemas{version: 1}
	service, err := sessionapp.New(repo, schemas, &unusedCleanupSubmissions{}, &unusedCleanupFiles{}, recorddata.AuthorizationSubject{}, time.Minute, 100)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 0; i < 50; i++ {
		_, err := repo.Create(ctx, fmt.Sprintf("%064x", i), model.Session{ID: fmt.Sprintf("session-%d", i),
			FormID: "form", SchemaVersion: 1, State: model.StateActive, CreatedAt: now, ExpiresAt: now.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := service.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if store.sessionGets != 0 || schemas.gets != 1 {
		t.Fatalf("active page: session gets=%d schema gets=%d, want 0 and 1", store.sessionGets, schemas.gets)
	}
	schemas.version = 2
	if err := service.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	_, remaining, _, err := store.List(ctx, "forms/sessions", "global", "global", "", nil, 100)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("stale sessions remain: %d, err=%v", len(remaining), err)
	}
}
