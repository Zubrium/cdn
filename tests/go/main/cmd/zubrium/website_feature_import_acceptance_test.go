//go:build website_acceptance

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	websiteengine "github.com/Zubrium/cdn/engines/website"
	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/composition"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/workers/archive"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

// TestWebsiteFeatureImportAcceptance is the executable WEB-012 check. It uses
// only disposable PostgreSQL/S3 inputs and never skips when they are missing.
func TestWebsiteFeatureImportAcceptance(t *testing.T) {
	t.Run("WEB-012", func(t *testing.T) {
		env := websitePersistenceEnvironment(t)
		mock := httptest.NewServer(newWeb012S3Handler(env.s3Bucket))
		t.Cleanup(mock.Close)
		env.s3Endpoint = mock.URL
		env.s3AccessKey = "test-access"
		env.s3SecretKey = "test-secret"
		env.insecureS3HTTP = true

		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		// The disposable PostgreSQL instance may be reused between RED/GREEN
		// runs. A deterministic run-scoped bootstrap credential keeps the same
		// Core identity valid without touching existing records.
		bootstrap := websiteRunBootstrapSecret(env.runID)
		config := websiteRuntimeConfig(env, bootstrap)
		config.AccessGroups["features"] = core.AccessLevelWrite
		runtime, secret, err := core.Start(ctx, config)
		if err != nil {
			t.Fatalf("start disposable Core: %v", err)
		}
		credential := secret
		if credential == "" {
			credential = bootstrap
		}
		t.Cleanup(func() {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer closeCancel()
			if err := runtime.CloseContext(closeCtx); err != nil {
				t.Errorf("close disposable Core: %v", err)
			}
		})

		if err := runtime.Registry().Register("coordinator"); err != nil {
			t.Fatalf("register disposable Coordinator: %v", err)
		}
		if err := runtime.Registry().Register(websiteengine.RecordDescriptor().OwnerID); err != nil {
			t.Fatalf("register Website module: %v", err)
		}
		if err := runtime.Registry().Register(archive.DataModuleID); err != nil {
			t.Fatalf("register Archive module: %v", err)
		}
		websiteData, err := websiteAcceptanceRecordStore(t, runtime, websiteengine.RecordDescriptor())
		if err != nil {
			t.Fatalf("register Website module data: %v", err)
		}
		archiveData, err := websiteAcceptanceRecordStore(t, runtime, archive.DataDescriptor())
		if err != nil {
			t.Fatalf("register Archive module data: %v", err)
		}

		identity := runtime.Identity()
		serviceSession, _, err := identity.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate service identity: %v", err)
		}
		files := runtime.Files()
		fileSet, err := files.CreateManagedFileSet(ctx, serviceSession, "web012", "archive", "features")
		if err != nil {
			t.Fatalf("create run-owned target FileSet: %v", err)
		}
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			current, err := files.GetManagedFileSet(cleanupCtx, serviceSession, fileSet.ID)
			if err != nil {
				return
			}
			if err := files.DeleteManagedFileSet(cleanupCtx, serviceSession, fileSet.ID, current.Revision); err != nil {
				t.Errorf("delete run-owned FileSet: %v", err)
			}
		})

		staging := t.TempDir()
		if err := os.Chmod(staging, 0o700); err != nil {
			t.Fatalf("secure run-owned archive staging: %v", err)
		}
		failures := &web012FailureInjector{sourceDeleteFailures: map[string]int{}}
		coreFiles := &web012CoreFiles{testCoreFilesAdapter: testCoreFilesAdapter{files: files, session: serviceSession}, failures: failures}
		handler, err := archive.NewHandler(coreFiles, archive.Config{
			Limits: archive.Limits{
				MaxArchiveBytes: 1 << 20, MaxEntries: 16, MaxEntryBytes: 1 << 16,
				MaxExpandedBytes: 1 << 18, MaxCompressionRatio: 100,
			},
			StagingDir:      staging,
			TargetFileSetID: fileSet.ID,
			OutputGroups:    []string{"features"},
			Progress:        archiveData,
			Index:           coreFiles,
		})
		if err != nil {
			t.Fatalf("construct real Archive handler: %v", err)
		}
		var serviceHandle atomic.Pointer[websiteapp.Service]
		archiveHandler := func(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
			request, err := contracts.DecodePayload[archive.RequestV2](task.Payload)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			finalize, err := websiteworkflow.NewFeatureImportFinalizeChild(request.CorrelationID, 2)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			outcome, err := handler.WorkerHandlerV2(ctx, task)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			outcome.Children = append(outcome.Children, finalize)
			return outcome, nil
		}
		finalizeHandler := func(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
			request, err := contracts.DecodePayload[websiteworkflow.FeatureImportFinalizePayload](task.Payload)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			service := serviceHandle.Load()
			if service == nil {
				return contracts.OperationOutcome{}, fmt.Errorf("feature import service is not initialized")
			}
			authCtx, err := service.Authenticate(ctx, credential)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			job, err := service.GetFeatureImport(authCtx, request.JobID)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			if job.State != "ready" && job.State != "failed" {
				return contracts.OperationOutcome{}, fmt.Errorf("feature import did not reach a terminal state")
			}
			result, err := json.Marshal(websiteworkflow.FeatureImportFinalizeOutcome{
				Format: websiteworkflow.FeatureImportFinalizeResult, JobID: job.ID, State: job.State,
			})
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			return contracts.OperationOutcome{Result: result}, nil
		}
		operationKey := contracts.Key{ID: archive.OperationID, Version: archive.FeatureImportContractVersionV2}
		finalizeKey := contracts.Key{ID: websiteworkflow.FeatureImportFinalizeOperationID, Version: websiteworkflow.FeatureImportFinalizeVersion}
		bindings := map[contracts.Key]composition.TaskOperationBinding{
			operationKey: {TaskClass: archive.DataModuleID, Handler: archiveHandler},
			finalizeKey:  {TaskClass: websiteworkflow.ComponentID, Handler: finalizeHandler},
		}
		dispatcher := websiteAcceptanceExecutor(t, bindings)
		fingerprint := sha256.Sum256([]byte("web012-" + env.runID))
		coordinatorConfig := core.CoordinatorRuntimeConfig{
			Fingerprint: hex.EncodeToString(fingerprint[:]), InstanceLease: 30 * time.Second,
			HeartbeatInterval: 5 * time.Second,
			RetryBase:         50 * time.Millisecond, RetryMaximum: 250 * time.Millisecond,
			MaxAttempts: 2, MaxWorkflowTasks: 16, MaxChildrenPerTask: 4,
			WorkflowRetention: 24 * time.Hour, ShutdownTimeout: 15 * time.Second,
			TaskClasses: []string{archive.DataModuleID, websiteworkflow.ComponentID}, Admissions: core.UniformAdmission([]string{archive.DataModuleID, websiteworkflow.ComponentID}, core.AdmissionPolicy{Mode: core.AllowQueued, Freshness: core.FreshnessPolicy{Mode: core.KeepUntilComplete}, MaxPending: 1024}),
			Pools: websiteAcceptancePools(t, dispatcher, bindings,
				composition.TaskPoolSpec{ClassID: archive.DataModuleID, Concurrency: 2, LeaseDuration: 10 * time.Second, TaskTimeout: 30 * time.Second, PollInterval: 50 * time.Millisecond},
				composition.TaskPoolSpec{ClassID: websiteworkflow.ComponentID, Concurrency: 2, LeaseDuration: 10 * time.Second, TaskTimeout: 30 * time.Second, PollInterval: 50 * time.Millisecond}),
		}
		if err := runtime.Coordinator().Start(ctx, coordinatorConfig); err != nil {
			t.Fatalf("start disposable Coordinator: %v", err)
		}
		t.Cleanup(func() {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer stopCancel()
			if err := runtime.Coordinator().Stop(stopCtx); err != nil {
				t.Errorf("stop disposable Coordinator: %v", err)
			}
		})
		if err := runtime.Coordinator().Activate(ctx); err != nil {
			t.Fatalf("activate disposable Coordinator: %v", err)
		}
		ports, err := composition.NewWebsiteCorePorts(runtime, credential, []string{"features"})
		if err != nil {
			t.Fatalf("build Website module DataBus ports: %v", err)
		}
		workflow := composition.NewWebsiteWorkflowClient(runtime, archive.DataModuleID, credential, []string{"features"})
		service, err := websiteapp.NewService(websiteapp.Config{
			AccessGroup: "features", CoordinatorAccessGroup: "features",
			Files: ports.Files, Workflow: workflow, Sessions: ports.Sessions,
			FeatureImportOperationID: archive.OperationID, FeatureImportContractVersion: archive.FeatureImportContractVersionV2,
			FeatureImportFileSetID: fileSet.ID,
		}, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("construct Website service: %v", err)
		}
		serviceHandle.Store(service)
		writeCtx, err := service.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate Website service: %v", err)
		}

		validZIP := web012FeatureZIP(t, "web012-valid", "1.2.3")
		archiveTaskIDs := make([]string, 0, 12)
		validSource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-valid", validZIP)
		failures.sourceDeleteFailures[validSource] = 1
		validKey := env.runID + "-valid-key"
		job, err := service.BeginFeatureImport(writeCtx, websiteapi.ImportFeatureRequest{
			SourceFileID: validSource, IdempotencyKey: validKey, ExpectedSHA256: web012Digest(validZIP),
		})
		if err != nil || job.ID == "" {
			t.Fatalf("BeginFeatureImport = %+v, %v", job, err)
		}
		ready := web012AwaitImport(t, ctx, service, writeCtx, job.ID)
		if ready.State != "ready" || !ready.SourceDeleted {
			t.Fatalf("feature import did not become ready: %+v", ready)
		}
		if failures.deleteAttempts(validSource) < 2 {
			t.Fatalf("source cleanup was not retried after partial progress: attempts=%d", failures.deleteAttempts(validSource))
		}
		if creates := coreFiles.createCount(validSource); creates != 2 {
			t.Fatalf("recovery created %d output files, want exactly 2", creates)
		}
		validIdentity := web012ImportTaskIdentity(t, ctx, websiteData, job.ID)
		archiveTaskIDs = append(archiveTaskIDs, validIdentity.RootTaskID)

		replay, err := service.BeginFeatureImport(writeCtx, websiteapi.ImportFeatureRequest{
			SourceFileID: validSource, IdempotencyKey: validKey, ExpectedSHA256: web012Digest(validZIP),
		})
		if err != nil || replay.ID != job.ID {
			t.Fatalf("same-key replay = %+v, %v; want job %s", replay, err, job.ID)
		}
		conflictSource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-conflict", validZIP)
		if _, err := service.BeginFeatureImport(writeCtx, websiteapi.ImportFeatureRequest{
			SourceFileID: conflictSource, IdempotencyKey: validKey, ExpectedSHA256: web012Digest(validZIP),
		}); err == nil || !isWebsiteConflict(err) {
			t.Fatalf("conflicting fingerprint = %v, want Website ErrConflict", err)
		}

		setFiles, _, err := files.ListFileSet(ctx, serviceSession, fileSet.ID, "", 100)
		if err != nil {
			t.Fatalf("list target FileSet after recovery: %v", err)
		}
		for _, file := range setFiles {
			if file.ID == validSource {
				t.Fatal("source archive remained in target FileSet after recovery")
			}
		}
		if outputs := web012ArchiveOutputCount(t, ctx, files, serviceSession, fileSet.ID, validSource); outputs != 2 {
			t.Fatalf("valid import created %d outputs, want exactly 2", outputs)
		}
		if _, err := websiteData.Get(ctx, websiterepo.FeatureVersionKey("web012-valid", "1.2.3")); err != nil {
			t.Fatalf("ready feature version is missing: %v", err)
		}

		invalidZIP := []byte("not a ZIP archive")
		invalidSource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-invalid", invalidZIP)
		invalidKey := env.runID + "-invalid-key"
		invalidJob, err := service.BeginFeatureImport(writeCtx, websiteapi.ImportFeatureRequest{
			SourceFileID: invalidSource, IdempotencyKey: invalidKey,
		})
		if err != nil || invalidJob.ID == "" {
			t.Fatalf("BeginFeatureImport(invalid) = %+v, %v", invalidJob, err)
		}
		rejected := web012AwaitFailure(t, ctx, service, writeCtx, invalidJob.ID)
		if rejected.State != "failed" {
			t.Fatalf("invalid archive state = %q, want failed", rejected.State)
		}
		if _, err := websiteData.Get(ctx, websiterepo.FeatureVersionKey("web012-valid", "9.9.9")); err == nil {
			t.Fatal("invalid archive produced a ready feature version")
		}
		if creates := coreFiles.createCount(invalidSource); creates != 0 {
			t.Fatalf("invalid archive created %d output files", creates)
		}
		invalidIdentity := web012ImportTaskIdentity(t, ctx, websiteData, invalidJob.ID)
		archiveTaskIDs = append(archiveTaskIDs, invalidIdentity.RootTaskID)
		t.Run("WORKER-ARCHIVE-001", func(t *testing.T) {
			// Use one real feature ZIP exactly at its byte, entry-count, per-file
			// and expanded-size limits, then lower each individual limit by one.
			boundaryZIP := web012FeatureZIP(t, "web012-boundary", "1.0.0")
			inspectionLimits := archive.Limits{
				MaxArchiveBytes: 1 << 20, MaxEntries: 16, MaxEntryBytes: 1 << 16,
				MaxExpandedBytes: 1 << 18, MaxCompressionRatio: 100,
			}
			entries, err := archive.Inspect(ctx, bytes.NewReader(boundaryZIP), int64(len(boundaryZIP)), inspectionLimits)
			if err != nil || len(entries) != 2 {
				t.Fatalf("inspect boundary fixture: entries=%+v err=%v", entries, err)
			}
			maxEntryBytes := int64(0)
			var expandedBytes int64
			for _, entry := range entries {
				if entry.Size > maxEntryBytes {
					maxEntryBytes = entry.Size
				}
				expandedBytes += entry.Size
			}
			exactLimits := archive.Limits{
				MaxArchiveBytes: int64(len(boundaryZIP)), MaxEntries: len(entries),
				MaxEntryBytes: maxEntryBytes, MaxExpandedBytes: expandedBytes,
				MaxCompressionRatio: 100,
			}
			newBoundaryHandler := func(testingT *testing.T, limits archive.Limits) *archive.Handler {
				testingT.Helper()
				candidate, err := archive.NewHandler(coreFiles, archive.Config{
					Limits: limits, StagingDir: staging, TargetFileSetID: fileSet.ID,
					OutputGroups: []string{"features"}, Progress: archiveData, Index: coreFiles,
				})
				if err != nil {
					testingT.Fatalf("construct Archive boundary handler: %v", err)
				}
				return candidate
			}
			boundarySource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-at-limits", boundaryZIP)
			boundaryTaskID := uuid.NewString()
			archiveTaskIDs = append(archiveTaskIDs, boundaryTaskID)
			if _, err := newBoundaryHandler(t, exactLimits).Import(ctx, archive.Request{
				TaskID: boundaryTaskID, SourceFileID: boundarySource,
			}); err != nil {
				t.Fatalf("Archive rejected ZIP exactly at configured limits: %v", err)
			}
			if outputs := web012ArchiveOutputCount(t, ctx, files, serviceSession, fileSet.ID, boundarySource); outputs != 2 {
				t.Fatalf("Archive at-limit run committed %d outputs, want 2", outputs)
			}
			cases := []struct {
				name   string
				change func(*archive.Limits)
			}{
				{name: "archive bytes plus one", change: func(limits *archive.Limits) { limits.MaxArchiveBytes-- }},
				{name: "entry count plus one", change: func(limits *archive.Limits) { limits.MaxEntries-- }},
				{name: "per-file bytes plus one", change: func(limits *archive.Limits) { limits.MaxEntryBytes-- }},
				{name: "expanded bytes plus one", change: func(limits *archive.Limits) { limits.MaxExpandedBytes-- }},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					limits := exactLimits
					tc.change(&limits)
					sourceID := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-over-limit-"+strings.ReplaceAll(tc.name, " ", "-"), boundaryZIP)
					taskID := uuid.NewString()
					archiveTaskIDs = append(archiveTaskIDs, taskID)
					if _, err := newBoundaryHandler(t, limits).Import(ctx, archive.Request{
						TaskID: taskID, SourceFileID: sourceID,
					}); err == nil {
						t.Fatal("Archive accepted an input one unit above its configured limit")
					}
					if outputs := web012ArchiveOutputCount(t, ctx, files, serviceSession, fileSet.ID, sourceID); outputs != 0 {
						t.Fatalf("over-limit Archive run committed %d outputs", outputs)
					}
					if creates := coreFiles.createCount(sourceID); creates != 0 {
						t.Fatalf("over-limit Archive run called Core file creation %d times", creates)
					}
				})
			}
			stagingEntries, err := os.ReadDir(staging)
			if err != nil || len(stagingEntries) != 0 {
				t.Fatalf("Archive limit checks left staging entries: %v err=%v", stagingEntries, err)
			}
		})

		restartJobID := ""
		restartKey := env.runID + "-cancel-restart-key"
		t.Run("WORKER-ARCHIVE-002", func(t *testing.T) {
			// Stop Core's durable worker while it is blocked reading an archive.
			// The worker context must cancel the extraction; after its task lease
			// expires, starting Coordinator again must replay the same durable task
			// and commit each output exactly once.
			restartZIP := web012FeatureZIP(t, "web012-restart", "1.0.0")
			restartSource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-restart", restartZIP)
			readGate := &web012ReadGate{started: make(chan struct{}), cancelled: make(chan error, 1)}
			coreFiles.setReadGate(restartSource, readGate)
			restartJob, err := service.BeginFeatureImport(writeCtx, websiteapi.ImportFeatureRequest{
				SourceFileID: restartSource, IdempotencyKey: restartKey, ExpectedSHA256: web012Digest(restartZIP),
			})
			if err != nil || restartJob.ID == "" {
				t.Fatalf("BeginFeatureImport(restart) = %+v, %v", restartJob, err)
			}
			restartJobID = restartJob.ID
			beforeRestart := web012ImportTaskIdentity(t, ctx, websiteData, restartJob.ID)
			archiveTaskIDs = append(archiveTaskIDs, beforeRestart.RootTaskID)
			select {
			case <-readGate.started:
			case <-ctx.Done():
				t.Fatalf("Archive worker did not begin reading before Coordinator stop: %v", ctx.Err())
			case <-time.After(30 * time.Second):
				t.Fatal("Archive worker did not enter the controlled source read")
			}
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 20*time.Second)
			if err := runtime.Coordinator().Stop(stopCtx); err != nil {
				stopCancel()
				t.Fatalf("stop Coordinator during Archive extraction: %v", err)
			}
			stopCancel()
			select {
			case cancelErr := <-readGate.cancelled:
				if !errors.Is(cancelErr, context.Canceled) {
					t.Fatalf("Archive worker read ended with %v, want context.Canceled", cancelErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Coordinator stop did not cancel the in-flight Archive read")
			}
			coreFiles.clearReadGate(restartSource)
			if outputs := web012ArchiveOutputCount(t, ctx, files, serviceSession, fileSet.ID, restartSource); outputs != 0 {
				t.Fatalf("cancelled Archive attempt left %d output files before recovery", outputs)
			}
			leaseTimer := time.NewTimer(11 * time.Second)
			select {
			case <-leaseTimer.C:
			case <-ctx.Done():
				leaseTimer.Stop()
				t.Fatalf("wait for the durable Archive task lease to expire: %v", ctx.Err())
			}
			if err := runtime.Coordinator().Start(ctx, coordinatorConfig); err != nil {
				t.Fatalf("restart disposable Coordinator: %v", err)
			}
			if err := runtime.Coordinator().Activate(ctx); err != nil {
				t.Fatalf("reactivate durable workers after Coordinator restart: %v", err)
			}
			restartedImport := web012AwaitImport(t, ctx, service, writeCtx, restartJob.ID)
			if !restartedImport.SourceDeleted {
				t.Fatalf("recovered Archive import did not delete its source: %+v", restartedImport)
			}
			afterRestart := web012ImportTaskIdentity(t, ctx, websiteData, restartJob.ID)
			if beforeRestart != afterRestart {
				t.Fatalf("Archive recovery changed durable task identity: before=%+v after=%+v", beforeRestart, afterRestart)
			}
			if outputs := web012ArchiveOutputCount(t, ctx, files, serviceSession, fileSet.ID, restartSource); outputs != 2 {
				t.Fatalf("recovered Archive task published %d outputs, want exactly 2", outputs)
			}
			if creates := coreFiles.createCount(restartSource); creates != 2 {
				t.Fatalf("Archive recovery attempted %d output writes, want exactly 2", creates)
			}
			stagingEntries, err := os.ReadDir(staging)
			if err != nil || len(stagingEntries) != 0 {
				t.Fatalf("cancelled/recovered Archive run left staging entries: %v err=%v", stagingEntries, err)
			}
		})

		t.Run("WORKER-ARCHIVE-003", func(t *testing.T) {
			// A successful immutable result survives a later malformed import and
			// cancellation; neither failed attempt may leave files or staging data.
			retainedZIP := web012FeatureZIP(t, "web012-retained", "1.0.0")
			retainedSource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-retained", retainedZIP)
			retainedTaskID := uuid.NewString()
			archiveTaskIDs = append(archiveTaskIDs, retainedTaskID)
			retainedResult, err := handler.Import(ctx, archive.Request{TaskID: retainedTaskID, SourceFileID: retainedSource})
			if err != nil || !retainedResult.Ready || len(retainedResult.FileIDs) != 2 {
				t.Fatalf("successful Archive run = %+v, %v; want two ready immutable outputs", retainedResult, err)
			}
			retainedOutputs := web012ArchiveOutputs(t, ctx, files, serviceSession, fileSet.ID, retainedSource)
			if len(retainedOutputs) != 2 {
				t.Fatalf("successful Archive run committed %d FileSet outputs, want 2", len(retainedOutputs))
			}
			web012AssertArchiveOutputsStable(t, ctx, files, serviceSession, fileSet.ID, retainedSource, retainedOutputs)
			if _, err := files.StatFile(ctx, serviceSession, retainedSource); !errors.Is(err, core.ErrFileNotFound) {
				t.Fatalf("successful Archive source remains after durable verification: %v", err)
			}

			invalidSource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-cleanup-invalid", []byte("not a ZIP archive"))
			invalidTaskID := uuid.NewString()
			archiveTaskIDs = append(archiveTaskIDs, invalidTaskID)
			if _, err := handler.Import(ctx, archive.Request{TaskID: invalidTaskID, SourceFileID: invalidSource}); err == nil {
				t.Fatal("Archive accepted malformed ZIP input")
			}
			if creates := coreFiles.createCount(invalidSource); creates != 0 || web012ArchiveOutputCount(t, ctx, files, serviceSession, fileSet.ID, invalidSource) != 0 {
				t.Fatalf("malformed Archive run created %d outputs", creates)
			}
			web012AssertStagingEmpty(t, staging)
			web012AssertArchiveOutputsStable(t, ctx, files, serviceSession, fileSet.ID, retainedSource, retainedOutputs)

			cancelSource := web012CreateSource(t, ctx, files, serviceSession, env.runID+"-cleanup-cancel", retainedZIP)
			cancelTaskID := uuid.NewString()
			archiveTaskIDs = append(archiveTaskIDs, cancelTaskID)
			readGate := &web012ReadGate{started: make(chan struct{}), cancelled: make(chan error, 1)}
			coreFiles.setReadGate(cancelSource, readGate)
			defer coreFiles.clearReadGate(cancelSource)
			cancelCtx, cancelImport := context.WithCancel(ctx)
			defer cancelImport()
			cancelled := make(chan error, 1)
			go func() {
				_, importErr := handler.Import(cancelCtx, archive.Request{TaskID: cancelTaskID, SourceFileID: cancelSource})
				cancelled <- importErr
			}()
			select {
			case <-readGate.started:
			case <-ctx.Done():
				t.Fatalf("Archive cancellation fixture did not enter scoped source read: %v", ctx.Err())
			case <-time.After(5 * time.Second):
				t.Fatal("Archive cancellation fixture did not enter scoped source read")
			}
			cancelImport()
			select {
			case err := <-cancelled:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled Archive import returned %v, want context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("cancelled Archive import did not stop")
			}
			select {
			case err := <-readGate.cancelled:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Archive source read ended with %v, want context.Canceled", err)
				}
			default:
				t.Fatal("Archive cancellation did not reach the scoped source stream")
			}
			if creates := coreFiles.createCount(cancelSource); creates != 0 || web012ArchiveOutputCount(t, ctx, files, serviceSession, fileSet.ID, cancelSource) != 0 {
				t.Fatalf("cancelled Archive run created %d outputs", creates)
			}
			web012AssertStagingEmpty(t, staging)
			web012AssertArchiveOutputsStable(t, ctx, files, serviceSession, fileSet.ID, retainedSource, retainedOutputs)
		})

		for _, key := range []contracts.RecordKey{
			websiterepo.FeatureImportKey(job.ID),
			websiterepo.FeatureImportKey(invalidJob.ID),
			websiterepo.FeatureImportReceiptKey(validKey),
			websiterepo.FeatureImportReceiptKey(invalidKey),
		} {
			record, err := websiteData.Get(ctx, key)
			if errors.Is(err, contracts.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				t.Errorf("read run-owned import record %+v for cleanup: %v", key, err)
				continue
			}
			if err := websiteData.Delete(ctx, key, record.Revision); err != nil {
				t.Errorf("delete run-owned import record %+v: %v", key, err)
			}
		}
		if restartJobID != "" {
			for _, key := range []contracts.RecordKey{
				websiterepo.FeatureImportKey(restartJobID),
				websiterepo.FeatureImportReceiptKey(restartKey),
			} {
				record, err := websiteData.Get(ctx, key)
				if errors.Is(err, contracts.ErrRecordNotFound) {
					continue
				}
				if err != nil {
					t.Errorf("read recovered import record %+v for cleanup: %v", key, err)
					continue
				}
				if err := websiteData.Delete(ctx, key, record.Revision); err != nil {
					t.Errorf("delete recovered import record %+v: %v", key, err)
				}
			}
		}
		for _, taskID := range archiveTaskIDs {
			key := contracts.RecordKey{Namespace: archive.DataNamespace, ScopeType: archive.DataScopeType,
				ScopeID: taskID, RecordKey: "archive"}
			record, err := archiveData.Get(ctx, key)
			if errors.Is(err, contracts.ErrRecordNotFound) {
				continue
			}
			if err != nil {
				t.Errorf("read run-owned Archive progress record for task %s: %v", taskID, err)
				continue
			}
			if err := archiveData.Delete(ctx, key, record.Revision); err != nil {
				t.Errorf("delete run-owned Archive progress record for task %s: %v", taskID, err)
			}
		}
		for _, key := range []contracts.RecordKey{
			websiterepo.FeatureVersionKey("web012-valid", "1.2.3"),
			websiterepo.FeatureVersionKey("web012-restart", "1.0.0"),
		} {
			record, err := websiteData.Get(ctx, key)
			if err != nil {
				continue
			}
			if err := websiteData.Delete(ctx, key, record.Revision); err != nil {
				t.Errorf("delete run-owned catalog record %+v: %v", key, err)
			}
		}
		setFiles, _, err = files.ListFileSet(ctx, serviceSession, fileSet.ID, "", 100)
		if err != nil {
			t.Errorf("list final run-owned Archive outputs for cleanup: %v", err)
		}
		for _, file := range setFiles {
			current, err := files.StatFile(ctx, serviceSession, file.ID)
			if err == nil {
				if err := files.DeleteFile(ctx, serviceSession, file.ID, current.Revision); err != nil {
					t.Errorf("delete run-owned output file: %v", err)
				}
			}
		}
	})
}

