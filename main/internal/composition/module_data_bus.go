package composition

import (
	"context"
	"errors"

	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

var errModuleDataScopeUnavailable = errors.New("module data scope is unavailable")

// registerModuleData binds the neutral record descriptor to Core storage in
// the composition root and returns only a scope-bound DataBus client.
func (component *coreComponent) registerModuleData(descriptor contracts.RecordDescriptor) (contracts.RecordDataStore, error) {
	if component == nil || component.runtime == nil || component.dispatcher == nil || descriptor.OwnerID == "" {
		return nil, errModuleDataScopeUnavailable
	}

	coreDescriptor := platform.ModuleDataDescriptor{ModuleID: descriptor.OwnerID, Namespaces: make([]platform.ModuleDataNamespace, 0, len(descriptor.Namespaces))}
	for _, namespace := range descriptor.Namespaces {
		// CDN's record contract carries durable integer revisions. A namespace
		// must explicitly opt into this contract before it can be registered.
		if namespace.Mode != contracts.RecordStoragePersistent {
			return nil, errModuleDataScopeUnavailable
		}
		placement := component.config.NamespacePlacement
		if component.config.NamespacePlacements != nil {
			var ok bool
			placement, ok = component.config.NamespacePlacements[appconfig.NamespaceKey{Module: descriptor.OwnerID, Namespace: namespace.Name}]
			if !ok {
				return nil, errModuleDataScopeUnavailable
			}
		}
		if !placement.Valid() {
			return nil, errModuleDataScopeUnavailable
		}
		converted := platform.ModuleDataNamespace{Placement: placement, Mode: platform.ModuleDataPersistent, Name: namespace.Name, ScopeTypes: append([]string(nil), namespace.ScopeTypes...), Fields: make(map[string]platform.SelectorField, len(namespace.Fields))}
		for field, rule := range namespace.Fields {
			converted.Fields[field] = platform.SelectorField{Type: platform.SelectorType(rule.Type), MaxValues: rule.MaxValues}
		}
		coreDescriptor.Namespaces = append(coreDescriptor.Namespaces, converted)
	}
	store, err := component.runtime.Data().RegisterDataModule(coreDescriptor)
	if err != nil {
		return nil, err
	}
	component.recordStoreMu.Lock()
	if component.recordStores == nil {
		component.recordStores = make(map[string]contracts.RecordDataStore)
	}
	if _, exists := component.recordStores[descriptor.OwnerID]; exists {
		component.recordStoreMu.Unlock()
		return nil, errModuleDataScopeUnavailable
	}
	component.recordStores[descriptor.OwnerID] = coreRecordDataStore{store: store}
	component.recordStoreMu.Unlock()

	settings := component.config.Core.ModuleData
	return contracts.NewRecordDataStore(bus.NewRecordOwnerDispatcher(component.dispatcher, descriptor.OwnerID), contracts.RecordLimits{
		MaxPayloadBytes: settings.MaxPayloadBytes, MaxIndexBytes: settings.MaxIndexBytes, MaxBatchBytes: settings.MaxBatchBytes,
		MaxPageBytes: settings.MaxPageBytes, MaxSelectors: settings.MaxSelectors, MaxSelectorValues: settings.MaxSelectorValues,
		MaxPageSize: settings.MaxPageSize, MaxBatchOperations: settings.MaxBatchOperations,
	})
}

func hasModuleDataConsumers(selected map[string]struct{}) bool {
	for _, moduleID := range []string{"engine.loader", "engine.shop", "engine.website", "engine.content", "engine.forms", "engine.router", "worker.archive", "worker.media"} {
		if _, ok := selected[moduleID]; ok {
			return true
		}
	}
	return false
}

func (component *coreComponent) recordDataStore(_ context.Context, moduleID string) (contracts.RecordDataStore, error) {
	if component == nil || moduleID == "" {
		return nil, errModuleDataScopeUnavailable
	}
	component.recordStoreMu.RLock()
	store := component.recordStores[moduleID]
	component.recordStoreMu.RUnlock()
	if store == nil {
		return nil, errModuleDataScopeUnavailable
	}
	return store, nil
}

// coreRecordDataStore adapts the private Core capability to the neutral
// DataBus DTOs. It is retained only by main's Core operation handler.
type coreRecordDataStore struct{ store *platform.ModuleDataStore }

func (adapter coreRecordDataStore) Get(ctx context.Context, key contracts.RecordKey) (contracts.Record, error) {
	value, err := adapter.store.Get(ctx, coreRecordKey(key))
	return contractRecordResult(value, err)
}

func (adapter coreRecordDataStore) GetExpired(ctx context.Context, key contracts.RecordKey) (contracts.Record, error) {
	value, err := adapter.store.GetExpired(ctx, coreRecordKey(key))
	return contractRecordResult(value, err)
}

func (adapter coreRecordDataStore) Put(ctx context.Context, key contracts.RecordKey, value contracts.RecordValue, revision int64) (contracts.Record, error) {
	token, err := platform.PersistentModuleDataRevision(revision)
	if err != nil {
		return contracts.Record{}, mapCoreRecordError(err)
	}
	result, err := adapter.store.Put(ctx, coreRecordKey(key), coreRecordValue(value), token)
	return contractRecordResult(result, err)
}

func (adapter coreRecordDataStore) Delete(ctx context.Context, key contracts.RecordKey, revision int64) error {
	token, err := platform.PersistentModuleDataRevision(revision)
	if err != nil {
		return contracts.ErrRecordInvalid
	}
	return mapCoreRecordError(adapter.store.Delete(ctx, coreRecordKey(key), token))
}

func (adapter coreRecordDataStore) Batch(ctx context.Context, mutations []contracts.RecordMutation) error {
	converted := make([]platform.ModuleDataMutation, len(mutations))
	for i, mutation := range mutations {
		token, err := platform.PersistentModuleDataRevision(mutation.ExpectedRevision)
		if err != nil {
			return contracts.ErrRecordInvalid
		}
		converted[i] = platform.ModuleDataMutation{Key: coreRecordKey(mutation.Key), ExpectedRevision: token}
		if mutation.Value != nil {
			value := coreRecordValue(*mutation.Value)
			converted[i].Value = &value
		}
	}
	return mapCoreRecordError(adapter.store.Batch(ctx, converted))
}

func (adapter coreRecordDataStore) List(ctx context.Context, namespace, scopeType, scopeID, after string, selectors []contracts.RecordSelector, limit int) ([]contracts.RecordKey, []contracts.Record, string, error) {
	converted := make([]platform.ModuleDataSelector, len(selectors))
	for i, selector := range selectors {
		converted[i] = platform.ModuleDataSelector{Field: selector.Field, Operator: platform.SelectorOperator(selector.Operator), Values: selector.Values}
	}
	keys, values, cursor, err := adapter.store.List(ctx, namespace, scopeType, scopeID, after, converted, limit)
	if err != nil {
		return nil, nil, "", mapCoreRecordError(err)
	}
	records, err := contractRecords(values)
	if err != nil {
		return nil, nil, "", err
	}
	return contractRecordKeys(keys), records, cursor, nil
}

func (adapter coreRecordDataStore) ListExpired(ctx context.Context, namespace, scopeType, scopeID, after string, limit int) ([]contracts.RecordKey, []contracts.Record, string, error) {
	keys, values, cursor, err := adapter.store.ListExpired(ctx, namespace, scopeType, scopeID, after, limit)
	if err != nil {
		return nil, nil, "", mapCoreRecordError(err)
	}
	records, err := contractRecords(values)
	if err != nil {
		return nil, nil, "", err
	}
	return contractRecordKeys(keys), records, cursor, nil
}

func mapCoreRecordError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, platform.ErrModuleDataNotFound):
		return contracts.ErrRecordNotFound
	case errors.Is(err, platform.ErrModuleDataConflict):
		return contracts.ErrRecordConflict
	case errors.Is(err, platform.ErrModuleDataInvalid):
		return contracts.ErrRecordInvalid
	case errors.Is(err, platform.ErrModuleDataLimitExceeded):
		return contracts.ErrRecordLimit
	case errors.Is(err, platform.ErrModuleDataUnavailable):
		return contracts.ErrRecordUnavailable
	default:
		return err
	}
}

