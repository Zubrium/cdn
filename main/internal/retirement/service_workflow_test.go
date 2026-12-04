package retirement

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type retirementStartFunc func(context.Context, contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error)

func (f retirementStartFunc) Start(ctx context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	return f(ctx, input)
}

func TestRetirementLaunchPreservesCompletionAndRecoversStartFailure(t *testing.T) {
	for _, completed := range []bool{true, false} {
		t.Run(map[bool]string{true: "completion before start error", false: "successful retry"}[completed], func(t *testing.T) {
			ctx := context.Background()
			var service *Service
			starter := retirementStartFunc(func(ctx context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
				if completed {
					payload, err := contracts.DecodePayload[contracts.RetirementWorkflowPayload](input.Payload)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := service.SetJobState(ctx, payload.JobID, 0, stateSucceeded); err != nil {
						t.Fatal(err)
					}
					return contracts.WorkflowStartReceipt{}, errors.New("ambiguous start error")
				}
				return contracts.WorkflowStartReceipt{State: "running"}, nil
			})
			var err error
			service, err = NewService(Config{Store: newRetirementMemoryStore(), Starter: starter, MaxAttempts: 3,
				Routes: map[string][]string{retirePageID: {retireRouteA}}})
			if err != nil {
				t.Fatal(err)
			}
			job, err := service.Prepare(ctx, contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey})
			if err != nil {
				t.Fatal(err)
			}
			if !completed {
				key := jobKey(job.ID)
				record, err := service.config.Store.Get(ctx, key)
				if err != nil {
					t.Fatal(err)
				}
				if err := service.markLaunchOutcome(ctx, key, record.Revision, job, stateRetryable); err != nil {
					t.Fatal(err)
				}
			}
			_, launchErr := service.Launch(ctx, job)
			if (launchErr != nil) != completed {
				t.Fatalf("Launch error = %v", launchErr)
			}
			current, err := service.LoadJob(ctx, job.ID, job.PageID)
			if err != nil {
				t.Fatal(err)
			}
			want := stateRunning
			if completed {
				want = stateSucceeded
			}
			if current.State != want {
				t.Fatalf("state = %s, want %s", current.State, want)
			}
		})
	}
}

type raceRetirementStore struct {
	*retirementMemoryStore
	afterRead func()
}

func (store *raceRetirementStore) Get(ctx context.Context, key contracts.RecordKey) (contracts.Record, error) {
	record, err := store.retirementMemoryStore.Get(ctx, key)
	if store.afterRead != nil {
		hook := store.afterRead
		store.afterRead = nil
		hook()
	}
	return record, err
}