type web012FailureInjector struct {
	mu                   sync.Mutex
	sourceDeleteFailures map[string]int
	deleteAttemptsCount  map[string]int
}

func (i *web012FailureInjector) failDelete(sourceID string) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.deleteAttemptsCount == nil {
		i.deleteAttemptsCount = make(map[string]int)
	}
	i.deleteAttemptsCount[sourceID]++
	if i.sourceDeleteFailures[sourceID] > 0 {
		i.sourceDeleteFailures[sourceID]--
		return true
	}
	return false
}

func (i *web012FailureInjector) deleteAttempts(sourceID string) int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.deleteAttemptsCount[sourceID]
}

type web012CoreFiles struct {
	testCoreFilesAdapter
	failures *web012FailureInjector

	mu        sync.Mutex
	creates   map[string]int
	readGates map[string]*web012ReadGate
}

func (f *web012CoreFiles) StatFile(ctx context.Context, id string) (contracts.File, error) {
	return f.testCoreFilesAdapter.StatFile(ctx, id)
}

func (f *web012CoreFiles) ReadFile(ctx context.Context, id string) (io.ReadCloser, contracts.File, error) {
	body, file, err := f.testCoreFilesAdapter.ReadFile(ctx, id)
	if err != nil {
		return nil, contracts.File{}, err
	}
	f.mu.Lock()
	gate := f.readGates[id]
	f.mu.Unlock()
	if gate == nil {
		return body, file, nil
	}
	return &web012GatedReadCloser{ReadCloser: body, ctx: ctx, gate: gate}, file, nil
}

