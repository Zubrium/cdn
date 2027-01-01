package composition

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
)

type publicationTriggerStore struct {
	contracts.RecordDataStore
	mutations []contracts.RecordMutation
}

func (store *publicationTriggerStore) Get(context.Context, contracts.RecordKey) (contracts.Record, error) {
	return contracts.Record{}, contracts.ErrRecordNotFound
}

func (store *publicationTriggerStore) Batch(_ context.Context, mutations []contracts.RecordMutation) error {
	store.mutations = mutations
	return contracts.ErrRecordInvalid
}

func TestPublicationTriggerDoesNotRequireFirstTargetToResolve(t *testing.T) {
	store := &publicationTriggerStore{}
	service, err := publication.NewService(publication.Config{
		Store: store, MaxAttempts: 1,
		Targets: []publication.Target{
			{RouteID: "11111111-1111-4111-8111-111111111111", PageSnapshotID: "22222222-2222-4222-8222-222222222222", Locale: "en-US"},
			{RouteID: "33333333-3333-4333-8333-333333333333", PageSnapshotID: "44444444-4444-4444-8444-444444444444", Locale: "en-US"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	component := &publicationComponent{service: service}
	request := contracts.PublicationPublishRequest{Locale: "en-US", ContentPublicationRevision: 7,
		SystemModelRevision: 3, IdempotencyKey: "content-publication-test-7"}
	if _, err := component.publish(context.Background(), request); !errors.Is(err, bus.ErrInvalidModuleIdentity) {
		t.Fatalf("unscoped request: %v", err)
	}
	// The production dispatcher supplies the module identity. Registering the
	// operation exercises the same scoped dispatch boundary.
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 1}, contracts.PublicationPublishOperation().Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, contracts.PublicationPublishOperation(), component.publish); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	_, err = contracts.Call(context.Background(), bus.NewModuleDispatcher(dispatcher, publicationCaller),
		contracts.PublicationPublishOperation(), request)
	if !errors.Is(err, contracts.ErrRecordInvalid) || len(store.mutations) != 3 {
		t.Fatalf("trigger did not create independent target mutations: %v, %d", err, len(store.mutations))
	}
	var run struct {
		ContentRevision int64 `json:"content_publication_revision"`
		SystemRevision  int64 `json:"system_model_revision"`
	}
	if err := json.Unmarshal(store.mutations[0].Value.Payload, &run); err != nil || run.ContentRevision != 7 || run.SystemRevision != 3 {
		t.Fatalf("publication pins: %+v, %v", run, err)
	}
}