func TestRetirementRetryDoesNotOverwriteConcurrentCompletion(t *testing.T) {
	ctx := context.Background()
	store := &raceRetirementStore{retirementMemoryStore: newRetirementMemoryStore()}
	starter := &retirementStarter{}
	service, err := NewService(Config{Store: store, Starter: starter, MaxAttempts: 3,
		Routes: map[string][]string{retirePageID: {retireRouteA}}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.Prepare(ctx, contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetJobState(ctx, job.ID, 0, stateRetryable); err != nil {
		t.Fatal(err)
	}
	store.afterRead = func() {
		if _, err := service.SetJobState(ctx, job.ID, 0, stateSucceeded); err != nil {
			t.Fatal(err)
		}
	}
	result, err := service.Retry(ctx, job.ID)
	if err != nil || result.State != stateSucceeded || len(starter.inputs) != 0 {
		t.Fatalf("concurrent completion: result=%+v starts=%d err=%v", result, len(starter.inputs), err)
	}
}

func TestRetirementDifferentIdempotencyKeysRaceCommitsOnlyOneJob(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store := newDifferentKeyRetirementRaceStore()
	service, err := NewService(Config{
		Store: store, Starter: &retirementStarter{}, MaxAttempts: 3,
		Routes: map[string][]string{retirePageID: {retireRouteA}},
	})
	if err != nil {
		t.Fatal(err)
	}
	firstRequest := contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: "retire-first-key"}
	secondRequest := contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: "retire-second-key"}
	type result struct {
		job Job
		err error
	}
	firstResult := make(chan result, 1)
	go func() {
		job, err := service.Prepare(ctx, firstRequest)
		firstResult <- result{job: job, err: err}
	}()
	select {
	case <-store.firstReceiptMiss:
	case <-ctx.Done():
		t.Fatal("first request did not reach the receipt-miss barrier")
	}

	secondJob, err := service.Prepare(ctx, secondRequest)
	if err != nil {
		t.Fatalf("second request should win the atomic tombstone claim: %v", err)
	}
	store.releaseFirstReceiptMissOnce.Do(func() { close(store.releaseFirstReceiptMiss) })
	var first result
	select {
	case first = <-firstResult:
	case <-ctx.Done():
		t.Fatal("first request did not observe the committed page tombstone")
	}
	if !errors.Is(first.err, ErrConflict) {
		t.Fatalf("different-key loser error = %v, want ErrConflict", first.err)
	}
	if secondJob.ID == "" || secondJob.PageID != retirePageID {
		t.Fatalf("winning durable job = %+v", secondJob)
	}
	if _, exists, err := service.FindReceipt(ctx, secondRequest); err != nil || !exists {
		t.Fatalf("winning receipt exists=%v err=%v", exists, err)
	}
	if _, exists, err := service.FindReceipt(ctx, firstRequest); err != nil || exists {
		t.Fatalf("losing receipt exists=%v err=%v", exists, err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.records) != 3 {
		t.Fatalf("committed records = %d, want one job, one receipt, and one tombstone", len(store.records))
	}
}

type differentKeyRetirementRaceStore struct {
	*retirementMemoryStore
	mu                          sync.Mutex
	firstReceiptMiss            chan struct{}
	releaseFirstReceiptMiss     chan struct{}
	firstMissOnce               sync.Once
	releaseFirstReceiptMissOnce sync.Once
	receiptGateArmed            bool
}

func newDifferentKeyRetirementRaceStore() *differentKeyRetirementRaceStore {
	return &differentKeyRetirementRaceStore{
		retirementMemoryStore: newRetirementMemoryStore(),
		firstReceiptMiss:      make(chan struct{}), releaseFirstReceiptMiss: make(chan struct{}),
		receiptGateArmed: true,
	}
}

func (store *differentKeyRetirementRaceStore) Get(ctx context.Context, key contracts.RecordKey) (contracts.Record, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Record{}, err
	}
	store.mu.Lock()
	record, exists := store.records[key]
	gate := !exists && store.receiptGateArmed && strings.HasPrefix(key.RecordKey, "idem/")
	if gate {
		store.receiptGateArmed = false
	}
	store.mu.Unlock()
	if exists {
		return record, nil
	}
	if gate {
		store.firstMissOnce.Do(func() { close(store.firstReceiptMiss) })
		select {
		case <-store.releaseFirstReceiptMiss:
		case <-ctx.Done():
			return contracts.Record{}, ctx.Err()
		}
	}
	return contracts.Record{}, contracts.ErrRecordNotFound
}

func (store *differentKeyRetirementRaceStore) Batch(ctx context.Context, mutations []contracts.RecordMutation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, mutation := range mutations {
		current, exists := store.records[mutation.Key]
		if mutation.ExpectedRevision == 0 && exists ||
			mutation.ExpectedRevision > 0 && (!exists || current.Revision != mutation.ExpectedRevision) {
			return contracts.ErrRecordConflict
		}
	}
	for _, mutation := range mutations {
		store.records[mutation.Key] = contracts.Record{
			Payload: append([]byte(nil), mutation.Value.Payload...), PayloadVersion: mutation.Value.PayloadVersion,
			IndexData: append([]byte(nil), mutation.Value.IndexData...), Revision: 1,
		}
	}
	return nil
}

func TestRetirementCompletedJobRejectsLateStateRegression(t *testing.T) {
	ctx := context.Background()
	store := newRetirementMemoryStore()
	service, err := NewService(Config{Store: store, Starter: &retirementStarter{}, MaxAttempts: 3,
		Routes: map[string][]string{retirePageID: {retireRouteA}}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.Prepare(ctx, contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetJobState(ctx, job.ID, 0, stateSucceeded); err != nil {
		t.Fatal(err)
	}
	key := jobKey(job.ID)
	before, err := store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{stateRetryable, stateRunning, stateSucceeded} {
		current, err := service.SetJobState(ctx, job.ID, 0, state)
		if err != nil || current.State != stateSucceeded {
			t.Fatalf("late %s: job=%+v err=%v", state, current, err)
		}
	}
	after, err := store.Get(ctx, key)
	if err != nil || before.Revision != after.Revision {
		t.Fatalf("completed job was rewritten: %d -> %d, %v", before.Revision, after.Revision, err)
	}
}

type retirementMemoryStore struct {
	records map[contracts.RecordKey]contracts.Record
}

func newRetirementMemoryStore() *retirementMemoryStore {
	return &retirementMemoryStore{records: make(map[contracts.RecordKey]contracts.Record)}
}

func (store *retirementMemoryStore) Get(_ context.Context, key contracts.RecordKey) (contracts.Record, error) {
	record, ok := store.records[key]
	if !ok {
		return contracts.Record{}, contracts.ErrRecordNotFound
	}
	return record, nil
}
func (store *retirementMemoryStore) GetExpired(ctx context.Context, key contracts.RecordKey) (contracts.Record, error) {
	return store.Get(ctx, key)
}
func (store *retirementMemoryStore) Put(_ context.Context, key contracts.RecordKey, value contracts.RecordValue, expected int64) (contracts.Record, error) {
	current, exists := store.records[key]
	if expected == 0 && exists || expected > 0 && (!exists || current.Revision != expected) {
		return contracts.Record{}, contracts.ErrRecordConflict
	}
	revision := int64(1)
	if exists {
		revision = current.Revision + 1
	}
	record := contracts.Record{Payload: append([]byte(nil), value.Payload...), PayloadVersion: value.PayloadVersion,
		IndexData: append([]byte(nil), value.IndexData...), Revision: revision}
	store.records[key] = record
	return record, nil
}
func (store *retirementMemoryStore) Delete(_ context.Context, key contracts.RecordKey, expected int64) error {
	current, exists := store.records[key]
	if !exists || (expected > 0 && current.Revision != expected) {
		return contracts.ErrRecordConflict
	}
	delete(store.records, key)
	return nil
}
func (store *retirementMemoryStore) Batch(ctx context.Context, mutations []contracts.RecordMutation) error {
	for _, mutation := range mutations {
		if _, err := store.Put(ctx, mutation.Key, *mutation.Value, mutation.ExpectedRevision); err != nil {
			return err
		}
	}
	return nil
}
func (store *retirementMemoryStore) List(context.Context, string, string, string, string, []contracts.RecordSelector, int) ([]contracts.RecordKey, []contracts.Record, string, error) {
	return nil, nil, "", nil
}
func (store *retirementMemoryStore) ListExpired(context.Context, string, string, string, string, int) ([]contracts.RecordKey, []contracts.Record, string, error) {
	return nil, nil, "", nil
}
func (store *retirementMemoryStore) MaxPageSize() int     { return 100 }
func (store *retirementMemoryStore) MaxBatchSize() int    { return 100 }
func (store *retirementMemoryStore) MaxPayloadBytes() int { return 1 << 20 }
func (store *retirementMemoryStore) MaxIndexBytes() int   { return 1 << 16 }
func (store *retirementMemoryStore) MaxBatchBytes() int   { return 4 << 20 }

type retirementStarter struct {
	inputs []contracts.WorkflowStartInput
}

func (starter *retirementStarter) Start(_ context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	starter.inputs = append(starter.inputs, input)
	return contracts.WorkflowStartReceipt{State: "running"}, nil
}

func TestRetirementPrepareLaunchIsIdempotentAndRejectsUnknownPage(t *testing.T) {
	starter := &retirementStarter{}
	service, err := NewService(Config{
		Store: newRetirementMemoryStore(), Starter: starter, MaxAttempts: 3,
		Routes: map[string][]string{retirePageID: {retireRouteA, retireRouteB}},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey}
	job, err := service.Prepare(context.Background(), request)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	repeated, err := service.Prepare(context.Background(), request)
	if err != nil || repeated.ID != job.ID {
		t.Fatalf("Prepare idempotency = %+v, %v", repeated, err)
	}
	if _, err := service.Prepare(context.Background(), contracts.RetirePageRequest{
		PageID: "11111111-1111-4111-8111-111111111111", IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey,
	}); err == nil {
		t.Fatal("accepted an unregistered page")
	}
	view, err := service.Launch(context.Background(), job)
	if err != nil || view.ID != job.ID {
		t.Fatalf("Launch = %+v, %v", view, err)
	}
	if len(starter.inputs) != 1 || starter.inputs[0].OperationID != contracts.RetirementStartOperationID {
		t.Fatalf("workflow starts: %+v", starter.inputs)
	}
	payload, err := contracts.DecodePayload[contracts.RetirementWorkflowPayload](starter.inputs[0].Payload)
	if err != nil {
		t.Fatal(err)
	}
	if payload.PageID != retirePageID || len(payload.Routes) != 2 || payload.ExpectedRevision != retireExpectedRev {
		t.Fatalf("root payload = %+v", payload)
	}
}

func TestRetirementRouteAndFinalizeStateTransitions(t *testing.T) {
	service, err := NewService(Config{
		Store: newRetirementMemoryStore(), Starter: &retirementStarter{}, MaxAttempts: 3,
		Routes: map[string][]string{retirePageID: {retireRouteA, retireRouteB}},
	})
	if err != nil {
		t.Fatal(err)
	}
	request := contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey}
	job, err := service.Prepare(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := service.RecordRoute(ctx, job.ID, retireRouteA, 0, routeStateRemoved, 1, ""); err != nil {
		t.Fatalf("RecordRoute: %v", err)
	}
	if err := service.RecordRoute(ctx, job.ID, retireRouteB, 0, routeStateRetryable, 0, "unavailable"); err != nil {
		t.Fatalf("RecordRoute: %v", err)
	}
	if err := service.MarkRetryable(ctx, job.ID, 0); err != nil {
		t.Fatalf("MarkRetryable: %v", err)
	}
	view, err := service.Retry(ctx, job.ID)
	if err != nil || view.State != stateRunning {
		t.Fatalf("Retry = %+v, %v", view, err)
	}
	if err := service.RecordRoute(ctx, job.ID, retireRouteB, 1, routeStateRemoved, 1, ""); err != nil {
		t.Fatalf("RecordRoute retry: %v", err)
	}
	updated, err := service.SetJobState(ctx, job.ID, 1, stateSucceeded)
	if err != nil || updated.State != stateSucceeded {
		t.Fatalf("SetJobState = %+v, %v", updated, err)
	}
	view = JobView(updated)
	for _, route := range view.Routes {
		if route.State != routeStateRemoved {
			t.Fatalf("route %s = %s", route.RouteID, route.State)
		}
	}
}

func TestRetirementRouteSuccessSurvivesLateFailure(t *testing.T) {
	ctx := context.Background()
	service, err := NewService(Config{Store: newRetirementMemoryStore(), Starter: &retirementStarter{}, MaxAttempts: 3,
		Routes: map[string][]string{retirePageID: {retireRouteA, retireRouteB}}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.Prepare(ctx, contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RecordRoute(ctx, job.ID, retireRouteA, 0, routeStateRemoved, 42, ""); err != nil {
		t.Fatal(err)
	}
	key := jobKey(job.ID)
	before, err := service.config.Store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RecordRoute(ctx, job.ID, retireRouteA, 0, routeStateRetryable, 0, "late_error"); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordRoute(ctx, job.ID, retireRouteA, 0, routeStateRemoved, 0, ""); err != nil {
		t.Fatal(err)
	}
	after, err := service.config.Store.Get(ctx, key)
	if err != nil || before.Revision != after.Revision {
		t.Fatalf("duplicate outcomes changed record revision: %d -> %d (%v)", before.Revision, after.Revision, err)
	}
	current, err := service.LoadJob(ctx, job.ID, retirePageID)
	if err != nil {
		t.Fatal(err)
	}
	if route := current.Routes[0]; route.State != routeStateRemoved || route.Revision != 42 || route.ErrorCode != "" {
		t.Fatalf("successful route regressed after a late outcome: %+v", route)
	}
}

func TestRetirementRetryUsesNewAttemptForOnlyUnwithdrawnRoutes(t *testing.T) {
	ctx := context.Background()
	var inputs []contracts.WorkflowStartInput
	loseReply := false
	starter := retirementStartFunc(func(_ context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
		inputs = append(inputs, input)
		if loseReply {
			return contracts.WorkflowStartReceipt{}, errors.New("start reply lost")
		}
		return contracts.WorkflowStartReceipt{State: "running"}, nil
	})
	service, err := NewService(Config{Store: newRetirementMemoryStore(), Starter: starter, MaxAttempts: 3,
		Routes: map[string][]string{retirePageID: {retireRouteA, retireRouteB}}})
	if err != nil {
		t.Fatal(err)
	}
	request := contracts.RetirePageRequest{PageID: retirePageID, IfMatch: retireIfMatch, IdempotencyKey: retireIdemKey}
	initial, err := service.RetirePage(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RecordRoute(ctx, initial.ID, retireRouteA, 0, routeStateRemoved, 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordRoute(ctx, initial.ID, retireRouteB, 0, routeStateRetryable, 0, "revision_conflict"); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRetryable(ctx, initial.ID, 0); err != nil {
		t.Fatal(err)
	}
	loseReply = true
	if _, err := service.Retry(ctx, initial.ID); err == nil {
		t.Fatal("expected lost start reply")
	}
	loseReply = false
	recovered, err := service.Retry(ctx, initial.ID)
	if err != nil || recovered.ID != initial.ID || recovered.State != stateRunning {
		t.Fatalf("retry recovery: %+v, %v", recovered, err)
	}
	if err := service.MarkRetryable(ctx, initial.ID, 0); err != nil {
		t.Fatal(err)
	}
	current, err := service.LoadJob(ctx, initial.ID, retirePageID)
	if err != nil || current.State != stateRunning {
		t.Fatalf("late result from previous attempt changed the job: %+v, %v", current, err)
	}
	if len(inputs) != 3 || inputs[0].IdempotencyKey == inputs[1].IdempotencyKey ||
		inputs[1].IdempotencyKey != inputs[2].IdempotencyKey || string(inputs[1].Payload) != string(inputs[2].Payload) {
		t.Fatal("expected a new attempt with stable replay")
	}
	retry, err := contracts.DecodePayload[contracts.RetirementWorkflowPayload](inputs[1].Payload)
	if err != nil || retry.JobID != initial.ID || len(retry.Routes) != 1 || retry.Routes[0] != retireRouteB {
		t.Fatalf("retry must keep the job identity and target only the failed route: %+v, %v", retry, err)
	}
}
