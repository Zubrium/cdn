package repository

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zubrium/cdn/engines/router/features/routes/model"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
)

type memoryModuleData struct {
	values       map[recorddata.RecordKey]recorddata.Record
	maxBatchSize int
}

type concurrentModuleData struct {
	*memoryModuleData
	beforeBatch func()
}

type lostAckModuleData struct {
	*memoryModuleData
	loseNextBatchAck bool
}

type concurrentCreateModuleData struct {
	store   *memoryModuleData
	mu      sync.Mutex
	arrived int
	ready   chan struct{}
}

func newConcurrentCreateModuleData() *concurrentCreateModuleData {
	return &concurrentCreateModuleData{store: newMemoryModuleData(), ready: make(chan struct{})}
}

func (store *concurrentCreateModuleData) Get(ctx context.Context, key recorddata.RecordKey) (recorddata.Record, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.store.Get(ctx, key)
}

func (store *concurrentCreateModuleData) Put(ctx context.Context, key recorddata.RecordKey, value recorddata.RecordValue, expected int64) (recorddata.Record, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.store.Put(ctx, key, value, expected)
}

func (store *concurrentCreateModuleData) Delete(ctx context.Context, key recorddata.RecordKey, expected int64) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.store.Delete(ctx, key, expected)
}

func (store *concurrentCreateModuleData) Batch(ctx context.Context, mutations []recorddata.RecordMutation) error {
	store.mu.Lock()
	store.arrived++
	if store.arrived == 2 {
		close(store.ready)
	}
	ready := store.ready
	store.mu.Unlock()
	select {
	case <-ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.store.Batch(ctx, mutations)
}

func (store *concurrentCreateModuleData) List(ctx context.Context, namespace, scopeType, scopeID, after string, selectors []recorddata.RecordSelector, limit int) ([]recorddata.RecordKey, []recorddata.Record, string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.store.List(ctx, namespace, scopeType, scopeID, after, selectors, limit)
}

func (store *concurrentCreateModuleData) MaxPageSize() int { return store.store.MaxPageSize() }

func (store *concurrentCreateModuleData) MaxBatchSize() int { return store.store.MaxBatchSize() }

func (store *concurrentModuleData) Batch(ctx context.Context, mutations []recorddata.RecordMutation) error {
	if store.beforeBatch != nil {
		hook := store.beforeBatch
		store.beforeBatch = nil
		hook()
	}
	return store.memoryModuleData.Batch(ctx, mutations)
}

func (store *lostAckModuleData) Batch(ctx context.Context, mutations []recorddata.RecordMutation) error {
	if err := store.memoryModuleData.Batch(ctx, mutations); err != nil {
		return err
	}
	if store.loseNextBatchAck {
		store.loseNextBatchAck = false
		return errors.New("simulated lost batch acknowledgement")
	}
	return nil
}

func newMemoryModuleData() *memoryModuleData {
	return &memoryModuleData{values: make(map[recorddata.RecordKey]recorddata.Record)}
}

func (store *memoryModuleData) Get(_ context.Context, key recorddata.RecordKey) (recorddata.Record, error) {
	value, ok := store.values[key]
	if !ok {
		return recorddata.Record{}, recorddata.ErrRecordNotFound
	}
	return value, nil
}

func (store *memoryModuleData) Put(_ context.Context, key recorddata.RecordKey, value recorddata.RecordValue, expected int64) (recorddata.Record, error) {
	current, ok := store.values[key]
	if (!ok && expected != 0) || (ok && current.Revision != expected) {
		return recorddata.Record{}, recorddata.ErrRecordConflict
	}
	revision := expected + 1
	now := time.Now().UTC()
	record := recorddata.Record{Payload: append(json.RawMessage(nil), value.Payload...), IndexData: append(json.RawMessage(nil), value.IndexData...),
		PayloadVersion: value.PayloadVersion, Revision: revision, CreatedAt: now, UpdatedAt: now}
	if ok {
		record.CreatedAt = current.CreatedAt
	}
	store.values[key] = record
	return record, nil
}

func (store *memoryModuleData) Delete(_ context.Context, key recorddata.RecordKey, expected int64) error {
	current, ok := store.values[key]
	if !ok {
		return recorddata.ErrRecordNotFound
	}
	if current.Revision != expected {
		return recorddata.ErrRecordConflict
	}
	delete(store.values, key)
	return nil
}

func (store *memoryModuleData) Batch(_ context.Context, mutations []recorddata.RecordMutation) error {
	if len(mutations) > store.MaxBatchSize() {
		return recorddata.ErrRecordLimit
	}
	for _, mutation := range mutations {
		current, ok := store.values[mutation.Key]
		if (!ok && mutation.ExpectedRevision != 0) || (ok && current.Revision != mutation.ExpectedRevision) {
			return recorddata.ErrRecordConflict
		}
	}
	for _, mutation := range mutations {
		if mutation.Value == nil {
			delete(store.values, mutation.Key)
			continue
		}
		if _, err := store.Put(context.Background(), mutation.Key, *mutation.Value, mutation.ExpectedRevision); err != nil {
			return err
		}
	}
	return nil
}

func (store *memoryModuleData) List(_ context.Context, namespace, scopeType, scopeID, after string, selectors []recorddata.RecordSelector, limit int) ([]recorddata.RecordKey, []recorddata.Record, string, error) {
	keys := make([]recorddata.RecordKey, 0)
	for key, value := range store.values {
		if key.Namespace != namespace || key.ScopeType != scopeType || key.ScopeID != scopeID || key.RecordKey <= after || !matchesIndex(value.IndexData, selectors) {
			continue
		}
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].RecordKey < keys[j].RecordKey })
	var next string
	if len(keys) > limit {
		next = keys[limit-1].RecordKey
		keys = keys[:limit]
	}
	records := make([]recorddata.Record, 0, len(keys))
	for _, key := range keys {
		records = append(records, store.values[key])
	}
	return keys, records, next, nil
}

