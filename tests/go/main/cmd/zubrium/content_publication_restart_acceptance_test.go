//go:build publication_delivery_acceptance

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	content "github.com/Zubrium/cdn/engines/content"
	"github.com/Zubrium/cdn/engines/content/domain"
	"github.com/Zubrium/cdn/engines/content/repository"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

var errPublicationStartReplyLost = errors.New("injected loss of workflow start reply")

type restartWorkflowStarter struct {
	client    *core.WorkflowClient
	mu        sync.Mutex
	receipt   core.WorkflowReceipt
	receipts  []core.WorkflowReceipt
	loseReply bool
}

func (starter *restartWorkflowStarter) Start(ctx context.Context, request contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	receipt, err := starter.client.Start(ctx, core.WorkflowStartRequest{
		OperationID: request.OperationID, ContractVersion: request.ContractVersion,
		IdempotencyKey: request.IdempotencyKey, Payload: request.Payload,
	})
	if err != nil {
		return contracts.WorkflowStartReceipt{}, err
	}
	starter.mu.Lock()
	starter.receipt = receipt
	starter.receipts = append(starter.receipts, receipt)
	starter.mu.Unlock()
	if starter.loseReply {
		return contracts.WorkflowStartReceipt{}, errPublicationStartReplyLost
	}
	return contracts.WorkflowStartReceipt{WorkflowID: receipt.WorkflowID, RootTaskID: receipt.RootTaskID, State: receipt.State, Created: receipt.Created}, nil
}

func (starter *restartWorkflowStarter) snapshots() (core.WorkflowReceipt, []core.WorkflowReceipt) {
	starter.mu.Lock()
	defer starter.mu.Unlock()
	return starter.receipt, append([]core.WorkflowReceipt(nil), starter.receipts...)
}

type concurrentPublicationGetBarrier struct {
	contracts.RecordDataStore
	mu    sync.Mutex
	gets  int
	ready chan struct{}
}

func (store *concurrentPublicationGetBarrier) Get(ctx context.Context, key contracts.RecordKey) (contracts.Record, error) {
	store.mu.Lock()
	store.gets++
	get := store.gets
	if get == 2 {
		close(store.ready)
	}
	store.mu.Unlock()
	if get <= 2 {
		select {
		case <-store.ready:
		case <-ctx.Done():
			return contracts.Record{}, ctx.Err()
		}
	}
	return store.RecordDataStore.Get(ctx, key)
}