type web012ReadGate struct {
	started   chan struct{}
	cancelled chan error
	once      sync.Once
}

func (f *web012CoreFiles) setReadGate(sourceID string, gate *web012ReadGate) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readGates == nil {
		f.readGates = make(map[string]*web012ReadGate)
	}
	f.readGates[sourceID] = gate
}

func (f *web012CoreFiles) clearReadGate(sourceID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.readGates, sourceID)
}

type web012GatedReadCloser struct {
	io.ReadCloser
	ctx  context.Context
	gate *web012ReadGate
}

func (r *web012GatedReadCloser) Read([]byte) (int, error) {
	r.gate.once.Do(func() { close(r.gate.started) })
	<-r.ctx.Done()
	select {
	case r.gate.cancelled <- r.ctx.Err():
	default:
	}
	return 0, r.ctx.Err()
}

func (f *web012CoreFiles) CreateFileVerified(ctx context.Context, requestKey string, groups []string, metadata map[string]string, contentType string, size int64, checksum string, body io.Reader) (string, error) {
	id, err := f.testCoreFilesAdapter.CreateFileVerified(ctx, requestKey, groups, metadata, contentType, size, checksum, body)
	if err == nil {
		f.mu.Lock()
		if f.creates == nil {
			f.creates = make(map[string]int)
		}
		f.creates[metadata["archive_source_id"]]++
		f.mu.Unlock()
	}
	return id, err
}

