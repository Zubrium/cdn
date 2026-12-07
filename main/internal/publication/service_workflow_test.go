package publication

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workflow "github.com/Zubrium/cdn/pkg/contracts"
)

func TestPublicationFailureCodesAreBoundedAndDoNotExposeDependencyErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{ErrStale, "stale_build_input"},
		{ErrConflict, "router_cas_conflict"},
		{ErrInvalid, "invalid_target"},
		{errors.New("postgres password=secret host=internal"), "publication_failed"},
		{errors.New("/private/path/with/customer/data: read failed"), "publication_failed"},
	} {
		if got := errorCode(tc.err); got != tc.want {
			t.Errorf("error code = %q, want %q", got, tc.want)
		}
	}
}

func TestPublicationActivationRevisionIsStableAcrossRetry(t *testing.T) {
	ctx := context.Background()
	service, err := NewService(Config{Store: newMemoryRecordStore(), Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Publish(ctx, Trigger{Locale: testLocale, ContentPublicationRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
	if err != nil {
		t.Fatal(err)
	}
	payload := workflow.PublicationActivatePayload{RunID: run.RunID, RouteID: testRouteA, Locale: testLocale,
		ArtifactManifestFileID: workflow.PublicationArtifactFileID(run.RunID, testRouteA, testLocale), IdempotencyKey: testKey}
	if err := service.updateTarget(ctx, run.RunID, testRouteA, testLocale, func(target *targetRecord) {
		target.State = stateBuilt
		target.ArtifactManifestFileID = payload.ArtifactManifestFileID
	}); err != nil {
		t.Fatal(err)
	}
	for _, observed := range []int64{7, 8, 12} {
		revision, err := service.ReserveActivationRevision(ctx, payload, observed)
		if err != nil || revision != 7 {
			t.Fatalf("observed=%d reserved=%d err=%v", observed, revision, err)
		}
	}
}

func TestDocumentShellPublicationIsStableAndRetryIsPinnedAndIdempotent(t *testing.T) {
	ctx := context.Background()
	store := newMemoryRecordStore()
	starter := &recordingWorkflowStarter{}
	service, err := NewService(Config{Store: store, Starter: starter, MaxAttempts: 3, Targets: []Target{
		{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale},
		{RouteID: testRouteB, PageSnapshotID: testSnapshotID, Locale: testLocale},
	}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.PublishDocumentShell(ctx, testLocale, 4, 9, testDocumentShellRevision, testDocumentShellDigest, testKey)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.PublishDocumentShell(ctx, testLocale, 11, 12, testDocumentShellRevision, testDocumentShellDigest, "other-publication-key-123456")
	if err != nil || second.RunID != first.RunID || second.DocumentShellRevision != testDocumentShellRevision || second.DocumentShellDigest != testDocumentShellDigest || len(starter.inputs) != 1 {
		t.Fatalf("shell publication replay changed the durable run: first=%+v second=%+v starts=%d err=%v", first, second, len(starter.inputs), err)
	}
	runs, err := service.ListDocumentShellPublications(ctx, testDocumentShellRevision, testDocumentShellDigest)
	if err != nil || len(runs) != 1 || runs[0].RunID != first.RunID {
		t.Fatalf("shell publication status = %+v, err=%v", runs, err)
	}
	if err := service.FailTarget(ctx, first.RunID, testRouteA, testLocale, 0, ErrStale); err != nil {
		t.Fatal(err)
	}
	if _, err := service.FinalizeRun(ctx, first.RunID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RetryDocumentShell(ctx, first.RunID, testDocumentShellRevision, strings.Repeat("b", 64), "shell-retry-0000001"); !errors.Is(err, ErrStale) {
		t.Fatalf("retry with different shell digest = %v, want stale", err)
	}
	retried, err := service.RetryDocumentShell(ctx, first.RunID, testDocumentShellRevision, testDocumentShellDigest, "shell-retry-0000001")
	if err != nil || retried.State != stateRunning || len(starter.inputs) != 2 {
		t.Fatalf("pinned shell retry = %+v, starts=%d err=%v", retried, len(starter.inputs), err)
	}
	replayed, err := service.RetryDocumentShell(ctx, first.RunID, testDocumentShellRevision, testDocumentShellDigest, "shell-retry-0000001")
	if err != nil || replayed.RunID != retried.RunID || len(starter.inputs) != 2 {
		t.Fatalf("retry idempotency replay = %+v, starts=%d err=%v", replayed, len(starter.inputs), err)
	}
}

func TestBuiltArtifactFileIDReturnsServerIssuedFileInsteadOfRequestKey(t *testing.T) {
	ctx := context.Background()
	service, err := NewService(Config{Store: newMemoryRecordStore(), Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Publish(ctx, Trigger{Locale: testLocale, ContentPublicationRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
	if err != nil {
		t.Fatal(err)
	}
	issued := "55555555-5555-4555-8555-555555555555"
	if issued == workflow.PublicationArtifactFileID(run.RunID, testRouteA, testLocale) {
		t.Fatal("test issued ID must differ from the deterministic Core request key")
	}
	if err := service.updateTarget(ctx, run.RunID, testRouteA, testLocale, func(target *targetRecord) {
		target.State = stateBuilt
		target.ArtifactManifestFileID = issued
	}); err != nil {
		t.Fatal(err)
	}
	got, err := service.BuiltArtifactFileID(ctx, run.RunID, testRouteA, testLocale)
	if err != nil || got != issued {
		t.Fatalf("BuiltArtifactFileID = %q, %v; want %q", got, err, issued)
	}
}

func TestBuiltArtifactFileIDRejectsSlotWithoutCompletedBuild(t *testing.T) {
	ctx := context.Background()
	service, err := NewService(Config{Store: newMemoryRecordStore(), Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Publish(ctx, Trigger{Locale: testLocale, ContentPublicationRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.BuiltArtifactFileID(ctx, run.RunID, testRouteA, testLocale); !errors.Is(err, ErrStale) {
		t.Fatalf("pending slot error = %v, want ErrStale", err)
	}
}

func TestPublicationLateFailureDoesNotOverwriteSuccessfulTarget(t *testing.T) {
	ctx := context.Background()
	service, err := NewService(Config{Store: newMemoryRecordStore(), Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Publish(ctx, Trigger{Locale: testLocale, ContentPublicationRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.updateTarget(ctx, run.RunID, testRouteA, testLocale, func(target *targetRecord) { target.State = stateSuccess }); err != nil {
		t.Fatal(err)
	}
	key := targetDataKey(run.RunID, testRouteA, testLocale)
	before, _, err := service.loadTarget(ctx, key, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.FailTarget(ctx, run.RunID, testRouteA, testLocale, 0, errors.New("late failure")); err != nil {
		t.Fatal(err)
	}
	after, target, err := service.loadTarget(ctx, key, run.RunID)
	if err != nil || target.State != stateSuccess || target.ErrorCode != "" || after.Revision != before.Revision {
		t.Fatalf("successful target regressed: %+v, revisions %d -> %d, err=%v", target, before.Revision, after.Revision, err)
	}
}

type publicationRaceStore struct {
	*memoryRecordStore
	afterRead func(contractsKey workflow.RecordKey)
}

func (store *publicationRaceStore) Get(ctx context.Context, key workflow.RecordKey) (workflow.Record, error) {
	record, err := store.memoryRecordStore.Get(ctx, key)
	if store.afterRead != nil {
		hook := store.afterRead
		store.afterRead = nil
		hook(key)
	}
	return record, err
}

func TestPublicationFailureCASDoesNotOverwriteConcurrentSuccess(t *testing.T) {
	ctx := context.Background()
	store := &publicationRaceStore{memoryRecordStore: newMemoryRecordStore()}
	service, err := NewService(Config{Store: store, Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Publish(ctx, Trigger{Locale: testLocale, ContentPublicationRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
	if err != nil {
		t.Fatal(err)
	}
	store.afterRead = func(_ workflow.RecordKey) {
		if err := service.updateTarget(ctx, run.RunID, testRouteA, testLocale, func(target *targetRecord) { target.State = stateSuccess }); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.FailTarget(ctx, run.RunID, testRouteA, testLocale, 0, errors.New("late failure")); !errors.Is(err, ErrConflict) {
		t.Fatalf("want CAS conflict: %v", err)
	}
	_, target, err := service.loadTarget(ctx, targetDataKey(run.RunID, testRouteA, testLocale), run.RunID)
	if err != nil || target.State != stateSuccess {
		t.Fatalf("concurrent success lost: %+v %v", target, err)
	}
}

func TestFinishBuildRejectsConflictingExistingArtifactWithoutChangingTarget(t *testing.T) {
	ctx := context.Background()
	service, err := NewService(Config{Store: newMemoryRecordStore(), Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Publish(ctx, Trigger{Locale: testLocale, ContentPublicationRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
	if err != nil {
		t.Fatal(err)
	}
	payload := workflow.PublicationBuildPayload{RunID: run.RunID, RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale,
		ContentPublicationRevision: 4, DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey}
	if err := service.BeginBuild(ctx, payload); err != nil {
		t.Fatal(err)
	}
	artifact := artifactRecord{Kind: recordTypeArtifact, RunID: run.RunID, RouteID: testRouteA, Locale: testLocale,
		SnapshotID: testSnapshotID, InputDigest: "old-digest", ArtifactManifestFileID: workflow.PublicationArtifactFileID(run.RunID, testRouteA, testLocale)}
	value, err := encodeModuleData(artifact, artifactIndex(artifact))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.config.Store.Put(ctx, artifactDataKey(run.RunID, testRouteA, testLocale), *value, 0); err != nil {
		t.Fatal(err)
	}
	result := workflow.PublicationBuildResult{Format: workflow.PublicationBuildResultFormat, RunID: run.RunID, RouteID: testRouteA,
		RoutePath: "/", RouteRevision: 1, Locale: testLocale, SnapshotID: testSnapshotID,
		InputDigest: "new-digest", ArtifactManifestFileID: artifact.ArtifactManifestFileID}
	if err := service.FinishBuild(ctx, payload, result); !errors.Is(err, ErrStale) {
		t.Fatalf("conflicting artifact accepted: %v", err)
	}
	_, target, err := service.loadTarget(ctx, targetDataKey(run.RunID, testRouteA, testLocale), run.RunID)
	if err != nil || target.State != stateRunning || target.InputDigest != "" {
		t.Fatalf("target changed on conflict: %+v %v", target, err)
	}
}

type workflowStartFunc func(context.Context, workflow.WorkflowStartInput) (workflow.WorkflowStartReceipt, error)

type concurrentPublicationStore struct{ *memoryRecordStore }

func (store *concurrentPublicationStore) Batch(ctx context.Context, mutations []workflow.RecordMutation) error {
	if err := store.memoryRecordStore.Batch(ctx, mutations); err != nil {
		return err
	}
	// Model a competing request committing the same run before this call's CAS.
	return workflow.ErrRecordConflict
}

func TestPublishRecoversConcurrentIdenticalRunCreation(t *testing.T) {
	starter := &recordingWorkflowStarter{}
	service, err := NewService(Config{Store: &concurrentPublicationStore{newMemoryRecordStore()}, Starter: starter, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	trigger := Trigger{Locale: testLocale, ContentPublicationRevision: 4, SystemModelRevision: 9,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey}
	result, err := service.Publish(context.Background(), trigger)
	if err != nil || result.RunID == "" || result.State != stateRunning || len(starter.inputs) != 1 {
		t.Fatalf("concurrent replay = %+v, starts=%d, error=%v", result, len(starter.inputs), err)
	}
}

func TestPublishLeavesNoRunWhenLocaleHasNoTrustedTargets(t *testing.T) {
	store := newMemoryRecordStore()
	starter := &recordingWorkflowStarter{}
	service, err := NewService(Config{Store: store, Starter: starter, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: "fr-FR"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Publish(context.Background(), Trigger{
		Locale: testLocale, ContentPublicationRevision: 3, SystemModelRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: "no-target-locale",
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("publish without locale target error = %v", err)
	}
	if len(store.records) != 0 || len(starter.inputs) != 0 {
		t.Fatalf("no-target locale created records=%d workflows=%d", len(store.records), len(starter.inputs))
	}
}

type rejectBuildBatchStore struct {
	*memoryRecordStore
	reject bool
}

func (store *rejectBuildBatchStore) Batch(ctx context.Context, mutations []workflow.RecordMutation) error {
	if store.reject {
		return workflow.ErrRecordConflict
	}
	return store.memoryRecordStore.Batch(ctx, mutations)
}

func TestFinishBuildLeavesTargetUnchangedWhenAtomicBatchFails(t *testing.T) {
	ctx := context.Background()
	store := &rejectBuildBatchStore{memoryRecordStore: newMemoryRecordStore()}
	service, err := NewService(Config{Store: store, Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	run, err := service.Publish(ctx, Trigger{Locale: testLocale, ContentPublicationRevision: 4,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
	if err != nil {
		t.Fatal(err)
	}
	payload := workflow.PublicationBuildPayload{RunID: run.RunID, RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale,
		ContentPublicationRevision: 4, DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey}
	if err := service.BeginBuild(ctx, payload); err != nil {
		t.Fatal(err)
	}
	store.reject = true
	result := workflow.PublicationBuildResult{Format: workflow.PublicationBuildResultFormat, RunID: run.RunID, RouteID: testRouteA,
		RoutePath: "/", RouteRevision: 1, Locale: testLocale, SnapshotID: testSnapshotID,
		InputDigest: "digest", ArtifactManifestFileID: workflow.PublicationArtifactFileID(run.RunID, testRouteA, testLocale)}
	if err := service.FinishBuild(ctx, payload, result); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	_, target, err := service.loadTarget(ctx, targetDataKey(run.RunID, testRouteA, testLocale), run.RunID)
	if err != nil || target.State != stateRunning || target.InputDigest != "" {
		t.Fatalf("target changed on failed batch: %+v %v", target, err)
	}
	if _, err := service.loadArtifact(ctx, run.RunID, testRouteA, testLocale); !errors.Is(err, workflow.ErrRecordNotFound) {
		t.Fatalf("artifact unexpectedly stored: %v", err)
	}
}

func (f workflowStartFunc) Start(ctx context.Context, input workflow.WorkflowStartInput) (workflow.WorkflowStartReceipt, error) {
	return f(ctx, input)
}

func TestPublishReportsCurrentStateWhenWorkflowCompletesDuringStart(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "completed"}[complete], func(t *testing.T) {
			var service *Service
			starter := workflowStartFunc(func(ctx context.Context, input workflow.WorkflowStartInput) (workflow.WorkflowStartReceipt, error) {
				if complete {
					var payload workflow.PublicationWorkflowPayload
					if err := json.Unmarshal(input.Payload, &payload); err != nil {
						t.Fatal(err)
					}
					if err := service.updateTarget(ctx, payload.RunID, testRouteA, testLocale, func(target *targetRecord) { target.State = stateSuccess }); err != nil {
						t.Fatal(err)
					}
					if _, err := service.FinalizeRun(ctx, payload.RunID, 0); err != nil {
						t.Fatal(err)
					}
				}
				return workflow.WorkflowStartReceipt{State: "running"}, nil
			})
			var err error
			service, err = NewService(Config{Store: newMemoryRecordStore(), Starter: starter, MaxAttempts: 3,
				Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
			if err != nil {
				t.Fatal(err)
			}
			result, err := service.Publish(context.Background(), Trigger{Locale: testLocale, ContentPublicationRevision: 4,
				DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey})
			if err != nil {
				t.Fatal(err)
			}
			want := stateRunning
			if complete {
				want = stateSuccess
			}
			_, _, stored, err := service.loadRun(context.Background(), result.RunID)
			if err != nil || result.State != want || stored.State != want {
				t.Fatalf("response=%s stored=%s want=%s err=%v", result.State, stored.State, want, err)
			}
		})
	}
}

func TestBuildAndActivationRejectSubstitutedServerOwnedValues(t *testing.T) {
	store := newMemoryRecordStore()
	service, err := NewService(Config{
		Store: store, Starter: &recordingWorkflowStarter{}, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}},
	})
	if err != nil {
		t.Fatal(err)
	}
	trigger := Trigger{Locale: testLocale, ContentPublicationRevision: 4, SystemModelRevision: 9,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey}
	result, err := service.Publish(context.Background(), trigger)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	build := workflow.PublicationBuildPayload{
		RunID: result.RunID, RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale,
		ContentPublicationRevision: 4, SystemModelRevision: 9, DocumentShellRevision: testDocumentShellRevision,
		DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey,
	}
	substituted := build
	substituted.PageSnapshotID = "55555555-5555-4555-8555-555555555555"
	if err := service.BeginBuild(context.Background(), substituted); err == nil {
		t.Fatal("build accepted a substituted snapshot")
	}
	substituted = build
	substituted.RouteID = testRouteB
	if err := service.BeginBuild(context.Background(), substituted); err == nil {
		t.Fatal("build accepted a substituted route")
	}
	substituted = build
	substituted.Locale = "fr-FR"
	if err := service.BeginBuild(context.Background(), substituted); err == nil {
		t.Fatal("build accepted a substituted locale")
	}
	if err := service.BeginBuild(context.Background(), build); err != nil {
		t.Fatalf("BeginBuild: %v", err)
	}
	artifactID := workflow.PublicationArtifactFileID(result.RunID, testRouteA, testLocale)
	buildResult := workflow.PublicationBuildResult{
		Format: workflow.PublicationBuildResultFormat, RunID: result.RunID, RouteID: testRouteA,
		RoutePath: "/", RouteRevision: 1, Locale: testLocale, SnapshotID: testSnapshotID,
		InputDigest: "digest", ArtifactManifestFileID: artifactID,
	}
	if err := service.FinishBuild(context.Background(), build, buildResult); err != nil {
		t.Fatalf("FinishBuild: %v", err)
	}
	if err := service.FinishBuild(context.Background(), build, buildResult); err != nil {
		t.Fatalf("FinishBuild replay: %v", err)
	}
	activation := workflow.PublicationActivatePayload{
		RunID: result.RunID, RouteID: testRouteA, Locale: testLocale,
		ArtifactManifestFileID: artifactID, IdempotencyKey: testKey,
	}
	substitutedActivation := activation
	substitutedActivation.ArtifactManifestFileID = "66666666-6666-4666-8666-666666666666"
	if err := service.BeginActivation(context.Background(), substitutedActivation); err == nil {
		t.Fatal("activation accepted a substituted artifact")
	}
	if err := service.BeginActivation(context.Background(), activation); err != nil {
		t.Fatalf("BeginActivation: %v", err)
	}
	if err := service.FinishActivation(context.Background(), activation, workflow.PublicationActivateResult{
		Format: workflow.PublicationActivateResultFormat, RunID: result.RunID, RouteID: testRouteA,
		Locale: testLocale, ArtifactManifestFileID: artifactID, Revision: 2,
	}); err != nil {
		t.Fatalf("FinishActivation: %v", err)
	}
	final, err := service.FinalizeRun(context.Background(), result.RunID, 0)
	if err != nil || final.State != stateSuccess {
		t.Fatalf("FinalizeRun = %+v, %v", final, err)
	}
}

// A delivery replay may arrive after the graph has already finished with
// failed targets. The original run is still a confirmed delivery.
func TestPublishReplayKeepsFinalizedFailure(t *testing.T) {
	ctx := context.Background()
	starter := &recordingWorkflowStarter{}
	service, err := NewService(Config{Store: newMemoryRecordStore(), Starter: starter, MaxAttempts: 3,
		Targets: []Target{{RouteID: testRouteA, PageSnapshotID: testSnapshotID, Locale: testLocale}}})
	if err != nil {
		t.Fatal(err)
	}
	trigger := Trigger{Locale: testLocale, ContentPublicationRevision: 9,
		DocumentShellRevision: testDocumentShellRevision, DocumentShellDigest: testDocumentShellDigest, IdempotencyKey: testKey}
	run, err := service.Publish(ctx, trigger)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.FailTarget(ctx, run.RunID, testRouteA, testLocale, 0, ErrStale); err != nil {
		t.Fatal(err)
	}
	if _, err := service.FinalizeRun(ctx, run.RunID, 0); err != nil {
		t.Fatal(err)
	}
	replay, err := service.Publish(ctx, trigger)
	if err != nil || replay.RunID != run.RunID || !replay.WorkflowStarted || replay.State != stateFailed || len(starter.inputs) != 1 {
		t.Fatalf("replay=%+v starts=%d err=%v", replay, len(starter.inputs), err)
	}
}
