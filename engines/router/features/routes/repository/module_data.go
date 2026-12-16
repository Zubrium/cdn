// Package repository adapts Router route records to Core's module-scoped
// record capability. It has no database or storage access of its own.
package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zubrium/cdn/engines/router/features/routes/model"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	routeNamespace = "router/routes"
	dataVersion    = 1
	routeScope     = "global"
	routeSetKey    = "state:route-set"
)

var (
	ErrNotFound    = errors.New("Router route not found")
	ErrConflict    = errors.New("Router route revision or key conflict")
	ErrUnavailable = errors.New("Router route storage unavailable")
	ErrInvalid     = errors.New("invalid Router route storage data")
	ErrLimit       = errors.New("Router route operation exceeds the configured atomic batch limit")
)

type ModuleDataStore interface {
	Get(context.Context, recorddata.RecordKey) (recorddata.Record, error)
	Put(context.Context, recorddata.RecordKey, recorddata.RecordValue, int64) (recorddata.Record, error)
	Delete(context.Context, recorddata.RecordKey, int64) error
	Batch(context.Context, []recorddata.RecordMutation) error
	List(context.Context, string, string, string, string, []recorddata.RecordSelector, int) ([]recorddata.RecordKey, []recorddata.Record, string, error)
	MaxPageSize() int
	MaxBatchSize() int
}

type LocaleTargetUpdate struct {
	Locale                 string
	ArtifactManifestFileID string
	ExpectedRouteRevision  int64
	ExpectedRevision       int64
	IdempotencyKey         string
}

type Repository interface {
	Create(context.Context, model.Route, string, string) (model.Route, error)
	GetByID(context.Context, string) (model.Route, error)
	List(context.Context, string, int) ([]model.Route, string, error)
	FindMatch(context.Context, string) (model.Route, error)
	ReplaceTarget(context.Context, string, model.Target, int64, time.Time) (model.Route, error)
	ReplaceLocaleTarget(context.Context, string, LocaleTargetUpdate, time.Time) (model.Route, error)
	Delete(context.Context, string, int64) error
	PreviewRouteCleanup(context.Context) (RouteCleanupPreview, error)
	ClearRouteData(context.Context, string) (RouteCleanupResult, error)
}

type RouteCleanupPreview struct {
	Token                   string
	RouteCount              int
	IdempotencyReceiptCount int
	MaxAtomicRecords        int
}

type RouteCleanupResult struct {
	RouteCount                   int
	IdempotencyReceiptCount      int
	RemainingRouteCount          int
	RemainingIdempotencyReceipts int
	NextToken                    string
	Complete                     bool
}

type ModuleDataRepository struct {
	data ModuleDataStore
}

func NewModuleDataRepository(data ModuleDataStore) (*ModuleDataRepository, error) {
	if isNil(data) {
		return nil, ErrUnavailable
	}
	return &ModuleDataRepository{data: data}, nil
}

type routePayload struct {
	Kind  string      `json:"kind"`
	Route model.Route `json:"route"`
}

type idempotencyPayload struct {
	Kind        string `json:"kind"`
	Fingerprint string `json:"fingerprint"`
	RouteKey    string `json:"route_key"`
	RouteID     string `json:"route_id"`
}

type routeSetPayload struct {
	Kind       string `json:"kind"`
	Generation uint64 `json:"generation"`
}

type routeSetState struct {
	Generation uint64
	Revision   int64
}

type routeCleanupEntry struct {
	Key      recorddata.RecordKey `json:"key"`
	Revision int64                `json:"revision"`
	Kind     string               `json:"kind"`
}

type routeCleanupSnapshot struct {
	State    routeSetState
	Entries  []routeCleanupEntry
	Routes   int
	Receipts int
	Token    string
}

