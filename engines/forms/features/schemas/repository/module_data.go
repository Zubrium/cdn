package repository

import recorddata "github.com/Zubrium/cdn/pkg/contracts"

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/Zubrium/cdn/engines/forms/features/schemas/model"
	schemapkg "github.com/Zubrium/cdn/engines/forms/features/schemas/pkg"
	"math"
)

const (
	namespace = "forms/schemas"
	scopeType = "global"
	scopeID   = "global"
)

type Store interface {
	Get(context.Context, recorddata.RecordKey) (recorddata.Record, error)
	Put(context.Context, recorddata.RecordKey, recorddata.RecordValue, int64) (recorddata.Record, error)
	Batch(context.Context, []recorddata.RecordMutation) error
	List(context.Context, string, string, string, string, []recorddata.RecordSelector, int) ([]recorddata.RecordKey, []recorddata.Record, string, error)
	MaxPageSize() int
	MaxBatchSize() int
	MaxPayloadBytes() int
	MaxIndexBytes() int
	MaxBatchBytes() int
}

type Repository struct{ store Store }

func New(store Store) (*Repository, error) {
	if store == nil || store.MaxPageSize() < 1 || store.MaxPayloadBytes() < 1 || store.MaxIndexBytes() < 1 ||
		store.MaxBatchSize() < 2 || store.MaxBatchBytes() < 1 {
		return nil, recorddata.ErrRecordUnavailable
	}
	return &Repository{store: store}, nil
}

func KeyForFormKey(value string) string {
	return "schema-key:" + base64.RawURLEncoding.EncodeToString([]byte(value))
}

func KeyForSchemaID(value string) string {
	return "schema-id:" + value
}

func (repo *Repository) GetByKey(ctx context.Context, formKey string) (model.StoredSchema, error) {
	indexRecord, err := repo.store.Get(ctx, dataKey(KeyForFormKey(formKey)))
	if err != nil {
		return model.StoredSchema{}, err
	}
	index, err := decodeKeyIndex(indexRecord)
	if err != nil {
		return model.StoredSchema{}, err
	}
	stored, err := repo.GetByID(ctx, index.ID)
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return model.StoredSchema{}, recorddata.ErrRecordUnavailable
		}
		return model.StoredSchema{}, err
	}
	if stored.Schema.Key != formKey {
		return model.StoredSchema{}, recorddata.ErrRecordUnavailable
	}
	return stored, nil
}

func (repo *Repository) GetByID(ctx context.Context, id string) (model.StoredSchema, error) {
	key := dataKey(KeyForSchemaID(id))
	record, err := repo.store.Get(ctx, key)
	if err != nil {
		return model.StoredSchema{}, err
	}
	schema, err := decode(record)
	if err != nil {
		return model.StoredSchema{}, err
	}
	if schema.ID != id {
		return model.StoredSchema{}, recorddata.ErrRecordUnavailable
	}
	return model.StoredSchema{Schema: schema, Revision: record.Revision, RecordKey: key.RecordKey}, nil
}

func (repo *Repository) Create(ctx context.Context, schema model.Schema) (int64, error) {
	value, err := encode(schema)
	if err != nil {
		return 0, err
	}
	keyIndex, err := encodeKeyIndex(schema)
	if err != nil {
		return 0, err
	}
	if repo.store.MaxBatchSize() < 2 || batchPayloadBytes(value, keyIndex) > repo.store.MaxBatchBytes() {
		return 0, recorddata.ErrRecordLimit
	}
	if err := repo.store.Batch(ctx, []recorddata.RecordMutation{
		{Key: dataKey(KeyForSchemaID(schema.ID)), ExpectedRevision: 0, Value: &value},
		{Key: dataKey(KeyForFormKey(schema.Key)), ExpectedRevision: 0, Value: &keyIndex},
	}); err != nil {
		return 0, err
	}
	return repo.revisionAfterBatch(ctx, schema)
}

func (repo *Repository) Update(ctx context.Context, oldRecordKey string, schema model.Schema, expectedRevision int64) (int64, error) {
	if expectedRevision < 1 || expectedRevision == math.MaxInt64 || oldRecordKey != KeyForSchemaID(schema.ID) {
		return 0, recorddata.ErrRecordInvalid
	}
	value, err := encode(schema)
	if err != nil {
		return 0, err
	}
	schemaKey := dataKey(KeyForSchemaID(schema.ID))
	current, err := repo.store.Get(ctx, schemaKey)
	if err != nil {
		return 0, err
	}
	currentSchema, err := decode(current)
	if err != nil {
		return 0, err
	}
	if currentSchema.ID != schema.ID || currentSchema.Key == "" {
		return 0, recorddata.ErrRecordUnavailable
	}
	oldIndexKey := dataKey(KeyForFormKey(currentSchema.Key))
	oldIndex, err := repo.store.Get(ctx, oldIndexKey)
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return 0, recorddata.ErrRecordUnavailable
		}
		return 0, err
	}
	oldIndexValue, err := decodeKeyIndex(oldIndex)
	if err != nil || oldIndexValue.ID != schema.ID {
		return 0, recorddata.ErrRecordUnavailable
	}
	if currentSchema.Key == schema.Key {
		updated, err := repo.store.Put(ctx, schemaKey, value, expectedRevision)
		if err != nil {
			return 0, err
		}
		return updated.Revision, nil
	}
	keyIndex, err := encodeKeyIndex(schema)
	if err != nil {
		return 0, err
	}
	newIndexKey := dataKey(KeyForFormKey(schema.Key))
	if repo.store.MaxBatchSize() < 3 || batchPayloadBytes(value, keyIndex) > repo.store.MaxBatchBytes() {
		return 0, recorddata.ErrRecordLimit
	}
	mutations := []recorddata.RecordMutation{
		{Key: oldIndexKey, ExpectedRevision: oldIndex.Revision},
		{Key: newIndexKey, ExpectedRevision: 0, Value: &keyIndex},
		{Key: schemaKey, ExpectedRevision: expectedRevision, Value: &value},
	}
	if err := repo.store.Batch(ctx, mutations); err != nil {
		return 0, err
	}
	return repo.revisionAfterBatch(ctx, schema)
}