// This scenario restarts the Core runtime and recreates the Content repository
// and publication service over the same disposable PostgreSQL database.
func TestContentPublicationDeliveryRestart(t *testing.T) {
	env := websitePersistenceEnvironment(t)
	db := assertDisposableDatabase(t, "WEBSITE_TEST_POSTGRES_DSN", env.runtimeDSN)
	if db.Hostname() != "127.0.0.1" || db.Port() == "" || db.Port() != os.Getenv("QA_PG_PORT") ||
		db.Path != "/zubrium_core_qa_platform" || env.s3Bucket != "zubrium-core-qa-"+env.runID ||
		os.Getenv("WEBSITE_TEST_S3_MOCK") == "1" {
		t.Fatal("requires the run-specific Docker QA stack on explicit loopback ports")
	}
	websiteProxyPrivateS3Checks(t, &env)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	config := websiteRuntimeConfig(env, websiteRunBootstrapSecret(env.runID))
	const locale = "en-US"
	fingerprint := sha256.Sum256([]byte("publication-delivery-" + env.runID))
	shellHash := sha256.Sum256([]byte("document-shell-" + env.runID))
	shellDigest := hex.EncodeToString(shellHash[:])
	routeID, snapshotID := uuid.NewString(), uuid.NewString()

	start := func(loseReply bool) (*core.Runtime, *repository.Repository, *publication.Service, *restartWorkflowStarter, contracts.RecordDataStore, func(context.Context) error) {
		t.Helper()
		runtime, _, err := core.Start(ctx, config)
		if err != nil {
			t.Fatalf("start disposable Core: %v", err)
		}
		var closeOnce sync.Once
		var closeErr error
		closeRuntime := func(ctx context.Context) error {
			closeOnce.Do(func() { closeErr = runtime.CloseContext(ctx) })
			return closeErr
		}
		t.Cleanup(func() {
			closeCtx, finish := context.WithTimeout(context.Background(), 15*time.Second)
			defer finish()
			if err := closeRuntime(closeCtx); err != nil {
				t.Errorf("close disposable Core: %v", err)
			}
		})
		for _, name := range []string{"coordinator", content.RecordDescriptor().OwnerID, publication.ModuleDataDescriptor().OwnerID} {
			if err := runtime.Registry().Register(name); err != nil {
				t.Fatal(err)
			}
		}
		contentStore, err := websiteAcceptanceRecordStore(t, runtime, content.RecordDescriptor())
		if err != nil {
			t.Fatal(err)
		}
		queue, err := repository.New(contentStore)
		if err != nil {
			t.Fatal(err)
		}
		publicationStore, err := websiteAcceptanceRecordStore(t, runtime, publication.ModuleDataDescriptor())
		if err != nil {
			t.Fatal(err)
		}
		if err := runtime.Coordinator().Start(ctx, core.CoordinatorRuntimeConfig{
			Fingerprint: hex.EncodeToString(fingerprint[:]), InstanceLease: 30 * time.Second, HeartbeatInterval: 5 * time.Second,
			RetryBase: time.Second, RetryMaximum: 2 * time.Second, MaxAttempts: 3, MaxWorkflowTasks: 32, MaxChildrenPerTask: 8,
			WorkflowRetention: time.Hour, ShutdownTimeout: 15 * time.Second, TaskClasses: []string{"engine.publication"}, Admissions: core.UniformAdmission([]string{"engine.publication"}, core.AdmissionPolicy{Mode: core.AllowQueued, Freshness: core.FreshnessPolicy{Mode: core.KeepUntilComplete}, MaxPending: 1024}),
		}); err != nil {
			t.Fatalf("start isolated Coordinator: %v", err)
		}
		client, err := runtime.Coordinator().WorkflowClient("engine.publication")
		if err != nil {
			t.Fatal(err)
		}
		starter := &restartWorkflowStarter{client: client, loseReply: loseReply}
		publisher, err := publication.NewService(publication.Config{
			Store: publicationStore, Starter: starter, MaxAttempts: 3,
			Targets: []publication.Target{{Locale: locale, RouteID: routeID, PageSnapshotID: snapshotID}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return runtime, queue, publisher, starter, publicationStore, closeRuntime
	}

	_, queue, publisher, lost, _, closeFirst := start(true)
	initial, err := queue.Create(ctx, domain.StoredWorkspace{Aggregate: domain.Aggregate{
		SnapshotID: domain.GlobalScopeID, Locale: locale, Records: []domain.Record{},
	}})
	if err != nil {
		t.Fatalf("create fixture Workspace on fresh database: %v", err)
	}
	history := domain.Publication{ID: uuid.NewString(), Locale: locale, ContentRevision: 1, CreatedAt: time.Now().UTC(),
		Records: []domain.Record{}, Selections: []domain.Selection{}}
	initial.Aggregate.Revision, initial.Aggregate.PublishedRevision = 1, 1
	intent := domain.PublicationIntent{Locale: locale, ContentRevision: 1, SystemModelRevision: 2,
		WorkflowKey: "publication-delivery-" + env.runID, State: "pending"}
	initial.PublicationIntent = &intent
	if _, err := queue.Commit(ctx, initial.StoreRevision, initial, &history); err != nil {
		t.Fatalf("commit Content and outbox: %v", err)
	}
	// Leave a newer locale publication pending as well. Recovery must retain
	// and enumerate the older unfinished intent instead of replacing it.
	secondWorkspace, err := queue.Get(ctx, locale)
	if err != nil {
		t.Fatalf("load workspace for second publication: %v", err)
	}
	secondWorkspace.Aggregate.Revision = 2
	secondWorkspace.Aggregate.PublishedRevision = 2
	secondHistory := domain.Publication{ID: uuid.NewString(), Locale: locale, ContentRevision: 2, CreatedAt: time.Now().UTC(),
		Records: []domain.Record{}, Selections: []domain.Selection{}}
	secondIntent := domain.PublicationIntent{Locale: locale, ContentRevision: 2, SystemModelRevision: 2,
		WorkflowKey: "publication-concurrent-" + env.runID, State: "pending"}
	secondWorkspace.PublicationIntent = &secondIntent
	if _, err := queue.Commit(ctx, secondWorkspace.StoreRevision, secondWorkspace, &secondHistory); err != nil {
		t.Fatalf("commit second Content publication: %v", err)
	}
	trigger := publication.Trigger{Locale: intent.Locale, ContentPublicationRevision: intent.ContentRevision,
		SystemModelRevision: intent.SystemModelRevision, DocumentShellRevision: 1, DocumentShellDigest: shellDigest, IdempotencyKey: intent.WorkflowKey}
	_, err = publisher.Publish(ctx, trigger)
	lostReceipt, _ := lost.snapshots()
	if !errors.Is(err, errPublicationStartReplyLost) || !lostReceipt.Created {
		t.Fatalf("expected persisted workflow and lost reply, got %v (created=%v)", err, lostReceipt.Created)
	}
	if err := closeFirst(ctx); err != nil {
		t.Fatal(err)
	}

	_, queue, publisher, recovered, publicationStore, _ := start(false)
	items, _, err := queue.ListPendingPublicationIntents(ctx, "", 8)
	if err != nil || len(items) != 2 {
		t.Fatalf("pending after restart: items=%d err=%v", len(items), err)
	}
	var item, secondItem domain.StoredPublicationIntent
	for _, pending := range items {
		switch pending.Intent.ContentRevision {
		case intent.ContentRevision:
			item = pending
		case secondIntent.ContentRevision:
			secondItem = pending
		}
	}
	if item.Intent != intent || secondItem.Intent != secondIntent {
		t.Fatalf("pending intents were not both preserved: %+v", items)
	}
	result, err := publisher.Publish(ctx, publication.Trigger{Locale: item.Intent.Locale, ContentPublicationRevision: item.Intent.ContentRevision,
		SystemModelRevision: item.Intent.SystemModelRevision, DocumentShellRevision: 1, DocumentShellDigest: shellDigest, IdempotencyKey: item.Intent.WorkflowKey})
	recoveredReceipt, _ := recovered.snapshots()
	if err != nil || !result.WorkflowStarted || recoveredReceipt.Created ||
		recoveredReceipt.WorkflowID != lostReceipt.WorkflowID || recoveredReceipt.RootTaskID != lostReceipt.RootTaskID {
		t.Fatalf("expected reuse of original durable workflow and root: started=%v created=%v err=%v", result.WorkflowStarted, recoveredReceipt.Created, err)
	}
	for i := 0; i < 2; i++ {
		if err := queue.MarkPublicationIntentDelivered(ctx, locale, intent.ContentRevision, item.StoreRevision, result.RunID); err != nil {
			t.Fatalf("acknowledge attempt %d: %v", i, err)
		}
	}
	items, _, err = queue.ListPendingPublicationIntents(ctx, "", 8)
	if err != nil || len(items) != 1 || items[0].Intent != secondIntent {
		t.Fatalf("pending after older-intent acknowledgement: items=%d err=%v", len(items), err)
	}
	persisted, err := queue.GetHistoryByContentRevision(ctx, locale, intent.ContentRevision)
	if err != nil || persisted.ID != history.ID {
		t.Fatalf("publication history changed: %v", err)
	}

	// A concurrent first delivery for a later revision must converge through
	// the real Core module-data CAS and Coordinator idempotency contract.
	secondTrigger := publication.Trigger{Locale: locale, ContentPublicationRevision: secondItem.Intent.ContentRevision,
		SystemModelRevision: secondItem.Intent.SystemModelRevision, DocumentShellRevision: 1, DocumentShellDigest: shellDigest, IdempotencyKey: secondItem.Intent.WorkflowKey}
	barrierStore := &concurrentPublicationGetBarrier{RecordDataStore: publicationStore, ready: make(chan struct{})}
	concurrentPublisher, err := publication.NewService(publication.Config{
		Store: barrierStore, Starter: recovered, MaxAttempts: 3,
		Targets: []publication.Target{{Locale: locale, RouteID: routeID, PageSnapshotID: snapshotID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	type publishResult struct {
		result publication.Result
		err    error
	}
	concurrent := make(chan publishResult, 2)
	for range 2 {
		go func() {
			result, err := concurrentPublisher.Publish(ctx, secondTrigger)
			concurrent <- publishResult{result: result, err: err}
		}()
	}
	firstConcurrent, secondConcurrent := <-concurrent, <-concurrent
	if firstConcurrent.err != nil || secondConcurrent.err != nil ||
		firstConcurrent.result.RunID == "" || firstConcurrent.result.RunID != secondConcurrent.result.RunID ||
		!firstConcurrent.result.WorkflowStarted || !secondConcurrent.result.WorkflowStarted {
		t.Fatalf("concurrent durable publication did not converge: first=%+v second=%+v", firstConcurrent, secondConcurrent)
	}
	_, allReceipts := recovered.snapshots()
	if len(allReceipts) < 2 {
		t.Fatalf("expected at least one fresh coordinator start, got %d receipts", len(allReceipts))
	}
	concurrentReceipts := allReceipts[1:]
	if len(concurrentReceipts) > 2 || concurrentReceipts[0].WorkflowID != concurrentReceipts[len(concurrentReceipts)-1].WorkflowID ||
		concurrentReceipts[0].RootTaskID != concurrentReceipts[len(concurrentReceipts)-1].RootTaskID {
		t.Fatalf("concurrent starts produced different workflow receipts: %+v", concurrentReceipts)
	}
	created := 0
	for _, receipt := range concurrentReceipts {
		if receipt.Created {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("Coordinator created %d workflows for one idempotency identity", created)
	}
	for i := 0; i < 2; i++ {
		if err := queue.MarkPublicationIntentDelivered(ctx, locale, secondItem.Intent.ContentRevision, secondItem.StoreRevision, firstConcurrent.result.RunID); err != nil {
			t.Fatalf("acknowledge newer intent attempt %d: %v", i, err)
		}
	}
	items, _, err = queue.ListPendingPublicationIntents(ctx, "", 8)
	if err != nil || len(items) != 0 {
		t.Fatalf("pending after reconciliation: items=%d err=%v", len(items), err)
	}
}