func (repository *ModuleDataRepository) Create(ctx context.Context, route model.Route, idempotencyKey, fingerprint string) (model.Route, error) {
	if repository == nil || repository.data == nil || ctx == nil || route.ID == "" || idempotencyKey == "" || fingerprint == "" {
		return model.Route{}, ErrInvalid
	}
	if route.Revision != 1 || route.ValidateForStorage() != nil {
		return model.Route{}, ErrInvalid
	}
	routeKey := routeRecordKey(route.Path)
	idemKey := idempotencyRecordKey(idempotencyKey)
	idemEncoded, err := json.Marshal(idempotencyPayload{Kind: "idempotency", Fingerprint: fingerprint, RouteKey: routeKey, RouteID: route.ID})
	if err != nil {
		return model.Route{}, ErrInvalid
	}
	routeValue, err := encodeRoute(route)
	if err != nil {
		return model.Route{}, err
	}
	idemIndex, _ := json.Marshal(map[string]any{"record_type": "idempotency"})
	if repository.data.MaxBatchSize() < 3 {
		return model.Route{}, ErrLimit
	}
	for attempt := 0; attempt < 16; attempt++ {
		if prior, readErr := repository.readIdempotency(ctx, idemKey); readErr == nil {
			if prior.Fingerprint != fingerprint || prior.RouteKey != routeKey {
				return model.Route{}, ErrConflict
			}
			return repository.GetByID(ctx, prior.RouteID)
		} else if !errors.Is(readErr, ErrNotFound) {
			return model.Route{}, readErr
		}
		state, readErr := repository.readRouteSet(ctx)
		if readErr != nil {
			return model.Route{}, readErr
		}
		setValue, err := encodeRouteSet(state.Generation)
		if err != nil {
			return model.Route{}, err
		}
		mutations := []recorddata.RecordMutation{
			{Key: dataKey(routeKey), ExpectedRevision: 0, Value: routeValue},
			{Key: dataKey(idemKey), ExpectedRevision: 0, Value: &recorddata.RecordValue{Payload: idemEncoded, PayloadVersion: dataVersion, IndexData: idemIndex}},
			{Key: dataKey(routeSetKey), ExpectedRevision: state.Revision, Value: setValue},
		}
		if err := repository.data.Batch(ctx, mutations); err == nil {
			return route, nil
		} else if !errors.Is(err, recorddata.ErrRecordConflict) {
			return model.Route{}, mapDataError(err)
		}
		if prior, readErr := repository.readIdempotency(ctx, idemKey); readErr == nil {
			if prior.Fingerprint != fingerprint || prior.RouteKey != routeKey {
				return model.Route{}, ErrConflict
			}
			return repository.GetByID(ctx, prior.RouteID)
		} else if !errors.Is(readErr, ErrNotFound) {
			return model.Route{}, readErr
		}
		if _, readErr := repository.data.Get(ctx, dataKey(routeKey)); readErr == nil {
			return model.Route{}, ErrConflict
		} else if !errors.Is(readErr, recorddata.ErrRecordNotFound) {
			return model.Route{}, mapDataError(readErr)
		}
		if err := ctx.Err(); err != nil {
			return model.Route{}, err
		}
	}
	return model.Route{}, ErrConflict
}

func (repository *ModuleDataRepository) PreviewRouteCleanup(ctx context.Context) (RouteCleanupPreview, error) {
	if repository == nil || repository.data == nil || ctx == nil || repository.data.MaxPageSize() < 1 || repository.data.MaxBatchSize() < 1 {
		return RouteCleanupPreview{}, ErrInvalid
	}
	snapshot, err := repository.routeCleanupSnapshot(ctx)
	if err != nil {
		return RouteCleanupPreview{}, err
	}
	return RouteCleanupPreview{
		Token: snapshot.Token, RouteCount: snapshot.Routes,
		IdempotencyReceiptCount: snapshot.Receipts, MaxAtomicRecords: repository.data.MaxBatchSize() - 1,
	}, nil
}

// ClearRouteData removes the complete observed route set and its idempotency
// receipts in one Core batch. The revisioned route-set record fences route
// creation between inventory and commit. Startup never invokes this operation.
func (repository *ModuleDataRepository) ClearRouteData(ctx context.Context, expectedToken string) (RouteCleanupResult, error) {
	if repository == nil || repository.data == nil || ctx == nil || !validCleanupToken(expectedToken) {
		return RouteCleanupResult{}, ErrInvalid
	}
	snapshot, err := repository.routeCleanupSnapshot(ctx)
	if err != nil {
		return RouteCleanupResult{}, err
	}
	if snapshot.Token != expectedToken {
		if len(snapshot.Entries) == 0 {
			return RouteCleanupResult{Complete: true, NextToken: snapshot.Token}, nil
		}
		return RouteCleanupResult{}, ErrConflict
	}
	maxDeletes := repository.data.MaxBatchSize() - 1
	if maxDeletes < 1 && len(snapshot.Entries) > 0 {
		return RouteCleanupResult{}, ErrLimit
	}
	if snapshot.State.Revision == math.MaxInt64 {
		return RouteCleanupResult{}, ErrLimit
	}
	setValue, err := encodeRouteSet(snapshot.State.Generation)
	if err != nil {
		return RouteCleanupResult{}, err
	}
	deleteCount := min(maxDeletes, len(snapshot.Entries))
	selected := snapshot.Entries[:deleteCount]
	remaining := snapshot.Entries[deleteCount:]
	mutations := make([]recorddata.RecordMutation, 0, deleteCount+1)
	removedRoutes, removedReceipts := 0, 0
	for _, entry := range selected {
		mutations = append(mutations, recorddata.RecordMutation{Key: entry.Key, ExpectedRevision: entry.Revision})
		if entry.Kind == "route" {
			removedRoutes++
		} else {
			removedReceipts++
		}
	}
	mutations = append(mutations, recorddata.RecordMutation{
		Key: dataKey(routeSetKey), ExpectedRevision: snapshot.State.Revision, Value: setValue,
	})
	if err := repository.data.Batch(ctx, mutations); err != nil {
		return RouteCleanupResult{}, mapDataError(err)
	}
	nextState := routeSetState{Generation: snapshot.State.Generation + 1, Revision: snapshot.State.Revision + 1}
	remainingRoutes, remainingReceipts := 0, 0
	for _, entry := range remaining {
		if entry.Kind == "route" {
			remainingRoutes++
		} else {
			remainingReceipts++
		}
	}
	nextToken, err := routeCleanupToken(nextState, remaining)
	if err != nil {
		return RouteCleanupResult{}, err
	}
	return RouteCleanupResult{
		RouteCount: removedRoutes, IdempotencyReceiptCount: removedReceipts,
		RemainingRouteCount: remainingRoutes, RemainingIdempotencyReceipts: remainingReceipts,
		NextToken: nextToken, Complete: len(remaining) == 0,
	}, nil
}

