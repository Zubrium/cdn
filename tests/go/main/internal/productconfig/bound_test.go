package productconfig

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type bindingStore struct {
	contracts.RecordDataStore
	row contracts.Record
}

func (s *bindingStore) Get(context.Context, contracts.RecordKey) (contracts.Record, error) {
	if s.row.Revision == 0 {
		return contracts.Record{}, contracts.ErrRecordNotFound
	}
	return s.row, nil
}
func (s *bindingStore) Put(_ context.Context, _ contracts.RecordKey, v contracts.RecordValue, revision int64) (contracts.Record, error) {
	if revision != s.row.Revision {
		return contracts.Record{}, contracts.ErrRecordConflict
	}
	s.row = contracts.Record{Payload: append(json.RawMessage(nil), v.Payload...), PayloadVersion: v.PayloadVersion, Revision: revision + 1}
	return s.row, nil
}
func (s *bindingStore) Delete(_ context.Context, _ contracts.RecordKey, revision int64) error {
	if revision != s.row.Revision {
		return contracts.ErrRecordConflict
	}
	s.row = contracts.Record{}
	return nil
}

type boundFake struct {
	creates, updates int
	lose, reject     bool
	ids              map[string]string
}

func (f *boundFake) ReadID(_ context.Context, id string) (core.ConfigurationActual, error) {
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"name": "test"}, Outputs: map[string]any{"id": id}}, nil
}
func (f *boundFake) Create(_ context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	f.creates++
	if f.reject {
		return "", nil, core.ErrConfigurationRejected
	}
	if f.ids == nil {
		f.ids = map[string]string{}
	}
	id := f.ids[c.OperationID]
	if id == "" {
		id = "native-id"
		f.ids[c.OperationID] = id
	}
	if f.lose {
		f.lose = false
		return "", nil, errors.New("response lost")
	}
	return id, map[string]any{"id": id}, nil
}
func (f *boundFake) Update(_ context.Context, _ string, _ core.ConfigurationChange) (map[string]any, error) {
	f.updates++
	return nil, errors.New("unknown update")
}
func TestBoundRecoveryAndConflict(t *testing.T) {
	ctx := context.Background()
	store := &bindingStore{}
	driver := &boundFake{lose: true}
	h := &Bound{Store: store, Driver: driver}
	c := core.ConfigurationChange{Address: "page.example", OperationID: "operation-1", Action: "create", Desired: map[string]any{"name": "test"}}
	if _, err := h.Apply(ctx, c); err == nil {
		t.Fatal("lost response accepted")
	}
	if _, err := h.Read(ctx, "", c.Address); !errors.Is(err, contracts.ErrRecordUnavailable) {
		t.Fatal(err)
	}
	if _, err := h.Apply(ctx, c); !errors.Is(err, core.ErrConfigurationRejected) {
		t.Fatal(err)
	}
	unknown, err := h.Reconcile(ctx, "", c.Address, "other-operation")
	if err != nil || unknown.Status != "unknown" || driver.creates != 1 {
		t.Fatal(unknown, err)
	}
	result, err := h.Reconcile(ctx, "", c.Address, c.OperationID)
	if err != nil || result.Status != "succeeded" || result.Outputs["id"] != "native-id" || len(driver.ids) != 1 {
		t.Fatal(result, err)
	}
	actual, err := h.Read(ctx, "", c.Address)
	if err != nil || !actual.Exists {
		t.Fatal(actual, err)
	}
	c.Action = "update"
	c.OperationID = "operation-2"
	c.Actual = actual
	if _, err = h.Apply(ctx, c); err == nil {
		t.Fatal("uncertain update accepted")
	}
	result, err = h.Reconcile(ctx, "", c.Address, c.OperationID)
	if err != nil || result.Status != "unknown" || driver.updates != 1 {
		t.Fatal(result, err)
	}
}
func TestBoundRejectedCreateReleasesBinding(t *testing.T) {
	h := &Bound{Store: &bindingStore{}, Driver: &boundFake{reject: true}}
	_, err := h.Apply(context.Background(), core.ConfigurationChange{Address: "page.example", OperationID: "op", Action: "create"})
	if !errors.Is(err, core.ErrConfigurationRejected) {
		t.Fatal(err)
	}
	actual, err := h.Read(context.Background(), "", "page.example")
	if err != nil || !reflect.DeepEqual(actual, core.ConfigurationActual{}) {
		t.Fatal(actual, err)
	}
}