// Core assigns opaque revisions to every batch mutation independently. A
// newer schema version observed here belongs to another save.
func (repo *Repository) revisionAfterBatch(ctx context.Context, submitted model.Schema) (int64, error) {
	stored, err := repo.GetByID(ctx, submitted.ID)
	if err != nil {
		return 0, err
	}
	if stored.Schema.Version != submitted.Version || stored.Schema.Key != submitted.Key {
		return 0, recorddata.ErrRecordConflict
	}
	if stored.Revision < 1 {
		return 0, recorddata.ErrRecordUnavailable
	}
	return stored.Revision, nil
}

func (repo *Repository) List(ctx context.Context, after string, limit int) ([]model.StoredSchema, string, error) {
	keys, records, next, err := repo.store.List(ctx, namespace, scopeType, scopeID, after, []recorddata.RecordSelector{{
		Field: "record_type", Operator: recorddata.RecordSelectorEqual, Values: []any{"schema"},
	}}, limit)
	if err != nil {
		return nil, "", err
	}
	if len(keys) != len(records) {
		return nil, "", recorddata.ErrRecordUnavailable
	}
	items := make([]model.StoredSchema, 0, len(records))
	for index, record := range records {
		schema, err := decode(record)
		if err != nil {
			return nil, "", err
		}
		items = append(items, model.StoredSchema{Schema: schema, Revision: record.Revision, RecordKey: keys[index].RecordKey})
	}
	return items, next, nil
}

func dataKey(recordKey string) recorddata.RecordKey {
	return recorddata.RecordKey{Namespace: namespace, ScopeType: scopeType, ScopeID: scopeID, RecordKey: recordKey}
}

func encode(schema model.Schema) (recorddata.RecordValue, error) {
	payload, err := json.Marshal(schemapkg.PayloadV2{ID: schema.ID, Key: schema.Key, Version: schema.Version, Fields: schema.Fields})
	if err != nil {
		return recorddata.RecordValue{}, recorddata.ErrRecordInvalid
	}
	index, err := json.Marshal(map[string]any{"record_type": "schema", "form_id": schema.ID, "form_key": schema.Key, "revision": schema.Version})
	if err != nil {
		return recorddata.RecordValue{}, recorddata.ErrRecordInvalid
	}
	return recorddata.RecordValue{Payload: payload, PayloadVersion: schemapkg.PayloadVersion, IndexData: index}, nil
}

func encodeKeyIndex(schema model.Schema) (recorddata.RecordValue, error) {
	payload, err := json.Marshal(schemapkg.KeyIndexV2{ID: schema.ID})
	if err != nil {
		return recorddata.RecordValue{}, recorddata.ErrRecordInvalid
	}
	index, err := json.Marshal(map[string]any{"record_type": "schema_key", "form_id": schema.ID, "form_key": schema.Key})
	if err != nil {
		return recorddata.RecordValue{}, recorddata.ErrRecordInvalid
	}
	return recorddata.RecordValue{Payload: payload, PayloadVersion: schemapkg.PayloadVersion, IndexData: index}, nil
}

func decodeKeyIndex(record recorddata.Record) (schemapkg.KeyIndexV2, error) {
	var index schemapkg.KeyIndexV2
	if record.PayloadVersion != schemapkg.PayloadVersion {
		return index, recorddata.ErrRecordUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(record.Payload))
	if err := decoder.Decode(&index); err != nil || index.ID == "" {
		return schemapkg.KeyIndexV2{}, recorddata.ErrRecordUnavailable
	}
	return index, nil
}

func batchPayloadBytes(values ...recorddata.RecordValue) int {
	total := 0
	for _, value := range values {
		total += len(value.Payload) + len(value.IndexData)
	}
	return total
}

func decode(record recorddata.Record) (model.Schema, error) {
	if record.PayloadVersion != schemapkg.PayloadVersion {
		return model.Schema{}, recorddata.ErrRecordUnavailable
	}
	var payload schemapkg.PayloadV2
	decoder := json.NewDecoder(bytes.NewReader(record.Payload))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil || payload.ID == "" || payload.Key == "" || payload.Version < 1 || payload.Fields == nil {
		return model.Schema{}, recorddata.ErrRecordUnavailable
	}
	return model.Schema{ID: payload.ID, Key: payload.Key, Version: payload.Version, Fields: payload.Fields}, nil
}