func (repository *ModuleDataRepository) routeCleanupSnapshot(ctx context.Context) (routeCleanupSnapshot, error) {
	before, err := repository.readRouteSet(ctx)
	if err != nil {
		return routeCleanupSnapshot{}, err
	}
	routes, err := repository.listCleanupRecords(ctx, "route")
	if err != nil {
		return routeCleanupSnapshot{}, err
	}
	receipts, err := repository.listCleanupRecords(ctx, "idempotency")
	if err != nil {
		return routeCleanupSnapshot{}, err
	}
	after, err := repository.readRouteSet(ctx)
	if err != nil {
		return routeCleanupSnapshot{}, err
	}
	if before != after {
		return routeCleanupSnapshot{}, ErrConflict
	}
	entries := append(routes, receipts...)
	sort.Slice(entries, func(i, j int) bool {
		left, right := entries[i].Key, entries[j].Key
		if left.Namespace != right.Namespace {
			return left.Namespace < right.Namespace
		}
		if left.ScopeType != right.ScopeType {
			return left.ScopeType < right.ScopeType
		}
		if left.ScopeID != right.ScopeID {
			return left.ScopeID < right.ScopeID
		}
		return left.RecordKey < right.RecordKey
	})
	token, err := routeCleanupToken(before, entries)
	if err != nil {
		return routeCleanupSnapshot{}, err
	}
	return routeCleanupSnapshot{
		State: before, Entries: entries, Routes: len(routes), Receipts: len(receipts), Token: token,
	}, nil
}