func (adapter coreRecordDataStore) MaxPageSize() int     { return adapter.store.MaxPageSize() }
func (adapter coreRecordDataStore) MaxBatchSize() int    { return adapter.store.MaxBatchSize() }
func (adapter coreRecordDataStore) MaxPayloadBytes() int { return adapter.store.MaxPayloadBytes() }
func (adapter coreRecordDataStore) MaxIndexBytes() int   { return adapter.store.MaxIndexBytes() }
func (adapter coreRecordDataStore) MaxBatchBytes() int   { return adapter.store.MaxBatchBytes() }

func coreRecordKey(key contracts.RecordKey) platform.ModuleDataKey {
	return platform.ModuleDataKey{Namespace: key.Namespace, ScopeType: key.ScopeType, ScopeID: key.ScopeID, RecordKey: key.RecordKey}
}

func coreRecordValue(value contracts.RecordValue) platform.ModuleDataValue {
	return platform.ModuleDataValue{Payload: value.Payload, PayloadVersion: value.PayloadVersion, IndexData: value.IndexData, TTL: value.TTL}
}

func contractRecordKeys(keys []platform.ModuleDataKey) []contracts.RecordKey {
	result := make([]contracts.RecordKey, len(keys))
	for i, key := range keys {
		result[i] = contracts.RecordKey{Namespace: key.Namespace, ScopeType: key.ScopeType, ScopeID: key.ScopeID, RecordKey: key.RecordKey}
	}
	return result
}

func contractRecords(values []platform.ModuleDataRecord) ([]contracts.Record, error) {
	result := make([]contracts.Record, len(values))
	for i, value := range values {
		record, err := contractRecordResult(value, nil)
		if err != nil {
			return nil, err
		}
		result[i] = record
	}
	return result, nil
}

// CDN namespaces are persistent. Reject any unexpected process-local token
// before exposing a record through the durable CDN contract.
func contractRecordResult(value platform.ModuleDataRecord, err error) (contracts.Record, error) {
	if err != nil {
		return contracts.Record{}, mapCoreRecordError(err)
	}
	revision, ok := value.Revision.Persistent()
	if !ok || revision <= 0 {
		return contracts.Record{}, contracts.ErrRecordUnavailable
	}
	return contracts.Record{
		Payload: value.Payload, PayloadVersion: value.PayloadVersion, IndexData: value.IndexData,
		Revision: revision, ExpiresAt: value.ExpiresAt, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt,
	}, nil
}

var _ contracts.RecordDataStore = coreRecordDataStore{}