func (f *web012CoreFiles) createCount(sourceID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates[sourceID]
}

func web012ImportTaskIdentity(t *testing.T, ctx context.Context, store contracts.RecordDataStore, jobID string) struct {
	WorkflowID string `json:"workflow_id"`
	RootTaskID string `json:"root_task_id"`
} {
	t.Helper()
	value, err := store.Get(ctx, websiterepo.FeatureImportKey(jobID))
	if err != nil {
		t.Fatalf("read durable import identity %s: %v", jobID, err)
	}
	var identity struct {
		WorkflowID string `json:"workflow_id"`
		RootTaskID string `json:"root_task_id"`
	}
	if err := json.Unmarshal(value.Payload, &identity); err != nil || identity.WorkflowID == "" || identity.RootTaskID == "" {
		t.Fatalf("decode durable import identity %s: %+v, %v", jobID, identity, err)
	}
	return identity
}

func web012ArchiveOutputCount(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session, setID, sourceID string) int {
	t.Helper()
	return len(web012ArchiveOutputs(t, ctx, files, session, setID, sourceID))
}

func web012ArchiveOutputs(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session, setID, sourceID string) []core.File {
	t.Helper()
	items, _, err := files.ListFileSet(ctx, session, setID, "", 100)
	if err != nil {
		t.Fatalf("list Archive outputs for %s: %v", sourceID, err)
	}
	outputs := make([]core.File, 0, 2)
	for _, item := range items {
		if item.Metadata["archive_source_id"] == sourceID {
			outputs = append(outputs, item)
		}
	}
	return outputs
}