func (*memoryModuleData) MaxPageSize() int { return 100 }

func (store *memoryModuleData) MaxBatchSize() int {
	if store.maxBatchSize > 0 {
		return store.maxBatchSize
	}
	return 100
}

func TestRouteCleanupPreviewAndClearRemoveRoutesAndReceipts(t *testing.T) {
	ctx := context.Background()
	store := newMemoryModuleData()
	repo, err := NewModuleDataRepository(store)
	if err != nil {
		t.Fatal(err)
	}
	first := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125340", "/same")
	second := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125341", "/same")
	if _, err := repo.Create(ctx, first, "route-clear-idem-0001", "fingerprint-one"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, second, "route-clear-idem-0002", "fingerprint-two"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate path create = %v, want conflict", err)
	}
	// The second route is legacy data at the same path; cleanup must inventory
	// and remove every record even when old host-scoped routes collide.
	seedLegacyScopedRoute(t, store, second, "legacy.example", true)
	before := make(map[recorddata.RecordKey]recorddata.Record, len(store.values))
	for key, value := range store.values {
		before[key] = value
	}
	preview, err := repo.PreviewRouteCleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if preview.RouteCount != 2 || preview.IdempotencyReceiptCount != 1 || preview.Token == "" {
		t.Fatalf("cleanup preview = %+v", preview)
	}
	if len(store.values) != len(before) {
		t.Fatal("preview mutated route data")
	}
	result, err := repo.ClearRouteData(ctx, preview.Token)
	if err != nil {
		t.Fatal(err)
	}
	if result.RouteCount != 2 || result.IdempotencyReceiptCount != 1 || !result.Complete ||
		result.RemainingRouteCount != 0 || result.RemainingIdempotencyReceipts != 0 {
		t.Fatalf("cleanup result = %+v", result)
	}
	for key := range store.values {
		if key.Namespace == routeNamespace && key.ScopeType == routeScope && key.ScopeID == routeScope &&
			(strings.HasPrefix(key.RecordKey, "route:") || strings.HasPrefix(key.RecordKey, "idem:")) {
			t.Fatalf("route data survived cleanup: %s", key.RecordKey)
		}
	}
	if _, err := repo.GetByID(ctx, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cleared route lookup = %v", err)
	}
	if _, err := repo.Create(ctx, testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125342", "/same"), "route-clear-idem-0003", "fingerprint-three"); err != nil {
		t.Fatalf("recreated path route = %v", err)
	}
}

func TestRouteCleanupRejectsStalePreviewWithoutDeletingRecords(t *testing.T) {
	ctx := context.Background()
	store := newMemoryModuleData()
	repo, err := NewModuleDataRepository(store)
	if err != nil {
		t.Fatal(err)
	}
	first := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125343", "/first")
	if _, err := repo.Create(ctx, first, "route-clear-idem-0004", "fingerprint-four"); err != nil {
		t.Fatal(err)
	}
	preview, err := repo.PreviewRouteCleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125344", "/second")
	if _, err := repo.Create(ctx, second, "route-clear-idem-0005", "fingerprint-five"); err != nil {
		t.Fatal(err)
	}
	before := len(store.values)
	if _, err := repo.ClearRouteData(ctx, preview.Token); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale cleanup = %v, want conflict", err)
	}
	if len(store.values) != before {
		t.Fatal("stale preview cleanup partially deleted records")
	}
}