func routeCleanupToken(state routeSetState, entries []routeCleanupEntry) (string, error) {
	encoded, err := json.Marshal(struct {
		State   routeSetState       `json:"state"`
		Entries []routeCleanupEntry `json:"entries"`
	}{State: state, Entries: entries})
	if err != nil {
		return "", ErrInvalid
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func (repository *ModuleDataRepository) listCleanupRecords(ctx context.Context, recordType string) ([]routeCleanupEntry, error) {
	if recordType != "route" && recordType != "idempotency" {
		return nil, ErrInvalid
	}
	limit := repository.data.MaxPageSize()
	if limit < 1 {
		return nil, ErrUnavailable
	}
	selector := []recorddata.RecordSelector{{Field: "record_type", Operator: recorddata.RecordSelectorEqual, Values: []any{recordType}}}
	cursor := ""
	entries := make([]routeCleanupEntry, 0)
	for {
		keys, records, next, err := repository.data.List(ctx, routeNamespace, routeScope, routeScope, cursor, selector, limit)
		if err != nil {
			return nil, mapDataError(err)
		}
		if len(keys) != len(records) || (next != "" && (next == cursor || len(keys) == 0)) {
			return nil, ErrInvalid
		}
		for index, record := range records {
			if record.Revision < 1 || keys[index].Namespace != routeNamespace || keys[index].ScopeType != routeScope || keys[index].ScopeID != routeScope {
				return nil, ErrInvalid
			}
			if recordType == "route" {
				if err := validateCleanupRouteRecord(keys[index], record); err != nil {
					return nil, err
				}
			} else if err := validateCleanupReceiptRecord(keys[index], record); err != nil {
				return nil, err
			}
			entries = append(entries, routeCleanupEntry{Key: keys[index], Revision: record.Revision, Kind: recordType})
		}
		if next == "" {
			return entries, nil
		}
		cursor = next
	}
}

func validateCleanupRouteRecord(key recorddata.RecordKey, record recorddata.Record) error {
	route, decodeErr := decodeRoute(record)
	if decodeErr != nil && !errors.Is(decodeErr, errLegacyFileRoute) && !errors.Is(decodeErr, errLegacyHostRoute) {
		return ErrInvalid
	}
	var index struct {
		RecordType string `json:"record_type"`
		RouteID    string `json:"route_id"`
		Host       string `json:"host"`
		Path       string `json:"path"`
		State      string `json:"state"`
	}
	if json.Unmarshal(record.IndexData, &index) != nil || index.RecordType != "route" || index.RouteID != route.ID ||
		index.Path != route.Path || index.State != route.State || route.ID == "" {
		return ErrInvalid
	}
	expected := routeRecordKey(route.Path)
	if index.Host != "" {
		expected = legacyHostRouteRecordKey(index.Host, route.Path)
	}
	if key != dataKey(expected) {
		return ErrInvalid
	}
	return nil
}

func validateCleanupReceiptRecord(key recorddata.RecordKey, record recorddata.Record) error {
	if !strings.HasPrefix(key.RecordKey, "idem:") || len(key.RecordKey) != len("idem:")+sha256.Size*2 {
		return ErrInvalid
	}
	var index struct {
		RecordType string `json:"record_type"`
	}
	var payload idempotencyPayload
	if json.Unmarshal(record.IndexData, &index) != nil || index.RecordType != "idempotency" || record.PayloadVersion != dataVersion ||
		json.Unmarshal(record.Payload, &payload) != nil || payload.Kind != "idempotency" || payload.Fingerprint == "" ||
		payload.RouteKey == "" || payload.RouteID == "" {
		return ErrInvalid
	}
	return nil
}

func (repository *ModuleDataRepository) readRouteSet(ctx context.Context) (routeSetState, error) {
	record, err := repository.data.Get(ctx, dataKey(routeSetKey))
	if errors.Is(err, recorddata.ErrRecordNotFound) {
		return routeSetState{}, nil
	}
	if err != nil {
		return routeSetState{}, mapDataError(err)
	}
	var index struct {
		RecordType string `json:"record_type"`
	}
	var payload routeSetPayload
	if record.Revision < 1 || record.PayloadVersion != dataVersion || json.Unmarshal(record.IndexData, &index) != nil ||
		index.RecordType != "route-set" || json.Unmarshal(record.Payload, &payload) != nil ||
		payload.Kind != "route-set" || payload.Generation < 1 {
		return routeSetState{}, ErrInvalid
	}
	return routeSetState{Generation: payload.Generation, Revision: record.Revision}, nil
}

func encodeRouteSet(generation uint64) (*recorddata.RecordValue, error) {
	if generation == math.MaxUint64 {
		return nil, ErrLimit
	}
	payload, err := json.Marshal(routeSetPayload{Kind: "route-set", Generation: generation + 1})
	if err != nil {
		return nil, ErrInvalid
	}
	index, err := json.Marshal(map[string]any{"record_type": "route-set"})
	if err != nil {
		return nil, ErrInvalid
	}
	return &recorddata.RecordValue{Payload: payload, PayloadVersion: dataVersion, IndexData: index}, nil
}

func validCleanupToken(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}

func (repository *ModuleDataRepository) GetByID(ctx context.Context, id string) (model.Route, error) {
	if repository == nil || repository.data == nil || ctx == nil || id == "" {
		return model.Route{}, ErrInvalid
	}
	_, _, route, err := repository.findRecord(ctx, id)
	if errors.Is(err, errLegacyFileRoute) || errors.Is(err, errLegacyHostRoute) {
		return model.Route{}, ErrNotFound
	}
	return route, err
}

func (repository *ModuleDataRepository) List(ctx context.Context, cursor string, limit int) ([]model.Route, string, error) {
	if repository == nil || repository.data == nil || ctx == nil || limit < 1 || len(cursor) > 256 {
		return nil, "", ErrInvalid
	}
	selectors := []recorddata.RecordSelector{{Field: "record_type", Operator: recorddata.RecordSelectorEqual, Values: []any{"route"}}}
	keys, records, next, err := repository.data.List(ctx, routeNamespace, routeScope, routeScope, cursor, selectors, limit)
	if err != nil {
		return nil, "", mapDataError(err)
	}
	if len(keys) != len(records) {
		return nil, "", ErrInvalid
	}
	items := make([]model.Route, 0, len(records))
	for _, record := range records {
		route, err := decodeRoute(record)
		if errors.Is(err, errLegacyFileRoute) {
			continue
		}
		if err != nil {
			return nil, "", ErrInvalid
		}
		items = append(items, route)
	}
	return items, next, nil
}

func (repository *ModuleDataRepository) FindMatch(ctx context.Context, path string) (model.Route, error) {
	if repository == nil || repository.data == nil || ctx == nil || path == "" {
		return model.Route{}, ErrInvalid
	}
	prefixes, err := model.PathPrefixes(path)
	if err != nil {
		return model.Route{}, ErrInvalid
	}
	pageSize := repository.data.MaxPageSize()
	if pageSize < 1 {
		return model.Route{}, ErrUnavailable
	}
	pathValues := make([]any, len(prefixes))
	for index, prefix := range prefixes {
		pathValues[index] = prefix
	}
	selectors := []recorddata.RecordSelector{
		{Field: "record_type", Operator: recorddata.RecordSelectorEqual, Values: []any{"route"}},
		{Field: "path", Operator: recorddata.RecordSelectorIn, Values: pathValues},
	}
	cursor := ""
	var best model.Route
	for {
		keys, records, next, err := repository.data.List(ctx, routeNamespace, routeScope, routeScope, cursor, selectors, pageSize)
		if err != nil {
			return model.Route{}, mapDataError(err)
		}
		if len(keys) != len(records) {
			return model.Route{}, ErrInvalid
		}
		for _, record := range records {
			route, err := decodeRoute(record)
			if errors.Is(err, errLegacyFileRoute) || errors.Is(err, errLegacyHostRoute) {
				continue
			}
			if err != nil {
				return model.Route{}, ErrInvalid
			}
			// The path selector is a prefix filter: sibling routes with an exact
			// path that is a prefix of the request are valid records and must be
			// skipped instead of failing the whole lookup.
			if !model.PathMatches(route.Path, path, route.Match) {
				continue
			}
			if best.ID == "" || route.Match == model.MatchExact ||
				(best.Match != model.MatchExact && len(route.Path) > len(best.Path)) {
				best = route
			}
		}
		if next == "" {
			break
		}
		if next == cursor {
			return model.Route{}, ErrInvalid
		}
		cursor = next
	}
	if best.ID == "" {
		return model.Route{}, ErrNotFound
	}
	return best, nil
}

func (repository *ModuleDataRepository) ReplaceTarget(ctx context.Context, id string, target model.Target, expectedRevision int64, now time.Time) (model.Route, error) {
	if repository == nil || repository.data == nil || ctx == nil || id == "" || expectedRevision < 1 || expectedRevision == math.MaxInt64 || now.IsZero() {
		return model.Route{}, ErrInvalid
	}
	if err := target.Validate(); err != nil {
		return model.Route{}, ErrInvalid
	}
	key, observed, current, err := repository.findRecord(ctx, id)
	if err != nil {
		return model.Route{}, err
	}
	if current.Revision != expectedRevision {
		return model.Route{}, ErrConflict
	}
	if now.Before(current.CreatedAt) {
		return model.Route{}, ErrInvalid
	}
	// Locale revisions are owned by Router. HTTP target updates do not carry
	// them, so derive them from the current durable configuration before
	// writing the index. A changed artifact advances its locale CAS token.
	if target.Kind == model.TargetStaticSiteArtifact {
		target.LocaleTargets = append([]model.LocaleArtifactTarget(nil), target.LocaleTargets...)
		previous := make(map[string]model.LocaleArtifactTarget)
		if current.Target.Kind == model.TargetStaticSiteArtifact {
			for _, slot := range current.Target.LocaleTargets {
				previous[slot.Locale] = slot
			}
		}
		for index := range target.LocaleTargets {
			slot := &target.LocaleTargets[index]
			old, exists := previous[slot.Locale]
			if !exists {
				slot.Revision = 1
			} else if old.ArtifactManifestFileID == slot.ArtifactManifestFileID {
				slot.Revision = old.Revision
			} else {
				if old.Revision == math.MaxInt64 {
					return model.Route{}, ErrUnavailable
				}
				slot.Revision = old.Revision + 1
			}
		}
	}
	current.Target = target
	current.Revision = expectedRevision + 1
	current.UpdatedAt = now.UTC()
	value, err := encodeRoute(current)
	if err != nil {
		return model.Route{}, err
	}
	if _, err := repository.data.Put(ctx, key, *value, observed.Revision); err != nil {
		return model.Route{}, mapDataError(err)
	}
	return current, nil
}

// ReplaceLocaleTarget advances one (route, locale) slot without touching the
// revisions of sibling locales or requiring the whole route target to be
// replaced. The idempotency receipt makes a retried activation safe after a
// restart or an ambiguous Core write.
var errConcurrentOtherLocale = errors.New("Router route changed while locale remained unchanged")

func (repository *ModuleDataRepository) ReplaceLocaleTarget(ctx context.Context, id string, update LocaleTargetUpdate, now time.Time) (model.Route, error) {
	for attempt := 0; attempt < 8; attempt++ {
		route, err := repository.replaceLocaleTargetOnce(ctx, id, update, now)
		if !errors.Is(err, errConcurrentOtherLocale) {
			return route, err
		}
		if err := ctx.Err(); err != nil {
			return model.Route{}, err
		}
	}
	return model.Route{}, ErrConflict
}

func (repository *ModuleDataRepository) replaceLocaleTargetOnce(ctx context.Context, id string, update LocaleTargetUpdate, now time.Time) (model.Route, error) {
	if repository == nil || repository.data == nil || ctx == nil || id == "" ||
		update.Locale == "" || update.ArtifactManifestFileID == "" || update.ExpectedRouteRevision < 1 || update.ExpectedRevision < 1 ||
		update.ExpectedRevision == math.MaxInt64 || update.IdempotencyKey == "" || now.IsZero() {
		return model.Route{}, ErrInvalid
	}
	canonical, err := model.CanonicalLocale(update.Locale)
	if err != nil || canonical != update.Locale {
		return model.Route{}, ErrInvalid
	}
	fingerprint, err := localeTargetFingerprint(id, update)
	if err != nil {
		return model.Route{}, ErrInvalid
	}
	key, observed, current, err := repository.findRecord(ctx, id)
	if err != nil {
		return model.Route{}, err
	}
	if prior, err := repository.readIdempotency(ctx, idempotencyRecordKey(update.IdempotencyKey)); err == nil {
		if prior.Fingerprint != fingerprint || prior.RouteKey != localeReceiptRouteKey(id, update.Locale) {
			return model.Route{}, ErrConflict
		}
		return current, nil
	} else if !errors.Is(err, ErrNotFound) {
		return model.Route{}, err
	}
	if current.Revision != update.ExpectedRouteRevision {
		return model.Route{}, ErrConflict
	}
	index := -1
	for position, localeTarget := range current.Target.LocaleTargets {
		if localeTarget.Locale == update.Locale {
			index = position
			break
		}
	}
	if index < 0 || current.Target.Kind != model.TargetStaticSiteArtifact {
		return model.Route{}, ErrNotFound
	}
	if current.Target.LocaleTargets[index].Revision != update.ExpectedRevision {
		return model.Route{}, ErrConflict
	}
	if now.Before(current.CreatedAt) {
		return model.Route{}, ErrInvalid
	}
	if now.Before(current.UpdatedAt) {
		now = current.UpdatedAt
	}
	updated := current
	updated.Target.LocaleTargets = append([]model.LocaleArtifactTarget(nil), current.Target.LocaleTargets...)
	updated.Target.LocaleTargets[index].ArtifactManifestFileID = update.ArtifactManifestFileID
	updated.Target.LocaleTargets[index].Revision = update.ExpectedRevision + 1
	updated.UpdatedAt = now.UTC()
	routeValue, err := encodeRoute(updated)
	if err != nil {
		return model.Route{}, err
	}
	receipt, err := json.Marshal(idempotencyPayload{
		Kind: "idempotency", Fingerprint: fingerprint,
		RouteKey: localeReceiptRouteKey(id, update.Locale), RouteID: id,
	})
	if err != nil {
		return model.Route{}, ErrInvalid
	}
	receiptIndex, _ := json.Marshal(map[string]any{"record_type": "idempotency"})
	mutations := []recorddata.RecordMutation{
		{Key: key, ExpectedRevision: observed.Revision, Value: routeValue},
		{Key: dataKey(idempotencyRecordKey(update.IdempotencyKey)), ExpectedRevision: 0,
			Value: &recorddata.RecordValue{Payload: receipt, PayloadVersion: dataVersion, IndexData: receiptIndex}},
	}
	if err := repository.data.Batch(ctx, mutations); err != nil {
		if !errors.Is(err, recorddata.ErrRecordConflict) {
			return model.Route{}, mapDataError(err)
		}
		if prior, readErr := repository.readIdempotency(ctx, idempotencyRecordKey(update.IdempotencyKey)); readErr == nil {
			if prior.Fingerprint != fingerprint || prior.RouteKey != localeReceiptRouteKey(id, update.Locale) {
				return model.Route{}, ErrConflict
			}
			_, _, persisted, readErr := repository.findRecord(ctx, id)
			if readErr != nil {
				return model.Route{}, readErr
			}
			return persisted, nil
		} else if !errors.Is(readErr, ErrNotFound) {
			return model.Route{}, readErr
		}
		_, _, latest, readErr := repository.findRecord(ctx, id)
		if readErr != nil {
			return model.Route{}, readErr
		}
		latestSlot, found := latest.Target.LocaleTarget(update.Locale)
		if found && latest.Revision == current.Revision && latest.Target.Kind == model.TargetStaticSiteArtifact &&
			latestSlot.Revision == update.ExpectedRevision {
			return model.Route{}, errConcurrentOtherLocale
		}
		return model.Route{}, ErrConflict
	}
	return updated, nil
}

func (repository *ModuleDataRepository) Delete(ctx context.Context, id string, expectedRevision int64) error {
	if repository == nil || repository.data == nil || ctx == nil || id == "" || expectedRevision < 1 {
		return ErrInvalid
	}
	key, observed, current, err := repository.findRecord(ctx, id)
	if errors.Is(err, errLegacyHostRoute) {
		// Legacy host-scoped routes are intentionally unavailable to ordinary
		// route CRUD. They can only be removed through the previewed, explicit
		// route-set cleanup operation.
		return ErrConflict
	}
	if err != nil && !errors.Is(err, errLegacyFileRoute) {
		return err
	}
	if current.Revision != expectedRevision {
		return ErrConflict
	}
	return mapDataError(repository.data.Delete(ctx, key, observed.Revision))
}

func (repository *ModuleDataRepository) findRecord(ctx context.Context, id string) (recorddata.RecordKey, recorddata.Record, model.Route, error) {
	keys, records, _, err := repository.data.List(ctx, routeNamespace, routeScope, routeScope, "", []recorddata.RecordSelector{
		{Field: "record_type", Operator: recorddata.RecordSelectorEqual, Values: []any{"route"}},
		{Field: "route_id", Operator: recorddata.RecordSelectorEqual, Values: []any{id}},
	}, 2)
	if err != nil {
		return recorddata.RecordKey{}, recorddata.Record{}, model.Route{}, mapDataError(err)
	}
	if len(keys) == 0 || len(records) == 0 {
		return recorddata.RecordKey{}, recorddata.Record{}, model.Route{}, ErrNotFound
	}
	if len(keys) != 1 || len(records) != 1 {
		return recorddata.RecordKey{}, recorddata.Record{}, model.Route{}, ErrInvalid
	}
	route, err := decodeRoute(records[0])
	var index struct {
		Host string `json:"host"`
	}
	if json.Unmarshal(records[0].IndexData, &index) != nil {
		return recorddata.RecordKey{}, recorddata.Record{}, model.Route{}, ErrInvalid
	}
	expectedKey := routeRecordKey(route.Path)
	if index.Host != "" {
		expectedKey = legacyHostRouteRecordKey(index.Host, route.Path)
	}
	if (err != nil && !errors.Is(err, errLegacyFileRoute) && !errors.Is(err, errLegacyHostRoute)) || route.ID != id ||
		keys[0] != dataKey(expectedKey) {
		return recorddata.RecordKey{}, recorddata.Record{}, model.Route{}, ErrInvalid
	}
	if index.Host != "" {
		return keys[0], records[0], route, errLegacyHostRoute
	}
	return keys[0], records[0], route, err
}

func (repository *ModuleDataRepository) readIdempotency(ctx context.Context, key string) (idempotencyPayload, error) {
	record, err := repository.data.Get(ctx, dataKey(key))
	if errors.Is(err, recorddata.ErrRecordNotFound) {
		return idempotencyPayload{}, ErrNotFound
	}
	if err != nil {
		return idempotencyPayload{}, mapDataError(err)
	}
	var payload idempotencyPayload
	if json.Unmarshal(record.Payload, &payload) != nil || payload.Kind != "idempotency" || payload.Fingerprint == "" || payload.RouteKey == "" || payload.RouteID == "" {
		return idempotencyPayload{}, ErrInvalid
	}
	return payload, nil
}

func encodeRoute(route model.Route) (*recorddata.RecordValue, error) {
	payload, err := json.Marshal(routePayload{Kind: "route", Route: route})
	if err != nil {
		return nil, ErrInvalid
	}
	index, err := json.Marshal(map[string]any{
		"record_type": "route", "route_id": route.ID, "path": route.Path,
		"state": route.State, "locale_revisions": encodeLocaleRevisions(route.Target.LocaleTargets),
	})
	if err != nil {
		return nil, ErrInvalid
	}
	return &recorddata.RecordValue{Payload: payload, PayloadVersion: dataVersion, IndexData: index}, nil
}

var errLegacyFileRoute = errors.New("Router core-file route lacks disposition")
var errLegacyHostRoute = errors.New("Router route has legacy host scope")

func decodeRoute(record recorddata.Record) (model.Route, error) {
	var payload routePayload
	// Core's record revision is global and opaque; Router's route revision is
	// a logical CAS token stored in the payload and advanced only by Router.
	if record.PayloadVersion != dataVersion || json.Unmarshal(record.Payload, &payload) != nil || payload.Kind != "route" ||
		payload.Route.Revision < 1 || payload.Route.State != model.StateActive {
		return model.Route{}, ErrInvalid
	}
	var index struct {
		LocaleRevisions string `json:"locale_revisions"`
	}
	if json.Unmarshal(record.IndexData, &index) != nil {
		return model.Route{}, ErrInvalid
	}
	var indexedRoute struct {
		Host string `json:"host"`
	}
	if json.Unmarshal(record.IndexData, &indexedRoute) != nil {
		return model.Route{}, ErrInvalid
	}
	revisions, err := decodeLocaleRevisions(index.LocaleRevisions)
	if err != nil || len(revisions) != len(payload.Route.Target.LocaleTargets) {
		return model.Route{}, ErrInvalid
	}
	for position := range payload.Route.Target.LocaleTargets {
		item := &payload.Route.Target.LocaleTargets[position]
		revision, found := revisions[item.Locale]
		if !found || revision < 1 {
			return model.Route{}, ErrInvalid
		}
		item.Revision = revision
	}
	if indexedRoute.Host != "" {
		return payload.Route, errLegacyHostRoute
	}
	if payload.Route.ValidateForStorage() != nil {
		if legacyFileRoute(payload.Route, record.Payload) {
			return payload.Route, errLegacyFileRoute
		}
		return model.Route{}, ErrInvalid
	}
	return payload.Route, nil
}

// legacyFileRoute identifies only otherwise-valid records with the old wire
// shape. The validation copy is never returned or persisted.
func legacyFileRoute(route model.Route, raw json.RawMessage) bool {
	if route.Target.Kind != model.TargetCoreFile || route.Target.Disposition != "" {
		return false
	}
	var wire struct {
		Route struct {
			Target map[string]json.RawMessage `json:"target"`
		} `json:"route"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return false
	}
	if _, present := wire.Route.Target["disposition"]; present {
		return false
	}
	route.Target.Disposition = model.DispositionAttachment
	return route.ValidateForStorage() == nil
}

// encodeLocaleRevisions stores opaque per-locale CAS revisions in the one
// scalar projection field allowed by Core's module-data contract. The payload
// omits revisions so callers never see them, while the durable index keeps
// them independent from the route's own revision.
func encodeLocaleRevisions(items []model.LocaleArtifactTarget) string {
	entries := make([]string, 0, len(items))
	for _, item := range items {
		entries = append(entries, item.Locale+"="+strconv.FormatInt(item.Revision, 10))
	}
	sort.Strings(entries)
	return strings.Join(entries, ",")
}

func decodeLocaleRevisions(encoded string) (map[string]int64, error) {
	result := make(map[string]int64)
	if encoded == "" {
		return result, nil
	}
	for _, entry := range strings.Split(encoded, ",") {
		locale, revisionText, found := strings.Cut(entry, "=")
		if !found || locale == "" {
			return nil, ErrInvalid
		}
		revision, err := strconv.ParseInt(revisionText, 10, 64)
		if err != nil || revision < 1 {
			return nil, ErrInvalid
		}
		if _, duplicate := result[locale]; duplicate {
			return nil, ErrInvalid
		}
		result[locale] = revision
	}
	return result, nil
}

func dataKey(key string) recorddata.RecordKey {
	return recorddata.RecordKey{Namespace: routeNamespace, ScopeType: routeScope, ScopeID: routeScope, RecordKey: key}
}

func routeRecordKey(path string) string {
	digest := sha256.Sum256([]byte(path))
	return "route:" + hex.EncodeToString(digest[:])
}

func legacyHostRouteRecordKey(host, path string) string {
	digest := sha256.Sum256([]byte(host + "\x00" + path))
	return "route:" + hex.EncodeToString(digest[:])
}

func localeReceiptRouteKey(routeID, locale string) string {
	return "locale:" + routeID + ":" + locale
}

func localeTargetFingerprint(routeID string, update LocaleTargetUpdate) (string, error) {
	encoded, err := json.Marshal(struct {
		RouteID                string `json:"route_id"`
		Locale                 string `json:"locale"`
		ArtifactManifestFileID string `json:"artifact_manifest_file_id"`
		ExpectedRouteRevision  int64  `json:"expected_route_revision"`
		ExpectedRevision       int64  `json:"expected_revision"`
	}{routeID, update.Locale, update.ArtifactManifestFileID, update.ExpectedRouteRevision, update.ExpectedRevision})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func idempotencyRecordKey(value string) string {
	digest := sha256.Sum256([]byte(value))
	return "idem:" + hex.EncodeToString(digest[:])
}

func mapDataError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, recorddata.ErrRecordNotFound):
		return ErrNotFound
	case errors.Is(err, recorddata.ErrRecordConflict):
		return ErrConflict
	case errors.Is(err, recorddata.ErrRecordLimit):
		return ErrLimit
	case errors.Is(err, recorddata.ErrRecordInvalid):
		return ErrInvalid
	default:
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
}

func isNil(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