func web012AssertArchiveOutputsStable(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session,
	setID, sourceID string, expected []core.File) {
	t.Helper()
	actual := web012ArchiveOutputs(t, ctx, files, session, setID, sourceID)
	if len(actual) != len(expected) {
		t.Fatalf("Archive output set for source %s changed size: got %d want %d", sourceID, len(actual), len(expected))
	}
	byID := make(map[string]core.File, len(actual))
	for _, file := range actual {
		byID[file.ID] = file
	}
	for _, want := range expected {
		listed, ok := byID[want.ID]
		if !ok || listed.SHA256 != want.SHA256 || listed.Size != want.Size || listed.ContentType != want.ContentType {
			t.Fatalf("immutable Archive output changed in FileSet: want=%+v got=%+v", want, listed)
		}
		stored, err := files.StatFile(ctx, session, want.ID)
		if err != nil || stored.ID != want.ID || stored.SHA256 != want.SHA256 || stored.Size != want.Size || stored.ContentType != want.ContentType {
			t.Fatalf("immutable Archive Core file changed: want=%+v got=%+v err=%v", want, stored, err)
		}
		body, metadata, err := files.ReadFile(ctx, session, want.ID)
		if err != nil {
			t.Fatalf("read immutable Archive output %s: %v", want.ID, err)
		}
		hash := sha256.New()
		size, readErr := io.Copy(hash, body)
		closeErr := body.Close()
		if readErr != nil || closeErr != nil || size != want.Size ||
			hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(want.SHA256) || metadata.ID != want.ID {
			t.Fatalf("immutable Archive bytes changed: id=%s size=%d read_err=%v close_err=%v metadata=%+v", want.ID, size, readErr, closeErr, metadata)
		}
	}
}