func TestRouteCleanupContinuesAcrossConfiguredAtomicBatchLimit(t *testing.T) {
	ctx := context.Background()
	store := newMemoryModuleData()
	repo, err := NewModuleDataRepository(store)
	if err != nil {
		t.Fatal(err)
	}
	first := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125345", "/first")
	if _, err := repo.Create(ctx, first, "route-clear-idem-0006", "fingerprint-six"); err != nil {
		t.Fatal(err)
	}
	store.maxBatchSize = 2
	preview, err := repo.PreviewRouteCleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if preview.MaxAtomicRecords != 1 {
		t.Fatalf("max atomic cleanup records = %d, want 1", preview.MaxAtomicRecords)
	}
	firstBatch, err := repo.ClearRouteData(ctx, preview.Token)
	if err != nil || firstBatch.Complete || firstBatch.RemainingRouteCount+firstBatch.RemainingIdempotencyReceipts != 1 || firstBatch.NextToken == "" {
		t.Fatalf("first cleanup batch = %+v, %v", firstBatch, err)
	}
	secondBatch, err := repo.ClearRouteData(ctx, firstBatch.NextToken)
	if err != nil || !secondBatch.Complete || secondBatch.RemainingRouteCount != 0 || secondBatch.RemainingIdempotencyReceipts != 0 {
		t.Fatalf("second cleanup batch = %+v, %v", secondBatch, err)
	}
	for key := range store.values {
		if strings.HasPrefix(key.RecordKey, "route:") || strings.HasPrefix(key.RecordKey, "idem:") {
			t.Fatalf("record survived chunked cleanup: %s", key.RecordKey)
		}
	}
}

func TestRouteCleanupCASRejectsRouteCreatedAfterInventory(t *testing.T) {
	ctx := context.Background()
	store := &concurrentModuleData{memoryModuleData: newMemoryModuleData()}
	repo, err := NewModuleDataRepository(store)
	if err != nil {
		t.Fatal(err)
	}
	first := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125346", "/first")
	if _, err := repo.Create(ctx, first, "route-clear-idem-0007", "fingerprint-seven"); err != nil {
		t.Fatal(err)
	}
	preview, err := repo.PreviewRouteCleanup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125347", "/concurrent")
	store.beforeBatch = func() {
		if _, err := repo.Create(ctx, second, "route-clear-idem-0008", "fingerprint-eight"); err != nil {
			t.Fatalf("concurrent route create = %v", err)
		}
	}
	if _, err := repo.ClearRouteData(ctx, preview.Token); !errors.Is(err, ErrConflict) {
		t.Fatalf("concurrent cleanup = %v, want conflict", err)
	}
	if _, err := repo.GetByID(ctx, first.ID); err != nil {
		t.Fatalf("original route was partially cleared: %v", err)
	}
	if _, err := repo.GetByID(ctx, second.ID); err != nil {
		t.Fatalf("concurrent route was lost: %v", err)
	}
}

