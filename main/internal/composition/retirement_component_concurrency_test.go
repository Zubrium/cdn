//go:build full

package composition

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/main/internal/retirement"
	"github.com/Zubrium/cdn/pkg/contracts"
)

const (
	retirementRacePageID  = "d52f65f0-582b-4a43-8eac-6bcfdab8a250"
	retirementRaceRouteID = "569c6480-5d11-4e56-aeb3-130fcab8cb43"
)

func TestRetirePageSameKeyConcurrentRequestUsesCommittedReceipt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	store := newRetirementReceiptGateStore()
	starter := &retirementRaceStarter{keys: make(map[string]struct{})}
	service, err := retirement.NewService(retirement.Config{
		Store: store, Starter: starter, MaxAttempts: 3,
		Routes: map[string][]string{retirementRacePageID: {retirementRaceRouteID}},
	})
	if err != nil {
		t.Fatal(err)
	}

	pageMu := sync.Mutex{}
	page := contracts.AdminWebsitePage{
		ID: retirementRacePageID, Revision: 7,
		LifecycleState: contracts.RetirementPageStateActive,
	}
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 4},
		contracts.RetirementWebsiteReadOperation().Key,
		contracts.RetirementWebsiteTransitionOperation().Key,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, contracts.RetirementWebsiteReadOperation(),
		func(_ context.Context, request contracts.OrchestrationObjectRequest) (contracts.AdminWebsitePage, error) {
			pageMu.Lock()
			defer pageMu.Unlock()
			if request.ID != page.ID {
				return contracts.AdminWebsitePage{}, contracts.ErrAdminWebsiteNotFound
			}
			return page, nil
		}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, contracts.RetirementWebsiteTransitionOperation(),
		func(_ context.Context, request contracts.RetirementWebsiteTransitionRequest) (contracts.AdminWebsitePage, error) {
			pageMu.Lock()
			defer pageMu.Unlock()
			if request.PageID != page.ID || request.ExpectedRevision != page.Revision ||
				page.LifecycleState != contracts.RetirementPageStateActive ||
				request.LifecycleState != contracts.RetirementPageStateRetiring {
				return contracts.AdminWebsitePage{}, contracts.ErrAdminWebsiteConflict
			}
			page.Revision++
			page.LifecycleState = request.LifecycleState
			page.RetirementJobID = request.RetirementJobID
			return page, nil
		}); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := dispatcher.Close(context.Background()); err != nil {
			t.Errorf("close DataBus dispatcher: %v", err)
		}
	}()

	component := &retirementComponent{
		core:    &coreComponent{dispatcher: dispatcher},
		service: service,
	}
	request := contracts.RetirePageRequest{
		PageID: retirementRacePageID, IfMatch: `"7"`,
		IdempotencyKey: "retirement-same-key-race",
	}
	type result struct {
		job contracts.PageRetirement
		err error
	}
	firstResult := make(chan result, 1)
	go func() {
		job, err := component.retirePage(ctx, request)
		firstResult <- result{job: job, err: err}
	}()

	select {
	case <-store.firstReceiptMiss:
	case <-ctx.Done():
		t.Fatal("first request did not reach the receipt-miss barrier")
	}

	secondResult := make(chan result, 1)
	go func() {
		job, err := component.retirePage(ctx, request)
		secondResult <- result{job: job, err: err}
	}()

	var second result
	select {
	case second = <-secondResult:
	case <-ctx.Done():
		t.Fatal("winning request did not commit and return")
	}
	if second.err != nil || second.job.ID == "" {
		t.Fatalf("winning request: job=%+v err=%v", second.job, second.err)
	}
	close(store.releaseFirstReceiptMiss)

	var first result
	select {
	case first = <-firstResult:
	case <-ctx.Done():
		t.Fatal("racing request did not finish")
	}
	if first.err != nil {
		t.Fatalf("same-key race returned an error instead of the committed receipt: %v", first.err)
	}
	if first.job.ID != second.job.ID || first.job.PageID != second.job.PageID {
		t.Fatalf("parallel requests returned different jobs: first=%+v second=%+v", first.job, second.job)
	}
	if keys := starter.uniqueKeys(); len(keys) != 1 {
		t.Fatalf("parallel requests started %d distinct workflows, want one idempotent workflow key: %v", len(keys), keys)
	}
	job, exists, err := service.FindReceipt(ctx, request)
	if err != nil || !exists || job.ID != first.job.ID {
		t.Fatalf("durable receipt = %+v, exists=%v, err=%v", job, exists, err)
	}
}

type retirementReceiptGateStore struct {
	contracts.RecordDataStore

	mu                      sync.Mutex
	records                 map[contracts.RecordKey]contracts.Record
	gateFirstReceiptMiss    atomic.Bool
	firstReceiptMiss        chan struct{}
	releaseFirstReceiptMiss chan struct{}
}

func newRetirementReceiptGateStore() *retirementReceiptGateStore {
	store := &retirementReceiptGateStore{
		records:                 make(map[contracts.RecordKey]contracts.Record),
		firstReceiptMiss:        make(chan struct{}),
		releaseFirstReceiptMiss: make(chan struct{}),
	}
	store.gateFirstReceiptMiss.Store(true)
	return store
}

func (store *retirementReceiptGateStore) Get(ctx context.Context, key contracts.RecordKey) (contracts.Record, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Record{}, err
	}
	store.mu.Lock()
	record, exists := store.records[key]
	store.mu.Unlock()
	if exists {
		return record, nil
	}
	if strings.HasPrefix(key.RecordKey, "idem/") && store.gateFirstReceiptMiss.CompareAndSwap(true, false) {
		close(store.firstReceiptMiss)
		select {
		case <-store.releaseFirstReceiptMiss:
		case <-ctx.Done():
			return contracts.Record{}, ctx.Err()
		}
	}
	return contracts.Record{}, contracts.ErrRecordNotFound
}

func (store *retirementReceiptGateStore) Put(ctx context.Context, key contracts.RecordKey, value contracts.RecordValue, expected int64) (contracts.Record, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Record{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	current, exists := store.records[key]
	if expected == 0 && exists || expected > 0 && (!exists || current.Revision != expected) {
		return contracts.Record{}, contracts.ErrRecordConflict
	}
	revision := int64(1)
	if exists {
		revision = current.Revision + 1
	}
	record := contracts.Record{
		Payload: append([]byte(nil), value.Payload...), PayloadVersion: value.PayloadVersion,
		IndexData: append([]byte(nil), value.IndexData...), Revision: revision,
	}
	store.records[key] = record
	return record, nil
}

func (store *retirementReceiptGateStore) Batch(ctx context.Context, mutations []contracts.RecordMutation) error {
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

type retirementRaceStarter struct {
	mu   sync.Mutex
	keys map[string]struct{}
}

func (starter *retirementRaceStarter) Start(_ context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	if input.IdempotencyKey == "" {
		return contracts.WorkflowStartReceipt{}, errors.New("workflow key is empty")
	}
	starter.mu.Lock()
	starter.keys[input.IdempotencyKey] = struct{}{}
	starter.mu.Unlock()
	return contracts.WorkflowStartReceipt{State: "running"}, nil
}

func (starter *retirementRaceStarter) uniqueKeys() []string {
	starter.mu.Lock()
	defer starter.mu.Unlock()
	keys := make([]string, 0, len(starter.keys))
	for key := range starter.keys {
		keys = append(keys, key)
	}
	return keys
}