func web012AssertStagingEmpty(t *testing.T, staging string) {
	t.Helper()
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatalf("Archive staging contains entries: %v err=%v", entries, err)
	}
}

func (f *web012CoreFiles) DeleteFile(ctx context.Context, id string, expected int64) error {
	if f.failures.failDelete(id) {
		return fmt.Errorf("web012 injected source cleanup failure")
	}
	return f.testCoreFilesAdapter.DeleteFile(ctx, id, expected)
}

func web012CreateSource(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session, name string, payload []byte) string {
	t.Helper()
	id, err := files.CreateFile(ctx, core.FileCritical, session, uuid.NewString(), []string{"features"},
		map[string]string{"web012_source": name}, "application/zip", int64(len(payload)), bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("create run-owned source file %s: %v", name, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		current, err := files.StatFile(cleanupCtx, session, id)
		if err == nil {
			_ = files.DeleteFile(cleanupCtx, session, id, current.Revision)
		}
	})
	return id
}

func web012FeatureZIP(t *testing.T, featureID, version string) []byte {
	t.Helper()
	manifest := fmt.Sprintf(`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":%q,"name":"WEB-012 Feature","version":%q,"engineApi":"website-runtime-api/v2","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[]}}`, featureID, version)
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	writeEntry := func(name, body string) {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create ZIP entry %s: %v", name, err)
		}
		if _, err := io.WriteString(entry, body); err != nil {
			t.Fatalf("write ZIP entry %s: %v", name, err)
		}
	}
	writeEntry("manifest.json", manifest)
	writeEntry("assets/app.js", "export function mount() {}")
	if err := writer.Close(); err != nil {
		t.Fatalf("close feature ZIP: %v", err)
	}
	return buffer.Bytes()
}