func matchesIndex(raw json.RawMessage, selectors []recorddata.RecordSelector) bool {
	var index map[string]any
	if json.Unmarshal(raw, &index) != nil {
		return false
	}
	for _, selector := range selectors {
		value, exists := index[selector.Field]
		if !exists {
			return false
		}
		switch selector.Operator {
		case recorddata.RecordSelectorEqual:
			if len(selector.Values) != 1 || value != selector.Values[0] {
				return false
			}
		case recorddata.RecordSelectorIn:
			matched := false
			for _, candidate := range selector.Values {
				if value == candidate {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func testRoute(t *testing.T, id, path string) model.Route {
	return testRouteWithMatch(t, id, path, model.MatchExact)
}

func testRouteWithMatch(t *testing.T, id, path, match string) model.Route {
	t.Helper()
	target := model.Target{Kind: model.TargetCoreFile, FileID: "01938f7a-68af-7c10-a51d-78b6ca125301", Disposition: model.DispositionInline}
	if match == model.MatchPrefix {
		var err error
		target, err = model.NewStaticArtifactTarget("en-US", []model.LocaleArtifactTarget{
			{Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125301", Revision: 1},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	route, err := model.NewRoute(id, path, match, target, time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return route
}

func seedLegacyScopedRoute(t *testing.T, store *memoryModuleData, route model.Route, host string, omitDisposition bool) (recorddata.RecordKey, recorddata.Record) {
	t.Helper()
	value, err := encodeRoute(route)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(value.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if omitDisposition {
		delete(payload["route"].(map[string]any)["target"].(map[string]any), "disposition")
	}
	value.Payload, err = json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var index map[string]any
	if err := json.Unmarshal(value.IndexData, &index); err != nil {
		t.Fatal(err)
	}
	index["host"] = host
	value.IndexData, err = json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	key := dataKey(legacyHostRouteRecordKey(host, route.Path))
	stored, err := store.Put(context.Background(), key, *value, 0)
	if err != nil {
		t.Fatal(err)
	}
	return key, stored
}

func TestOrdinaryDeleteRejectsLegacyScopedRouteForControlledCleanup(t *testing.T) {
	ctx := context.Background()
	store := newMemoryModuleData()
	repo, err := NewModuleDataRepository(store)
	if err != nil {
		t.Fatal(err)
	}
	route := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125312", "/legacy-only")
	key, before := seedLegacyScopedRoute(t, store, route, "old.example", true)

	err = repo.Delete(ctx, route.ID, route.Revision)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("ordinary delete = %v, want controlled-cleanup conflict", err)
	}
	after, err := store.Get(ctx, key)
	if err != nil || after.Revision != before.Revision {
		t.Fatalf("ordinary delete changed legacy route: revision=%d error=%v", after.Revision, err)
	}
}

func TestFindMatchChoosesExactThenLongestSegmentPrefix(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	routes := []model.Route{
		testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/assets", model.MatchPrefix),
		testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125311", "/assets/icons/", model.MatchPrefix),
		testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125312", "/assets/icons/logo.svg"),
	}
	for index, route := range routes {
		if _, err := repo.Create(ctx, route, "router-route-find-00"+string(rune('1'+index)), "fingerprint-"+string(rune('1'+index))); err != nil {
			t.Fatal(err)
		}
	}
	exact, err := repo.FindMatch(ctx, "/assets/icons/logo.svg")
	if err != nil || exact.ID != routes[2].ID {
		t.Fatalf("exact route = %+v, %v; want %q", exact, err, routes[2].ID)
	}
	longestPrefix, err := repo.FindMatch(ctx, "/assets/icons/other.svg")
	if err != nil || longestPrefix.ID != routes[1].ID {
		t.Fatalf("longest prefix route = %+v, %v; want %q", longestPrefix, err, routes[1].ID)
	}
	shorterPrefix, err := repo.FindMatch(ctx, "/assets/other.svg")
	if err != nil || shorterPrefix.ID != routes[0].ID {
		t.Fatalf("shorter prefix route = %+v, %v; want %q", shorterPrefix, err, routes[0].ID)
	}
	if _, err := repo.FindMatch(ctx, "/assets-old/other.svg"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial segment path = %v, want not found", err)
	}
}

func TestFindMatchSkipsSiblingsThatArePrefixesOfTheRequest(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	session := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125320", "/forms/contact")
	submit := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125321", "/forms/contact/submit")
	for index, route := range []model.Route{session, submit} {
		if _, err := repo.Create(ctx, route, "router-route-form-00"+string(rune('1'+index)), "fingerprint-form-"+string(rune('1'+index))); err != nil {
			t.Fatal(err)
		}
	}
	matched, err := repo.FindMatch(ctx, "/forms/contact/submit")
	if err != nil || matched.ID != submit.ID {
		t.Fatalf("submit route = %+v, %v; want %q", matched, err, submit.ID)
	}
}

func TestConcurrentCreatesOnDifferentPathsRetryRouteSetCAS(t *testing.T) {
	ctx := context.Background()
	store := &concurrentModuleData{memoryModuleData: newMemoryModuleData()}
	repo, err := NewModuleDataRepository(store)
	if err != nil {
		t.Fatal(err)
	}
	concurrent := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125348", "/concurrent")
	store.beforeBatch = func() {
		if _, err := repo.Create(ctx, concurrent, "route-clear-idem-0009", "fingerprint-nine"); err != nil {
			t.Fatalf("interleaved route create = %v", err)
		}
	}
	first := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125349", "/first")
	if _, err := repo.Create(ctx, first, "route-clear-idem-0010", "fingerprint-ten"); err != nil {
		t.Fatalf("first route create = %v", err)
	}
	if _, err := repo.GetByID(ctx, concurrent.ID); err != nil {
		t.Fatalf("interleaved route missing: %v", err)
	}
	if _, err := repo.GetByID(ctx, first.ID); err != nil {
		t.Fatalf("retried route missing: %v", err)
	}
}

func TestConcurrentSamePathRouteCreates(t *testing.T) {
	t.Run("ROUTER-PATH-002", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		store := newConcurrentCreateModuleData()
		repo, err := NewModuleDataRepository(store)
		if err != nil {
			t.Fatal(err)
		}
		routes := []model.Route{
			testRoute(t, "01938f7a-68af-7c30-a51d-78b6ca125301", "/same"),
			testRoute(t, "01938f7a-68af-7c30-a51d-78b6ca125302", "/same"),
		}
		type result struct{ err error }
		results := make(chan result, len(routes))
		start := make(chan struct{})
		for index, route := range routes {
			go func(index int, route model.Route) {
				<-start
				_, err := repo.Create(ctx, route, "route-create-concurrent-00"+string(rune('1'+index)), "same-path-fingerprint")
				results <- result{err: err}
			}(index, route)
		}
		close(start)

		successes, conflicts := 0, 0
		for range routes {
			result := <-results
			switch {
			case result.err == nil:
				successes++
			case errors.Is(result.err, ErrConflict):
				conflicts++
			default:
				t.Fatalf("concurrent same-path create error = %v, want one success and one conflict", result.err)
			}
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("concurrent same-path results = %d success, %d conflicts; want 1/1", successes, conflicts)
		}
		items, _, err := repo.List(ctx, "", 10)
		if err != nil || len(items) != 1 || items[0].Path != "/same" {
			t.Fatalf("persisted routes = %+v, %v; want one global /same route", items, err)
		}
	})
}

func TestCreateIsAtomicAndIdempotentButRejectsKeyReuse(t *testing.T) {
	ctx := context.Background()
	data := newMemoryModuleData()
	repo, err := NewModuleDataRepository(data)
	if err != nil {
		t.Fatal(err)
	}
	route := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125302", "/a")
	created, err := repo.Create(ctx, route, "route-create-idem-0001", "fingerprint-a")
	if err != nil || created.ID != route.ID {
		t.Fatalf("Create() = %+v, %v", created, err)
	}
	replay := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125303", "/a")
	replayed, err := repo.Create(ctx, replay, "route-create-idem-0001", "fingerprint-a")
	if err != nil || replayed.ID != route.ID {
		t.Fatalf("idempotent replay = %+v, %v", replayed, err)
	}
	if _, err := repo.Create(ctx, replay, "route-create-idem-0001", "different-payload"); !errors.Is(err, ErrConflict) {
		t.Fatalf("same idempotency key with a different request = %v, want conflict", err)
	}
	other := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125304", "/a")
	if _, err := repo.Create(ctx, other, "route-create-idem-0002", "fingerprint-a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate path = %v, want conflict", err)
	}
	if got := len(data.values); got != 3 {
		t.Fatalf("expected route, idempotency receipt, and route-set state after conflict, got %d", got)
	}
}

func TestReplaceLocaleTargetReplaysOriginalCASWithoutAdvancingRevision(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/page", model.MatchPrefix)
	if _, err := repo.Create(ctx, route, "create-route-00000001", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	update := LocaleTargetUpdate{Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125399", ExpectedRouteRevision: route.Revision, ExpectedRevision: 1, IdempotencyKey: "activate-route-00001"}
	first, err := repo.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := repo.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC())
	if err != nil {
		t.Fatalf("same CAS replay: %v", err)
	}
	firstSlot, _ := first.Target.LocaleTarget("en-US")
	replayedSlot, _ := replayed.Target.LocaleTarget("en-US")
	if firstSlot.Revision != 2 || replayedSlot != firstSlot {
		t.Fatalf("replay advanced or changed target: first=%+v replay=%+v", firstSlot, replayedSlot)
	}
	update.ExpectedRevision = 2
	if _, err := repo.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("same key with different precondition = %v, want conflict", err)
	}
	newer := update
	newer.IdempotencyKey = "activate-route-00002"
	newer.ArtifactManifestFileID = "01938f7a-68af-7c10-a51d-78b6ca125398"
	if _, err := repo.ReplaceLocaleTarget(ctx, route.ID, newer, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	update.ExpectedRevision = 1
	current, err := repo.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	slot, _ := current.Target.LocaleTarget("en-US")
	if slot.Revision != 3 || slot.ArtifactManifestFileID != newer.ArtifactManifestFileID {
		t.Fatalf("old receipt overwrote newer target: %+v", slot)
	}
}

func TestReplaceLocaleTargetRecoversCommittedCASAfterLostAcknowledgement(t *testing.T) {
	ctx := context.Background()
	data := &lostAckModuleData{memoryModuleData: newMemoryModuleData()}
	repo, err := NewModuleDataRepository(data)
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/lost-ack", model.MatchPrefix)
	if _, err := repo.Create(ctx, route, "create-route-lost-ack-0001", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	update := LocaleTargetUpdate{
		Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125399",
		ExpectedRouteRevision: route.Revision, ExpectedRevision: 1, IdempotencyKey: "activate-lost-ack-00001",
	}
	data.loseNextBatchAck = true
	if _, err := repo.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("CAS response after committed batch = %v, want unavailable", err)
	}

	// Recreate the repository over the same durable record capability and
	// advance the locale before retrying the original request.
	restarted, err := NewModuleDataRepository(data)
	if err != nil {
		t.Fatal(err)
	}
	newer := update
	newer.ArtifactManifestFileID = "01938f7a-68af-7c10-a51d-78b6ca125398"
	newer.ExpectedRevision = 2
	newer.IdempotencyKey = "activate-after-lost-ack-0001"
	if _, err := restarted.ReplaceLocaleTarget(ctx, route.ID, newer, time.Now().UTC()); err != nil {
		t.Fatalf("advance locale target after lost acknowledgement: %v", err)
	}
	replayed, err := restarted.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC())
	if err != nil {
		t.Fatalf("replay committed CAS: %v", err)
	}
	slot, ok := replayed.Target.LocaleTarget("en-US")
	if !ok || slot.Revision != 3 || slot.ArtifactManifestFileID != newer.ArtifactManifestFileID {
		t.Fatalf("stale replay changed latest target: %+v", slot)
	}
}

func TestReplaceTargetPersistsLocaleRevisionsFromWireTarget(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/page", model.MatchPrefix)
	created, err := repo.Create(ctx, route, "create-route-wire-0001", "fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	// HTTP targets omit the Router-owned revisions, as does this JSON round trip.
	var target model.Target
	if err := json.Unmarshal([]byte(`{"kind":"static-site-artifact","default_locale":"en-US","locale_targets":[{"locale":"en-US","artifact_manifest_file_id":"01938f7a-68af-7c10-a51d-78b6ca125398"},{"locale":"ru-RU","artifact_manifest_file_id":"01938f7a-68af-7c10-a51d-78b6ca125399"}]}`), &target); err != nil {
		t.Fatal(err)
	}
	updated, err := repo.ReplaceTarget(ctx, created.ID, target, created.Revision, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := repo.GetByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("read replaced route: %v", err)
	}
	if persisted.Revision != updated.Revision || persisted.ValidateForStorage() != nil {
		t.Fatalf("invalid persisted route: %+v", persisted)
	}
	for locale, want := range map[string]int64{"en-US": 2, "ru-RU": 1} {
		slot, ok := persisted.Target.LocaleTarget(locale)
		if !ok || slot.Revision != want {
			t.Fatalf("locale %s = %+v, want revision %d", locale, slot, want)
		}
	}
	if _, _, err := repo.List(ctx, "", 10); err != nil {
		t.Fatalf("list after replacement: %v", err)
	}
	if _, err := repo.FindMatch(ctx, "/page/asset"); err != nil {
		t.Fatalf("resolve after replacement: %v", err)
	}
	activated, err := repo.ReplaceLocaleTarget(ctx, created.ID, LocaleTargetUpdate{
		Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125397",
		ExpectedRevision: 2, ExpectedRouteRevision: updated.Revision, IdempotencyKey: "activate-after-replace-0001",
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("activate locale after replacement: %v", err)
	}
	// An unchanged slot must retain its revision even when the next target is
	// decoded from JSON and contains no internal revisions.
	wire, err := json.Marshal(activated.Target)
	if err != nil {
		t.Fatal(err)
	}
	var same model.Target
	if err := json.Unmarshal(wire, &same); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReplaceTarget(ctx, created.ID, same, updated.Revision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	persisted, err = repo.GetByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	for locale, want := range map[string]int64{"en-US": 3, "ru-RU": 1} {
		slot, ok := persisted.Target.LocaleTarget(locale)
		if !ok || slot.Revision != want {
			t.Fatalf("unchanged locale %s = %+v, want revision %d", locale, slot, want)
		}
	}
}

func TestReplaceTargetInitializesLocaleWhenChangingTargetKind(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	created, err := repo.Create(ctx, testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125311", "/file"), "create-file-wire-0001", "fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	var target model.Target
	if err := json.Unmarshal([]byte(`{"kind":"static-site-artifact","default_locale":"en-US","locale_targets":[{"locale":"en-US","artifact_manifest_file_id":"01938f7a-68af-7c10-a51d-78b6ca125398"}]}`), &target); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReplaceTarget(ctx, created.ID, target, created.Revision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	persisted, err := repo.GetByID(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	slot, ok := persisted.Target.LocaleTarget("en-US")
	if !ok || slot.Revision != 1 {
		t.Fatalf("new locale = %+v, want revision 1", slot)
	}
	if _, err := repo.ReplaceTarget(ctx, created.ID, created.Target, persisted.Revision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(ctx, created.ID); err != nil {
		t.Fatalf("read core-file after replacement: %v", err)
	}
}

func TestReplaceLocaleTargetRejectsStaleRouteConfigurationRevision(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/page", model.MatchPrefix)
	created, err := repo.Create(ctx, route, "create-route-00000001", "fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	changedTarget, err := model.NewStaticArtifactTarget("en-US", []model.LocaleArtifactTarget{{
		Locale: "en-US", Revision: 1, ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125398",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReplaceTarget(ctx, created.ID, changedTarget, created.Revision, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	update := LocaleTargetUpdate{
		Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125399",
		ExpectedRevision: 1, ExpectedRouteRevision: created.Revision, IdempotencyKey: "activate-stale-route-0001",
	}
	if _, err := repo.ReplaceLocaleTarget(ctx, created.ID, update, time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("activation against stale route revision = %v, want conflict", err)
	}
}

func TestReplaceTargetPersistsRouterOwnedLocaleRevisions(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/page", model.MatchPrefix)
	created, err := repo.Create(ctx, route, "create-route-00000001", "fingerprint")
	if err != nil {
		t.Fatal(err)
	}
	// Match the HTTP wire shape: locale revisions are absent.
	var target model.Target
	if err := json.Unmarshal([]byte(`{"kind":"static-site-artifact","default_locale":"en-US","locale_targets":[{"locale":"en-US","artifact_manifest_file_id":"01938f7a-68af-7c10-a51d-78b6ca125398"},{"locale":"fr-FR","artifact_manifest_file_id":"01938f7a-68af-7c10-a51d-78b6ca125397"}]}`), &target); err != nil {
		t.Fatal(err)
	}
	updated, err := repo.ReplaceTarget(ctx, created.ID, target, created.Revision, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if updated.Target.LocaleTargets[0].Revision != 2 || updated.Target.LocaleTargets[1].Revision != 1 {
		t.Fatalf("unexpected locale revisions: %+v", updated.Target.LocaleTargets)
	}
	stored, err := repo.GetByID(ctx, created.ID)
	if err != nil || stored.Target.LocaleTargets[0].Revision != 2 || stored.Target.LocaleTargets[1].Revision != 1 {
		t.Fatalf("stored route = %+v, error = %v", stored, err)
	}
	if _, err := repo.FindMatch(ctx, "/page"); err != nil {
		t.Fatalf("updated route cannot be resolved: %v", err)
	}
}

func TestReplaceLocaleTargetRecoversConcurrentIdenticalCAS(t *testing.T) {
	ctx := context.Background()
	data := &concurrentModuleData{memoryModuleData: newMemoryModuleData()}
	repo, err := NewModuleDataRepository(data)
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/page", model.MatchPrefix)
	if _, err := repo.Create(ctx, route, "create-route-00000001", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	update := LocaleTargetUpdate{Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125399", ExpectedRouteRevision: route.Revision, ExpectedRevision: 1, IdempotencyKey: "activate-route-00001"}
	data.beforeBatch = func() {
		if _, err := repo.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	replayed, err := repo.ReplaceLocaleTarget(ctx, route.ID, update, time.Now().UTC())
	if err != nil {
		t.Fatalf("concurrent CAS replay: %v", err)
	}
	slot, _ := replayed.Target.LocaleTarget("en-US")
	if slot.Revision != 2 || slot.ArtifactManifestFileID != update.ArtifactManifestFileID {
		t.Fatalf("unexpected concurrent result: %+v", slot)
	}
}

func TestReplaceLocaleTargetAllowsConcurrentDifferentLocaleCAS(t *testing.T) {
	ctx := context.Background()
	data := &concurrentModuleData{memoryModuleData: newMemoryModuleData()}
	repo, err := NewModuleDataRepository(data)
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/page", model.MatchPrefix)
	route.Target, err = model.NewStaticArtifactTarget("en-US", []model.LocaleArtifactTarget{
		{Locale: "en-US", Revision: 1, ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125301"},
		{Locale: "fr-FR", Revision: 1, ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125302"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, route, "create-route-00000001", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	en := LocaleTargetUpdate{Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125399", ExpectedRouteRevision: route.Revision, ExpectedRevision: 1, IdempotencyKey: "activate-route-en-0001"}
	fr := LocaleTargetUpdate{Locale: "fr-FR", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125398", ExpectedRouteRevision: route.Revision, ExpectedRevision: 1, IdempotencyKey: "activate-route-fr-0001"}
	firstTime := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	secondTime := firstTime.Add(time.Minute)
	data.beforeBatch = func() {
		if _, err := repo.ReplaceLocaleTarget(ctx, route.ID, fr, secondTime); err != nil {
			t.Fatal(err)
		}
	}
	updated, err := repo.ReplaceLocaleTarget(ctx, route.ID, en, firstTime)
	if err != nil {
		t.Fatalf("independent locale CAS: %v", err)
	}
	enSlot, _ := updated.Target.LocaleTarget("en-US")
	frSlot, _ := updated.Target.LocaleTarget("fr-FR")
	if enSlot.Revision != 2 || enSlot.ArtifactManifestFileID != en.ArtifactManifestFileID ||
		frSlot.Revision != 2 || frSlot.ArtifactManifestFileID != fr.ArtifactManifestFileID {
		t.Fatalf("locale outcomes: en=%+v fr=%+v", enSlot, frSlot)
	}
	if updated.UpdatedAt.Before(secondTime) {
		t.Fatalf("update time regressed to %s", updated.UpdatedAt)
	}
}

func TestReplaceLocaleTargetRejectsConcurrentSameLocaleCAS(t *testing.T) {
	ctx := context.Background()
	data := &concurrentModuleData{memoryModuleData: newMemoryModuleData()}
	repo, err := NewModuleDataRepository(data)
	if err != nil {
		t.Fatal(err)
	}
	route := testRouteWithMatch(t, "01938f7a-68af-7c10-a51d-78b6ca125310", "/page", model.MatchPrefix)
	if _, err := repo.Create(ctx, route, "create-route-00000001", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	winner := LocaleTargetUpdate{Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125398", ExpectedRouteRevision: route.Revision, ExpectedRevision: 1, IdempotencyKey: "activate-winner-0001"}
	loser := LocaleTargetUpdate{Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125399", ExpectedRouteRevision: route.Revision, ExpectedRevision: 1, IdempotencyKey: "activate-loser-00001"}
	data.beforeBatch = func() {
		if _, err := repo.ReplaceLocaleTarget(ctx, route.ID, winner, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.ReplaceLocaleTarget(ctx, route.ID, loser, time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("same locale conflict = %v", err)
	}
	current, err := repo.GetByID(ctx, route.ID)
	if err != nil {
		t.Fatal(err)
	}
	slot, _ := current.Target.LocaleTarget("en-US")
	if slot.Revision != 2 || slot.ArtifactManifestFileID != winner.ArtifactManifestFileID {
		t.Fatalf("winner overwritten: %+v", slot)
	}
}

func TestRouteListUsesGlobalPathSetAndCursorAndCASProtectsUpdates(t *testing.T) {
	ctx := context.Background()
	repo, err := NewModuleDataRepository(newMemoryModuleData())
	if err != nil {
		t.Fatal(err)
	}
	first := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125302", "/a")
	second := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125303", "/b")
	third := testRoute(t, "01938f7a-68af-7c10-a51d-78b6ca125304", "/c")
	for i, route := range []model.Route{first, second, third} {
		if _, err := repo.Create(ctx, route, "route-create-idem-00"+string(rune('1'+i)), "fingerprint-"+string(rune('1'+i))); err != nil {
			t.Fatal(err)
		}
	}
	items, cursor, err := repo.List(ctx, "", 1)
	if err != nil || len(items) != 1 || cursor == "" {
		t.Fatalf("first route page = %d items, cursor=%q, err=%v", len(items), cursor, err)
	}
	page, next, err := repo.List(ctx, cursor, 1)
	if err != nil || len(page) != 1 || next == "" || page[0].ID == items[0].ID {
		t.Fatalf("second filtered page = %+v cursor=%q err=%v", page, next, err)
	}
	last, final, err := repo.List(ctx, next, 1)
	if err != nil || len(last) != 1 || final != "" || last[0].ID == page[0].ID || last[0].ID == items[0].ID {
		t.Fatalf("last route page = %+v cursor=%q err=%v", last, final, err)
	}
	updated, err := repo.ReplaceTarget(ctx, first.ID, model.Target{Kind: model.TargetCoreFile, FileID: "01938f7a-68af-7c10-a51d-78b6ca125399", Disposition: model.DispositionInline}, 1, time.Date(2026, 11, 18, 12, 1, 0, 0, time.UTC))
	if err != nil || updated.Revision != 2 {
		t.Fatalf("target replacement = %+v, %v", updated, err)
	}
	if _, err := repo.ReplaceTarget(ctx, first.ID, first.Target, 1, time.Now().UTC()); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale target replacement = %v, want conflict", err)
	}
	if err := repo.Delete(ctx, first.ID, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale delete = %v, want conflict", err)
	}
	if err := repo.Delete(ctx, first.ID, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(ctx, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted route lookup = %v, want not found", err)
	}
}
