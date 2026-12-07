package application

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

type shellTestStore struct {
	mu      sync.Mutex
	records map[recorddata.RecordKey]recorddata.Record
	writes  int
}

func newShellTestStore() *shellTestStore {
	return &shellTestStore{records: map[recorddata.RecordKey]recorddata.Record{}}
}

func (s *shellTestStore) Get(_ context.Context, key recorddata.RecordKey) (recorddata.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.records[key]
	if !ok {
		return recorddata.Record{}, recorddata.ErrRecordNotFound
	}
	return value, nil
}

func (s *shellTestStore) List(context.Context, string, string, string, string, []recorddata.RecordSelector, int) ([]recorddata.RecordKey, []recorddata.Record, string, error) {
	return nil, nil, "", nil
}

func (s *shellTestStore) Batch(_ context.Context, mutations []recorddata.RecordMutation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, mutation := range mutations {
		current := s.records[mutation.Key]
		if current.Revision != mutation.ExpectedRevision || mutation.Value == nil {
			return recorddata.ErrRecordConflict
		}
	}
	for _, mutation := range mutations {
		current := s.records[mutation.Key]
		revision := current.Revision + 1
		s.records[mutation.Key] = recorddata.Record{Payload: append(json.RawMessage(nil), mutation.Value.Payload...),
			PayloadVersion: mutation.Value.PayloadVersion, IndexData: append(json.RawMessage(nil), mutation.Value.IndexData...), Revision: revision}
		s.writes++
	}
	return nil
}

func (*shellTestStore) MaxPageSize() int     { return 100 }
func (*shellTestStore) MaxBatchSize() int    { return 16 }
func (*shellTestStore) MaxPayloadBytes() int { return 1 << 20 }

type shellTestAuthority struct{}

func (shellTestAuthority) Authenticate(_ context.Context, credential string) (platform.Session, platform.Principal, error) {
	return platform.Session{Credential: credential}, platform.Principal{ID: "11111111-1111-4111-8111-111111111111", Active: true}, nil
}
func (shellTestAuthority) RequireGroupLevel(_ context.Context, _ platform.Session, groups []string, level platform.AccessLevel) error {
	if len(groups) != 1 || groups[0] != "features" || level > platform.AccessLevelWrite {
		return platform.ErrForbidden
	}
	return nil
}

type shellTestSessions struct{}

func (shellTestSessions) AuthenticateSession(context.Context, string) (platform.Session, platform.Principal, error) {
	return platform.Session{Credential: "session"}, platform.Principal{ID: "11111111-1111-4111-8111-111111111111", Active: true}, nil
}