func web012Digest(value []byte) string {
	digest := sha256.Sum256(value)
	return hex.EncodeToString(digest[:])
}

func web012AwaitImport(t *testing.T, ctx context.Context, service *websiteapp.Service, authCtx context.Context, jobID string) websiteapi.FeatureImport {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		job, err := service.GetFeatureImport(authCtx, jobID)
		if err != nil {
			t.Fatalf("GetFeatureImport(%s): %v", jobID, err)
		}
		if job.State == "ready" {
			return job
		}
		if job.State == "failed" || job.State == "rejected" {
			t.Fatalf("import %s reached %s: %s", jobID, job.State, job.ErrorCode)
		}
		if time.Now().After(deadline) {
			t.Fatalf("import %s did not reach a terminal state: %+v", jobID, job)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func web012AwaitFailure(t *testing.T, ctx context.Context, service *websiteapp.Service, authCtx context.Context, jobID string) websiteapi.FeatureImport {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		job, err := service.GetFeatureImport(authCtx, jobID)
		if err != nil {
			t.Fatalf("GetFeatureImport(%s): %v", jobID, err)
		}
		if job.State == "failed" || job.State == "rejected" {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("invalid import %s did not reach a terminal state: %+v", jobID, job)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func isWebsiteConflict(err error) bool {
	return err == websiteapi.ErrConflict || strings.Contains(err.Error(), "conflict")
}

func newWeb012S3Handler(bucket string) http.HandlerFunc {
	mu := &sync.Mutex{}
	objects := make(map[string][]byte)
	contentTypes := make(map[string]string)
	uploads := make(map[string]map[int][]byte)
	const xmlns = `http://s3.amazonaws.com/doc/2006-03-01/`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		switch {
		case r.URL.Query().Has("publicAccessBlock"):
			_, _ = fmt.Fprintf(w, `<PublicAccessBlockConfiguration xmlns=%q><BlockPublicAcls>true</BlockPublicAcls><IgnorePublicAcls>true</IgnorePublicAcls><BlockPublicPolicy>true</BlockPublicPolicy><RestrictPublicBuckets>true</RestrictPublicBuckets></PublicAccessBlockConfiguration>`, xmlns)
			return
		case r.URL.Query().Has("versioning"):
			_, _ = fmt.Fprintf(w, `<VersioningConfiguration xmlns=%q></VersioningConfiguration>`, xmlns)
			return
		case r.URL.Query().Has("acl"):
			_, _ = fmt.Fprintf(w, `<AccessControlPolicy xmlns=%q><Owner><ID>test-owner</ID></Owner><AccessControlList><Grant><Grantee><ID>test-owner</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>`, xmlns)
			return
		case r.URL.Query().Has("policyStatus"):
			_, _ = fmt.Fprintf(w, `<PolicyStatus xmlns=%q><IsPublic>false</IsPublic></PolicyStatus>`, xmlns)
			return
		case r.URL.Query().Has("policy"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `<Error><Code>NoSuchBucketPolicy</Code></Error>`)
			return
		}
		prefix := "/" + bucket + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.Error(w, `<Error><Code>NoSuchKey</Code></Error>`, http.StatusNotFound)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, prefix)
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost && r.URL.Query().Has("uploads") {
			id := uuid.NewString()
			uploads[key+"/"+id] = make(map[int][]byte)
			_, _ = fmt.Fprintf(w, `<InitiateMultipartUploadResult xmlns=%q><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, xmlns, id)
			return
		}
		if id := r.URL.Query().Get("uploadId"); id != "" {
			parts, ok := uploads[key+"/"+id]
			if !ok {
				http.Error(w, `<Error><Code>NoSuchUpload</Code></Error>`, http.StatusNotFound)
				return
			}
			switch r.Method {
			case http.MethodDelete:
				delete(uploads, key+"/"+id)
				w.WriteHeader(http.StatusNoContent)
			case http.MethodPut:
				n, err := strconv.Atoi(r.URL.Query().Get("partNumber"))
				body, readErr := io.ReadAll(r.Body)
				if err != nil || n < 1 || readErr != nil {
					http.Error(w, `<Error><Code>InvalidRequest</Code></Error>`, http.StatusBadRequest)
					return
				}
				parts[n] = body
				w.Header().Set("ETag", `"`+web012Digest(body)+`"`)
			case http.MethodPost:
				if _, exists := objects[key]; exists && r.Header.Get("If-None-Match") == "*" {
					http.Error(w, `<Error><Code>PreconditionFailed</Code></Error>`, http.StatusPreconditionFailed)
					return
				}
				var body []byte
				for n := 1; n <= len(parts); n++ {
					body = append(body, parts[n]...)
				}
				objects[key] = body
				delete(uploads, key+"/"+id)
				_, _ = fmt.Fprintf(w, `<CompleteMultipartUploadResult xmlns=%q><ETag>"test"</ETag></CompleteMultipartUploadResult>`, xmlns)
			default:
				http.Error(w, `<Error><Code>MethodNotAllowed</Code></Error>`, http.StatusMethodNotAllowed)
			}
			return
		}
		switch r.Method {
		case http.MethodPut:
			if _, exists := objects[key]; exists && r.Header.Get("If-None-Match") == "*" {
				http.Error(w, `<Error><Code>PreconditionFailed</Code></Error>`, http.StatusPreconditionFailed)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, `<Error><Code>InvalidRequest</Code></Error>`, http.StatusBadRequest)
				return
			}
			objects[key] = body
			contentTypes[key] = r.Header.Get("Content-Type")
			w.Header().Set("ETag", `"`+web012Digest(body)+`"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodGet, http.MethodHead:
			body, ok := objects[key]
			if !ok {
				http.Error(w, `<Error><Code>NoSuchKey</Code></Error>`, http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", contentTypes[key])
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Header().Set("ETag", `"`+web012Digest(body)+`"`)
			w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.Header.Get("Range") == "" {
				_, _ = w.Write(body)
				return
			}
			var start, end int
			if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil || start < 0 || end < start || end >= len(body) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(body)))
				http.Error(w, `<Error><Code>InvalidRange</Code></Error>`, http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(body[start : end+1])
		case http.MethodDelete:
			delete(objects, key)
			delete(contentTypes, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, `<Error><Code>MethodNotAllowed</Code></Error>`, http.StatusMethodNotAllowed)
		}
	})
}