func newShellTestService(t *testing.T, store *shellTestStore) (*Service, context.Context) {
	t.Helper()
	service, err := NewService(Config{AccessGroup: "features", CoordinatorAccessGroup: "coordinator"}, store, shellTestAuthority{}, shellTestSessions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	return service, ctx
}

func TestDocumentShellStartsAtExplicitRevisionZeroAndSaveCreatesDraftOnly(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	initial, err := service.GetDocumentShell(ctx)
	if err != nil {
		t.Fatal(err)
	}
	standardDigest, _ := documentshell.Digest(documentshell.Standard())
	if initial.DraftRevision != 0 || initial.PublishedRevision != 0 || initial.DraftDigest != standardDigest || initial.PublishedDigest != standardDigest {
		t.Fatalf("initial shell state = %+v", initial)
	}

	configuration := documentshell.Standard()
	configuration.Body = append([]documentshell.BodyNode{{Kind: documentshell.BodyElement, Tag: "header", Children: []documentshell.BodyNode{{Kind: documentshell.BodyText, Text: "Brand"}}}}, configuration.Body...)
	saved, err := service.SaveDocumentShell(ctx, websiteapi.SaveDocumentShellRequest{ExpectedRevision: 0, IdempotencyKey: "shell-save-00000001", Configuration: configuration})
	if err != nil {
		t.Fatal(err)
	}
	if saved.DraftRevision != 1 || saved.PublishedRevision != 0 || saved.PublishedDigest != standardDigest {
		t.Fatalf("save changed the published shell or missed draft revision: %+v", saved)
	}
	loaded, err := service.GetDocumentShell(ctx)
	if err != nil || loaded.DraftRevision != 1 || loaded.DraftDigest != saved.DraftDigest {
		t.Fatalf("load saved shell = %+v, %v", loaded, err)
	}
}

func TestDocumentShellSaveIsCASProtectedAndIdempotent(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	configuration := documentshell.Standard()
	configuration.Body[0].Attributes = map[string]string{"class": "main-content"}
	request := websiteapi.SaveDocumentShellRequest{ExpectedRevision: 0, IdempotencyKey: "shell-save-00000002", Configuration: configuration}
	first, err := service.SaveDocumentShell(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	writes := store.writes
	second, err := service.SaveDocumentShell(ctx, request)
	if err != nil || second.DraftRevision != first.DraftRevision || store.writes != writes {
		t.Fatalf("idempotent retry = %+v, %v; writes %d -> %d", second, err, writes, store.writes)
	}
	request.IdempotencyKey = "shell-save-00000003"
	request.Configuration.Body[0].Attributes = map[string]string{"class": "newer"}
	if _, err := service.SaveDocumentShell(ctx, request); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale draft CAS = %v, want conflict", err)
	}
	if store.writes != writes {
		t.Fatalf("stale CAS wrote records: %d -> %d", writes, store.writes)
	}
}

func TestDocumentShellPublishPinsDraftWithCASAndIsIdempotent(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	configuration := documentshell.Standard()
	configuration.Body = append([]documentshell.BodyNode{{Kind: documentshell.BodyElement, Tag: "header", Children: []documentshell.BodyNode{{Kind: documentshell.BodyText, Text: "Brand"}}}}, configuration.Body...)
	saved, err := service.SaveDocumentShell(ctx, websiteapi.SaveDocumentShellRequest{
		ExpectedRevision: 0, IdempotencyKey: "shell-save-publish-01", Configuration: configuration,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := websiteapi.PublishDocumentShellRequest{
		ExpectedDraftRevision: saved.DraftRevision, ExpectedPublishedRevision: 0, IdempotencyKey: "shell-publish-0001",
	}
	published, err := service.PublishDocumentShell(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if published.DraftRevision != 1 || published.PublishedRevision != 1 || published.PublishedDigest != saved.DraftDigest {
		t.Fatalf("publish did not atomically pin draft revision: %+v", published)
	}
	writes := store.writes
	replayed, err := service.PublishDocumentShell(ctx, request)
	if err != nil || replayed.PublishedRevision != 1 || replayed.PublishedDigest != saved.DraftDigest || store.writes != writes {
		t.Fatalf("publication replay = %+v, %v; writes %d -> %d", replayed, err, writes, store.writes)
	}
	if _, err := service.PublishDocumentShell(ctx, websiteapi.PublishDocumentShellRequest{
		ExpectedDraftRevision: 1, ExpectedPublishedRevision: 0, IdempotencyKey: "shell-publish-stale-01",
	}); !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale published-pointer CAS = %v, want conflict", err)
	}
	if store.writes != writes {
		t.Fatalf("stale publication CAS wrote records: %d -> %d", writes, store.writes)
	}
}

func TestInvalidDocumentShellDoesNotWriteCoreRecords(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	configuration := documentshell.Standard()
	configuration.Body[0].Children = []documentshell.BodyNode{{Kind: documentshell.BodyElement, Tag: "script"}}
	_, err := service.SaveDocumentShell(ctx, websiteapi.SaveDocumentShellRequest{ExpectedRevision: 0, IdempotencyKey: "shell-save-00000004", Configuration: configuration})
	if !errors.Is(err, websiteapi.ErrInvalid) || store.writes != 0 {
		t.Fatalf("invalid shell save = %v, writes=%d", err, store.writes)
	}
}
