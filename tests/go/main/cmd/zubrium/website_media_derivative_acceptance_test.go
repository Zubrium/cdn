//go:build website_acceptance

package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	websiteengine "github.com/Zubrium/cdn/engines/website"
	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/composition"
	"github.com/Zubrium/cdn/pkg/contracts"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	httpjson "github.com/Zubrium/cdn/pkg/json"
	"github.com/Zubrium/cdn/workers/media"
	core "github.com/Zubrium/core/v3/presentation"
	"github.com/google/uuid"
)

const (
	web019FeatureID        = "web019hero"
	web019FeatureVersion   = "1.0.0"
	web019PlacementID      = "hero-placement"
	web019FieldPath        = "/hero/image"
	web019ProcessorVersion = "ffmpeg-7.1-web019"
	web019RenditionSmall   = "thumb"
	web019RenditionLarge   = "large"
)

// TestWebsiteMediaDerivativeAcceptance is the executable WEB-019 check. Every
// resource is run-scoped and disposable; a missing prerequisite fails the test.
func TestWebsiteMediaDerivativeAcceptance(t *testing.T) {
	t.Run("WEB-019", func(t *testing.T) {
		image := os.Getenv("WEBSITE_TEST_MEDIA_IMAGE")
		if image == "" {
			t.Fatal("set WEBSITE_TEST_MEDIA_IMAGE to a pinned media worker image")
		}
		dockerBinary := os.Getenv("WEBSITE_TEST_DOCKER_BINARY")
		if dockerBinary == "" {
			t.Fatal("set WEBSITE_TEST_DOCKER_BINARY to the run-scoped Docker wrapper")
		}
		env := websitePersistenceEnvironment(t)
		scenarioID := env.runID + "-" + uuid.NewString()
		websiteProxyPrivateS3Checks(t, &env)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		defer cancel()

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
		if err := runtime.Registry().Register(media.DataModuleID); err != nil {
			t.Fatalf("register media worker module: %v", err)
		}
		websiteData, err := websiteAcceptanceRecordStore(t, runtime, websiteengine.RecordDescriptor())
		if err != nil {
			t.Fatalf("register Website module data: %v", err)
		}
		mediaData, err := websiteAcceptanceRecordStore(t, runtime, media.DataDescriptor())
		if err != nil {
			t.Fatalf("register media module data: %v", err)
		}
		owned := &websiteOwnedKeys{store: websiteData}
		t.Cleanup(func() { owned.deleteAll(t) })

		identity := runtime.Identity()
		serviceSession, _, err := identity.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate service identity: %v", err)
		}
		files := runtime.Files()

		// The DTO and the canonical worker contract must refuse client-supplied
		// processing choices before any durable state is touched.
		web019AssertClientOverridesRejected(t)
		manifest, profile, profileJSON := web019Manifest(t)
		web019AssertWorkerContractTamperingRejected(t, profile, profileJSON)

		// Without a verified sandbox capability the Website path fails closed.
		ports, err := composition.NewWebsiteCorePorts(runtime, credential, []string{"features"})
		if err != nil {
			t.Fatalf("build Website module DataBus ports: %v", err)
		}
		unavailable, err := websiteapp.NewService(websiteapp.Config{
			AccessGroup: "features", CoordinatorAccessGroup: "features",
		}, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("construct fail-closed Website service: %v", err)
		}
		unavailableCtx, err := unavailable.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate fail-closed Website service: %v", err)
		}
		if _, err := unavailable.CreateMediaDerivative(unavailableCtx, websiteapi.CreateDerivativeRequest{}); !errors.Is(err, websiteapi.ErrUnavailable) {
			t.Fatalf("Website without media capability = %v, want ErrUnavailable", err)
		}
		web019AssertNoRunnerFallback(t, files, serviceSession, mediaData)

		staging := t.TempDir()
		if err := os.Chmod(staging, 0o700); err != nil {
			t.Fatalf("secure run-owned media staging: %v", err)
		}
		const (
			maxInputBytes  = int64(4 << 20)
			maxOutputBytes = int64(4 << 20)
		)
		sandboxConfig := media.DockerSandboxConfig{
			Image: image, Executor: websiteTestExecutor(t), StagingRoot: staging,
			CPUs: "1", MemoryLimitBytes: 268435456, PIDsLimit: 16,
			MaxInputBytes: maxInputBytes, MaxOutputBytes: maxOutputBytes,
			MaxPixels: 4096, MaxStreams: 4, MaxFrames: 300, Timeout: 60 * time.Second,
		}
		sandbox, err := media.NewDockerSandbox(ctx, sandboxConfig)
		if err != nil {
			t.Fatalf("construct verified Docker/Linux media sandbox: %v", err)
		}
		web019AssertSandboxState(t, ctx, sandbox, sandboxConfig)
		badConfig := sandboxConfig
		badConfig.StagingRoot = "/"
		if _, err := media.NewDockerSandbox(ctx, badConfig); err == nil {
			t.Fatal("insecure staging root was accepted by the media sandbox")
		}

		runner := &web019Runner{inner: sandbox, processStarted: make(chan struct{})}
		mediaHandler, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: serviceSession}, mediaData, runner, 2, maxInputBytes+maxOutputBytes)
		if err != nil {
			t.Fatalf("construct v2 media worker: %v", err)
		}
		workflowHandler, err := websiteworkflow.NewHandler(websiteworkflow.Config{MaxAttempts: 3})
		if err != nil {
			t.Fatalf("construct Website media workflow handler: %v", err)
		}
		var serviceHandle atomic.Pointer[websiteapp.Service]
		finalizeHandler := func(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
			request, err := contracts.DecodePayload[websiteworkflow.MediaFinalizePayload](task.Payload)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			service := serviceHandle.Load()
			if service == nil {
				return contracts.OperationOutcome{}, errors.New("media service is not initialized")
			}
			authCtx, err := service.Authenticate(ctx, credential)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			job, err := service.GetMediaJob(authCtx, request.JobID)
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			switch job.State {
			case "ready", "retryable_failed", "rejected", "cancelled":
			default:
				return contracts.OperationOutcome{}, errors.New("media job did not reach a terminal state")
			}
			result, err := json.Marshal(websiteworkflow.MediaFinalizeOutcome{
				Format: websiteworkflow.MediaFinalizeResult, JobID: job.ID, State: job.State,
			})
			if err != nil {
				return contracts.OperationOutcome{}, err
			}
			return contracts.OperationOutcome{Result: result}, nil
		}
		workflowKey := contracts.Key{ID: websiteworkflow.MediaOperationID, Version: 1}
		mediaKey := contracts.Key{ID: media.OperationID, Version: 2}
		finalizeKey := contracts.Key{ID: websiteworkflow.MediaFinalizeOperationID, Version: websiteworkflow.MediaFinalizeVersion}
		bindings := map[contracts.Key]composition.TaskOperationBinding{
			workflowKey: {TaskClass: websiteworkflow.ComponentID, Handler: workflowHandler.MediaWorkerHandler},
			mediaKey:    {TaskClass: media.DataModuleID, Handler: mediaHandler.WorkerHandler},
			finalizeKey: {TaskClass: websiteworkflow.ComponentID, Handler: finalizeHandler},
		}
		dispatcher := websiteAcceptanceExecutor(t, bindings)
		fingerprint := sha256.Sum256([]byte("web019-" + scenarioID))
		if err := runtime.Coordinator().Start(ctx, core.CoordinatorRuntimeConfig{
			Fingerprint: hex.EncodeToString(fingerprint[:]), InstanceLease: 30 * time.Second,
			HeartbeatInterval: 5 * time.Second,
			RetryBase:         50 * time.Millisecond, RetryMaximum: 250 * time.Millisecond,
			MaxAttempts: 3, MaxWorkflowTasks: 32, MaxChildrenPerTask: 8,
			WorkflowRetention: 24 * time.Hour, ShutdownTimeout: 15 * time.Second,
			TaskClasses: []string{websiteworkflow.ComponentID, media.DataModuleID}, Admissions: core.UniformAdmission([]string{websiteworkflow.ComponentID, media.DataModuleID}, core.AdmissionPolicy{Mode: core.AllowQueued, Freshness: core.FreshnessPolicy{Mode: core.KeepUntilComplete}, MaxPending: 1024}),
			Pools: websiteAcceptancePools(t, dispatcher, bindings,
				composition.TaskPoolSpec{ClassID: websiteworkflow.ComponentID, Concurrency: 2, LeaseDuration: 20 * time.Second, TaskTimeout: 90 * time.Second, PollInterval: 25 * time.Millisecond},
				composition.TaskPoolSpec{ClassID: media.DataModuleID, Concurrency: 2, LeaseDuration: 20 * time.Second, TaskTimeout: 90 * time.Second, PollInterval: 25 * time.Millisecond}),
		}); err != nil {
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
		workflowClient, err := runtime.Coordinator().WorkflowClient(websiteworkflow.ComponentID)
		if err != nil {
			t.Fatalf("issue owner-scoped Website workflow client: %v", err)
		}
		probeReceipt, err := workflowClient.Start(ctx, core.WorkflowStartRequest{
			OperationID: websiteworkflow.MediaOperationID, ContractVersion: websiteworkflow.MediaContractVersion,
			IdempotencyKey: scenarioID + "-workflow-probe", Payload: []byte(`{"probe":true}`),
		})
		if err != nil {
			t.Fatalf("Website media workflow operation is unavailable in the disposable catalog: %v", err)
		}
		if probeReceipt.WorkflowID == uuid.Nil || probeReceipt.RootTaskID == uuid.Nil {
			t.Fatalf("workflow probe returned an incomplete receipt: %+v", probeReceipt)
		}
		workflowControl, err := runtime.Coordinator().WorkflowControl()
		if err != nil {
			t.Fatalf("issue workflow task-graph capability: %v", err)
		}
		workflow := &web019WorkflowClient{
			client:     composition.NewWebsiteWorkflowClient(runtime, websiteworkflow.ComponentID, credential, []string{"features"}),
			coreClient: workflowClient, control: workflowControl, maxPages: 4,
		}

		serviceConfig := websiteapp.Config{
			AccessGroup: "features", CoordinatorAccessGroup: "features",
			MediaWorkflow: workflow, MediaFiles: ports.Files,
			MediaOperationID: websiteworkflow.MediaOperationID, MediaContractVersion: websiteworkflow.MediaContractVersion,
			MediaProcessorVersion: web019ProcessorVersion,
			MediaSandbox:          web019SandboxProbe{state: web019WebsiteSandboxState(sandbox.SandboxState())},
		}
		service, err := websiteapp.NewService(serviceConfig, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("construct configured Website service: %v", err)
		}
		serviceHandle.Store(service)
		writeCtx, err := service.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate Website service: %v", err)
		}

		// Seed a ready feature version and a ready snapshot that pins it. The
		// x-media declaration is reachable only through that exact pin.
		featureKey := websiterepo.FeatureVersionKey(web019FeatureID, web019FeatureVersion)
		owned.add(featureKey)
		featureRecord := map[string]any{
			"record_type": "feature_version", "feature_id": web019FeatureID, "version": web019FeatureVersion,
			"manifest": manifest, "files": map[string]string{"assets/app.js": uuid.NewString()},
			"digest": web019Digest(manifest), "artifact_size": len(manifest),
			"state": "ready", "created_at": time.Now().UTC(),
		}
		payload, err := json.Marshal(featureRecord)
		if err != nil {
			t.Fatalf("marshal feature fixture: %v", err)
		}
		if _, err := websiteData.Put(ctx, featureKey, contracts.RecordValue{
			Payload: payload, PayloadVersion: 1,
			IndexData: web019JSON(map[string]any{"record_type": "feature_version", "feature_id": web019FeatureID,
				"version": web019FeatureVersion, "state": "ready"}),
		}, 0); err != nil {
			t.Fatalf("seed pinned feature version: %v", err)
		}

		pageID := uuid.NewString()
		snapshotID := uuid.NewString()
		configJSON := web019JSON(map[string]any{
			"format_version": 1,
			"pages": []map[string]any{map[string]any{
				"id": pageID, "name": "WEB-019",
				"placements": []any{map[string]any{
					"id": web019PlacementID, "slot": "main",
					"build":     map[string]any{"featureKey": web019FeatureID, "version": web019FeatureVersion},
					"arguments": map[string]any{}, "dataBindings": []any{},
				}},
			}},
		})
		snapshotKey := websiteSnapshotKey(pageID, snapshotID)
		owned.add(snapshotKey)
		snapshotRecord := map[string]any{
			"id": snapshotID, "page_id": pageID, "name": "WEB-019", "sequence": 1,
			"feature_pins": map[string]string{web019FeatureID: web019FeatureVersion}, "state": "ready",
			"payload": map[string]any{"config": json.RawMessage(configJSON), "metadata": json.RawMessage(`{"formatVersion":1,"siteName":"WEB-019"}`)},
		}
		snapshotPayload, err := json.Marshal(snapshotRecord)
		if err != nil {
			t.Fatalf("marshal snapshot fixture: %v", err)
		}
		seedWebsiteRecord(t, ctx, websiteData, snapshotKey, snapshotPayload, map[string]any{
			"record_type": "snapshot", "snapshot_id": snapshotID, "page_id": pageID,
			"state": "ready", "parent_id": "",
		})
		snapshotAfterSeed, err := websiteData.Get(ctx, snapshotKey)
		if err != nil {
			t.Fatalf("read seeded snapshot: %v", err)
		}
		snapshotBefore := append(json.RawMessage(nil), snapshotAfterSeed.Payload...)

		source := web019CreateFile(t, ctx, files, serviceSession, scenarioID+"-source", web019PNG(200), "image/png")
		setName := "web019-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
		sourceSet, err := files.CreateManagedFileSet(ctx, serviceSession, setName, "media", "features")
		if err != nil {
			t.Fatalf("create run-owned FileSet: %v", err)
		}
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			current, err := files.GetManagedFileSet(cleanupCtx, serviceSession, sourceSet.ID)
			if err == nil {
				_ = files.DeleteManagedFileSet(cleanupCtx, serviceSession, sourceSet.ID, current.Revision)
			}
		})
		if _, err := files.AddFileToManagedSet(ctx, serviceSession, sourceSet.ID, source, sourceSet.Revision); err != nil {
			t.Fatalf("add source to run-owned FileSet: %v", err)
		}
		sourceBefore, err := files.StatFile(ctx, serviceSession, source)
		if err != nil {
			t.Fatalf("read source before media jobs: %v", err)
		}
		t.Run("WORKER-MEDIA-001", func(t *testing.T) {
			web019AssertResourceBounds(t, ctx, sandboxConfig, files, serviceSession, mediaData,
				snapshotID, profile, web019ProcessorVersion, scenarioID)
		})
		t.Run("WORKER-MEDIA-002", func(t *testing.T) {
			web019AssertMediaCancellationRecovery(t, ctx, sandbox, sandboxConfig, files, serviceSession,
				mediaData, snapshotID, profile, web019ProcessorVersion, scenarioID+"-recovery")
		})
		t.Run("WORKER-MEDIA-003", func(t *testing.T) {
			web019AssertMediaCleanup(t, ctx, sandbox, sandboxConfig, files, serviceSession,
				mediaData, snapshotID, profile, web019ProcessorVersion, scenarioID+"-cleanup")
		})

		baseRequest := websiteapi.CreateDerivativeRequest{
			SnapshotID: snapshotID, PlacementID: web019PlacementID, SchemaKind: "dataInputs",
			FieldPath: web019FieldPath, SourceFileID: source,
		}
		web019PreflightMediaInputs(t, ctx, writeCtx, service, websiteData, files, serviceSession,
			snapshotID, web019FeatureID, web019FeatureVersion, web019FieldPath, source,
			web019ProcessorVersion, scenarioID+"-cancel-key")
		expectedDigest, err := mediaprofile.Digest(profile, web019ProcessorVersion)
		if err != nil {
			t.Fatalf("compute expected profile digest: %v", err)
		}

		// Cancellation must not publish outputs or change the pinned field.
		cancelRequest := baseRequest
		cancelRequest.IdempotencyKey = scenarioID + "-cancel-key"
		runner.blockUntilNano.Store(time.Now().Add(30 * time.Second).UnixNano())
		workflow.dropStartReply.Store(true)
		cancelJob, err := service.CreateMediaDerivative(writeCtx, cancelRequest)
		if err != nil || cancelJob.ID == "" {
			t.Fatalf("CreateMediaDerivative(cancel) = %+v, %v", cancelJob, err)
		}
		if cancelJob.State != "queued" {
			t.Fatalf("job after lost Coordinator Start reply = %+v, want queued", cancelJob)
		}
		recoveredJob, err := service.GetMediaJob(writeCtx, cancelJob.ID)
		if err != nil || recoveredJob.State != "running" {
			samePayload := len(workflow.startRequests) == 2 && string(workflow.startRequests[0].Payload) == string(workflow.startRequests[1].Payload)
			var differentPayloadFields []string
			if len(workflow.startRequests) == 2 {
				differentPayloadFields = web019DifferentPayloadFields(workflow.startRequests[0].Payload, workflow.startRequests[1].Payload)
			}
			t.Fatalf("GET recovery after lost Coordinator Start reply = %+v, %v; want running; media starts=%d same_payload=%t different_fields=%v errors=%q",
				recoveredJob, err, len(workflow.startRequests), samePayload, differentPayloadFields, workflow.startErrors)
		}
		cancelWorkflowID, err := web019JobWorkflowID(ctx, websiteData, cancelJob.ID)
		if err != nil {
			t.Fatalf("read cancel workflow identity: %v", err)
		}
		select {
		case <-runner.processStarted:
		case <-ctx.Done():
			t.Fatalf("Media worker did not enter the cancellation gate: %v", ctx.Err())
		case <-time.After(10 * time.Second):
			t.Fatal("Media worker did not enter the cancellation gate")
		}
		if err := workflow.Cancel(ctx, cancelWorkflowID); err != nil {
			t.Fatalf("cancel media workflow: %v", err)
		}
		cancelled := web019AwaitMediaState(t, ctx, service, writeCtx, cancelJob.ID, "cancelled")
		if len(cancelled.Outputs) != 0 {
			t.Fatalf("cancelled job published outputs: %+v", cancelled.Outputs)
		}
		web019AssertPinnedValueUnchanged(t, ctx, websiteData, snapshotKey, snapshotBefore, files, serviceSession, source, sourceBefore)
		runner.blockUntilNano.Store(0)

		// A source whose declared MIME type is not accepted by the manifest must
		// fail before any derivative becomes visible.
		invalidSource := web019CreateFile(t, ctx, files, serviceSession, scenarioID+"-mime", web019PNG(40), "application/octet-stream")
		invalidRequest := baseRequest
		invalidRequest.SourceFileID = invalidSource
		invalidRequest.IdempotencyKey = scenarioID + "-mime-key"
		invalidJob, err := service.CreateMediaDerivative(writeCtx, invalidRequest)
		if err != nil || invalidJob.ID == "" {
			t.Fatalf("CreateMediaDerivative(invalid MIME) = %+v, %v", invalidJob, err)
		}
		rejected := web019AwaitMediaState(t, ctx, service, writeCtx, invalidJob.ID, "retryable_failed")
		if len(rejected.Outputs) != 0 || rejected.ErrorCode == "" {
			t.Fatalf("invalid MIME job published outputs or had no error: %+v", rejected)
		}
		setFiles, _, err := files.ListFileSet(ctx, serviceSession, sourceSet.ID, "", 100)
		if err != nil || len(setFiles) != 1 || setFiles[0].ID != source {
			t.Fatalf("failed media jobs leaked FileSet outputs: count=%d err=%v", len(setFiles), err)
		}
		web019AssertPinnedValueUnchanged(t, ctx, websiteData, snapshotKey, snapshotBefore, files, serviceSession, source, sourceBefore)

		// The positive path uses the real Docker/Linux sandbox and a transient
		// runner failure on every rendition. Retry must still publish one file
		// per rendition and no partial output before the job is ready. A fresh
		// source gives this job a distinct content fingerprint from the cancelled
		// and rejected jobs, so an idempotent receipt cannot replay them.
		validSource := web019CreateFile(t, ctx, files, serviceSession, scenarioID+"-valid", web019PNG(180), "image/png")
		validSet, err := files.GetManagedFileSet(ctx, serviceSession, sourceSet.ID)
		if err != nil {
			t.Fatalf("read run-owned FileSet before valid source: %v", err)
		}
		if _, err := files.AddFileToManagedSet(ctx, serviceSession, sourceSet.ID, validSource, validSet.Revision); err != nil {
			t.Fatalf("add valid source to run-owned FileSet: %v", err)
		}
		validSourceBefore, err := files.StatFile(ctx, serviceSession, validSource)
		if err != nil {
			t.Fatalf("read valid source before media jobs: %v", err)
		}
		runner.failOnce.Store(web019RenditionSmall, struct{}{})
		runner.failOnce.Store(web019RenditionLarge, struct{}{})
		validRequest := baseRequest
		validRequest.SourceFileID = validSource
		validRequest.IdempotencyKey = scenarioID + "-valid-key"
		validJob, err := service.CreateMediaDerivative(writeCtx, validRequest)
		if err != nil || validJob.ID == "" {
			t.Fatalf("CreateMediaDerivative(valid) = %+v, %v", validJob, err)
		}
		if validJob.ProfileDigest != expectedDigest || validJob.ProcessorVersion != web019ProcessorVersion {
			t.Fatalf("job identity = digest %s processor %s, want %s / %s", validJob.ProfileDigest,
				validJob.ProcessorVersion, expectedDigest, web019ProcessorVersion)
		}
		ready := web019AwaitReady(t, ctx, service, writeCtx, validJob.ID)
		if runner.failures.Load() < 2 {
			t.Fatalf("expected transient runner failures to be retried, count=%d", runner.failures.Load())
		}
		if len(ready.Outputs) != 2 {
			t.Fatalf("ready job has %d outputs, want 2: %+v", len(ready.Outputs), ready.Outputs)
		}
		for _, name := range []string{web019RenditionSmall, web019RenditionLarge} {
			outputID, ok := ready.Outputs[name]
			if !ok || outputID == "" {
				t.Fatalf("ready job is missing rendition %q: %+v", name, ready.Outputs)
			}
			web019TrackFile(t, files, serviceSession, outputID)
			output, err := files.StatFile(ctx, serviceSession, outputID)
			if err != nil {
				t.Fatalf("stat rendition %s: %v", name, err)
			}
			if output.ContentType != "image/webp" || output.Size <= 0 || len(output.SHA256) != 64 {
				t.Fatalf("rendition %s has invalid Core metadata: %+v", name, output)
			}
			if len(output.Groups) != 1 || output.Groups[0] != "features" {
				t.Fatalf("rendition %s groups = %v, want [features]", name, output.Groups)
			}
			body, _, err := files.ReadFile(ctx, serviceSession, outputID)
			if err != nil {
				t.Fatalf("read rendition %s: %v", name, err)
			}
			signature := make([]byte, 12)
			_, readErr := io.ReadFull(body, signature)
			_ = body.Close()
			if readErr != nil || !bytes.Equal(signature[:4], []byte("RIFF")) || !bytes.Equal(signature[8:12], []byte("WEBP")) {
				t.Fatalf("rendition %s is not a WebP image: sig=%q err=%v", name, signature, readErr)
			}
		}
		setFiles, _, err = files.ListFileSet(ctx, serviceSession, sourceSet.ID, "", 100)
		if err != nil {
			t.Fatalf("list FileSet after ready job: %v", err)
		}
		members := map[string]bool{}
		for _, file := range setFiles {
			members[file.ID] = true
		}
		for name, outputID := range ready.Outputs {
			if !members[outputID] {
				t.Fatalf("rendition %s did not inherit source FileSet membership", name)
			}
		}
		web019AssertPinnedValueUnchanged(t, ctx, websiteData, snapshotKey, snapshotBefore, files, serviceSession, validSource, validSourceBefore)

		// A fresh service over the same durable store sees the same job and the
		// same idempotent fingerprint receipt.
		restarted, err := websiteapp.NewService(serviceConfig, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("restart Website service: %v", err)
		}
		restartedCtx, err := restarted.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate restarted Website service: %v", err)
		}
		replayed, err := restarted.CreateMediaDerivative(restartedCtx, validRequest)
		if err != nil || replayed.ID != validJob.ID || replayed.State != "ready" || len(replayed.Outputs) != 2 {
			t.Fatalf("restart replay = %+v, %v; want same ready job", replayed, err)
		}

		// Same caller key with a different source conflicts; a different key is
		// a separate job. Neither changes the pinned snapshot or original file.
		changedSource := web019CreateFile(t, ctx, files, serviceSession, scenarioID+"-changed", web019PNG(90), "image/png")
		conflictRequest := validRequest
		conflictRequest.SourceFileID = changedSource
		if _, err := service.CreateMediaDerivative(writeCtx, conflictRequest); !errors.Is(err, websiteapi.ErrUnavailable) &&
			!errors.Is(err, websiteapi.ErrConflict) {
			t.Fatalf("same key with changed source = %v, want idempotency conflict", err)
		}
		splitRequest := conflictRequest
		splitRequest.IdempotencyKey = scenarioID + "-split-key"
		splitJob, err := service.CreateMediaDerivative(writeCtx, splitRequest)
		if err != nil || splitJob.ID == validJob.ID {
			t.Fatalf("changed source with new key = %+v, %v; want a separate job", splitJob, err)
		}
		splitReady := web019AwaitReady(t, ctx, service, writeCtx, splitJob.ID)
		for _, outputID := range splitReady.Outputs {
			web019TrackFile(t, files, serviceSession, outputID)
		}
		web019AssertPinnedValueUnchanged(t, ctx, websiteData, snapshotKey, snapshotBefore, files, serviceSession, source, sourceBefore)

		argumentRequest := validRequest
		argumentRequest.SchemaKind = "arguments"
		if _, err := restarted.CreateMediaDerivative(restartedCtx, argumentRequest); !errors.Is(err, websiteapi.ErrConflict) {
			t.Fatalf("same key for both schema kinds: got %v, want conflict", err)
		}
		argumentRequest.IdempotencyKey = scenarioID + "-argument"
		argumentProfile, err := featureruntime.ResolveMediaProfile(manifest,
			map[string]struct{}{"assets/app.js": {}}, "arguments", web019FieldPath)
		if err != nil {
			t.Fatalf("resolve arguments-scoped media profile: %v", err)
		}
		expectedArgumentDigest, err := mediaprofile.Digest(argumentProfile, web019ProcessorVersion)
		if err != nil || expectedArgumentDigest == expectedDigest {
			t.Fatalf("arguments fixture must have a distinct profile digest: digest=%q err=%v", expectedArgumentDigest, err)
		}
		argumentJob, err := restarted.CreateMediaDerivative(restartedCtx, argumentRequest)
		if err != nil || argumentJob.ID == "" || argumentJob.ID == validJob.ID || argumentJob.ProfileDigest != expectedArgumentDigest {
			t.Fatalf("create job for argument with the same path and source: %+v, %v", argumentJob, err)
		}
		argumentReady := web019AwaitReady(t, ctx, restarted, restartedCtx, argumentJob.ID)
		for name, outputID := range argumentReady.Outputs {
			web019TrackFile(t, files, serviceSession, outputID)
			if outputID == ready.Outputs[name] {
				t.Fatalf("schema kinds shared a derivative file for %s", name)
			}
		}
		if len(argumentReady.Outputs) != 2 {
			t.Fatalf("argument job must have both renditions: %+v", argumentReady)
		}

		// A brand-new placement has no saved snapshot/placement identity yet.
		// Its media profile is still resolved from the exact ready catalog build.
		catalogSource := web019CreateFile(t, ctx, files, serviceSession, scenarioID+"-catalog", web019PNG(75), "image/png")
		catalogRequest := websiteapi.CreateDerivativeRequest{
			FeatureKey: web019FeatureID, FeatureVersion: web019FeatureVersion, SchemaKind: "arguments",
			FieldPath: web019FieldPath, SourceFileID: catalogSource, IdempotencyKey: scenarioID + "-catalog-key",
		}
		catalogJob, err := service.CreateMediaDerivative(writeCtx, catalogRequest)
		if err != nil || catalogJob.ID == "" {
			t.Fatalf("catalog-scoped media preparation = %+v, %v", catalogJob, err)
		}
		catalogReady := web019AwaitReady(t, ctx, service, writeCtx, catalogJob.ID)
		if len(catalogReady.Outputs) != 2 {
			t.Fatalf("catalog-scoped argument job must produce every rendition: %+v", catalogReady)
		}
		for name, outputID := range catalogReady.Outputs {
			web019TrackFile(t, files, serviceSession, outputID)
			if _, err := files.StatFile(ctx, serviceSession, outputID); err != nil {
				t.Fatalf("catalog-scoped output %s is unavailable: %v", name, err)
			}
		}
		web019AssertPinnedValueUnchanged(t, ctx, websiteData, snapshotKey, snapshotBefore, files, serviceSession, validSource, validSourceBefore)

		web019AssertImmutableDerivative(t, ctx, mediaHandler, files, serviceSession, source, snapshotID, profile, expectedDigest)
		web019AssertWorkerRejectsBadMetadata(t, ctx, mediaHandler, files, serviceSession, source, snapshotID, profile,
			expectedDigest, maxInputBytes+maxOutputBytes)
		web019AssertPinnedValueUnchanged(t, ctx, websiteData, snapshotKey, snapshotBefore, files, serviceSession, source, sourceBefore)
	})
}

type web019SandboxProbe struct{ state websiteapi.MediaSandboxState }

func (p web019SandboxProbe) MediaSandboxState() websiteapi.MediaSandboxState { return p.state }

type web019WorkflowClient struct {
	client         websiteapp.BuildWorkflowClient
	coreClient     *core.WorkflowClient
	control        *core.WorkflowControl
	maxPages       int
	dropStartReply atomic.Bool
	startRequests  []contracts.WorkflowStartInput
	startErrors    []string
}

func (c *web019WorkflowClient) Start(ctx context.Context, request contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	if strings.HasPrefix(request.IdempotencyKey, "media/") {
		c.startRequests = append(c.startRequests, request)
	}
	receipt, err := c.client.Start(ctx, request)
	if err != nil {
		if strings.HasPrefix(request.IdempotencyKey, "media/") {
			c.startErrors = append(c.startErrors, err.Error())
		}
		return contracts.WorkflowStartReceipt{}, err
	}
	if c.dropStartReply.CompareAndSwap(true, false) {
		c.startErrors = append(c.startErrors, "injected lost Coordinator Start response")
		return contracts.WorkflowStartReceipt{}, errors.New("web019 injected lost Coordinator Start response")
	}
	return receipt, nil
}

func (c *web019WorkflowClient) Get(ctx context.Context, id uuid.UUID) (contracts.WorkflowState, error) {
	return c.client.Get(ctx, id)
}

func (c *web019WorkflowClient) GetTaskResult(ctx context.Context, workflowID, taskID uuid.UUID) (contracts.WorkflowTaskResult, error) {
	return c.client.GetTaskResult(ctx, workflowID, taskID)
}

func (c *web019WorkflowClient) Cancel(ctx context.Context, id uuid.UUID) error {
	return c.coreClient.Cancel(ctx, id)
}

func (c *web019WorkflowClient) ResolveTaskID(ctx context.Context, workflowID uuid.UUID, emissionKey string) (uuid.UUID, error) {
	var before *core.TaskCursor
	for page := 0; page < c.maxPages; page++ {
		detail, err := c.control.Get(ctx, workflowID, core.WorkflowDetailFilter{Limit: 100, Before: before})
		if err != nil {
			return uuid.Nil, err
		}
		if detail.Workflow.ID != uuid.Nil && detail.Workflow.ID != workflowID ||
			detail.Workflow.OwnerClassID != "" && detail.Workflow.OwnerClassID != websiteworkflow.ComponentID {
			return uuid.Nil, contracts.ErrWorkflowTaskMissing
		}
		for _, task := range detail.TaskPage.Items {
			if task.EmissionKey == emissionKey && task.ID != uuid.Nil {
				return task.ID, nil
			}
		}
		if detail.TaskPage.Next == nil {
			break
		}
		cursor := *detail.TaskPage.Next
		if cursor.ID == uuid.Nil || cursor.CreatedAt.IsZero() {
			return uuid.Nil, contracts.ErrInvalidOperation
		}
		before = &cursor
	}
	return uuid.Nil, contracts.ErrWorkflowTaskMissing
}

type web019Runner struct {
	inner          *media.DockerSandbox
	blockUntilNano atomic.Int64
	processStarted chan struct{}
	startedOnce    sync.Once
	processEntered chan struct{}
	processRelease <-chan struct{}
	active         atomic.Int64
	maxActive      atomic.Int64
	failOnce       sync.Map
	failures       atomic.Int64
}

func (r *web019Runner) Isolated() bool { return r != nil && r.inner.Isolated() }

func (r *web019Runner) Process(ctx context.Context, request mediaprofile.WorkRequest, profile mediaprofile.Profile, source io.Reader) (media.ProcessedOutput, error) {
	if r == nil || r.inner == nil {
		return media.ProcessedOutput{}, media.ErrNotReady
	}
	if r.processStarted != nil {
		r.startedOnce.Do(func() { close(r.processStarted) })
	}
	if r.processEntered != nil {
		active := r.active.Add(1)
		for {
			previous := r.maxActive.Load()
			if active <= previous || r.maxActive.CompareAndSwap(previous, active) {
				break
			}
		}
		defer r.active.Add(-1)
		select {
		case r.processEntered <- struct{}{}:
		case <-ctx.Done():
			return media.ProcessedOutput{}, ctx.Err()
		}
		select {
		case <-r.processRelease:
		case <-ctx.Done():
			return media.ProcessedOutput{}, ctx.Err()
		}
	}
	if until := r.blockUntilNano.Load(); until > time.Now().UnixNano() {
		for time.Now().UnixNano() < until {
			select {
			case <-ctx.Done():
				return media.ProcessedOutput{}, ctx.Err()
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	if _, injected := r.failOnce.Load(request.OutputName); injected {
		r.failOnce.Delete(request.OutputName)
		r.failures.Add(1)
		return media.ProcessedOutput{}, errors.New("web019 injected transient processing failure")
	}
	return r.inner.Process(ctx, request, profile, source)
}

type web019NonIsolatedRunner struct{}

func (web019NonIsolatedRunner) Isolated() bool { return false }
func (web019NonIsolatedRunner) Process(context.Context, mediaprofile.WorkRequest, mediaprofile.Profile, io.Reader) (media.ProcessedOutput, error) {
	return media.ProcessedOutput{}, media.ErrNotReady
}

type web019V2Files struct {
	testCoreFilesAdapter
	size        *int64
	checksum    string
	contentType string
}

func (f *web019V2Files) StatFile(ctx context.Context, id string) (contracts.File, error) {
	file, err := f.testCoreFilesAdapter.StatFile(ctx, id)
	if err != nil {
		return contracts.File{}, err
	}
	if f.size != nil {
		file.Size = *f.size
	}
	if f.checksum != "" {
		file.SHA256 = f.checksum
	}
	if f.contentType != "" {
		file.ContentType = f.contentType
	}
	return file, nil
}

func web019AssertClientOverridesRejected(t *testing.T) {
	t.Helper()
	base := `"snapshot_id":"00000000-0000-4000-8000-000000000001","placement_id":"hero","schema_kind":"dataInputs","field_path":"/hero/image","source_file_id":"00000000-0000-4000-8000-000000000002"`
	overrides := []string{
		`"profile_digest":"0000000000000000000000000000000000000000000000000000000000000000"`,
		`"processor_version":"attacker-processor"`,
		`"preset":"ultra"`,
		`"profile":{"x-media":{"accept":"image"}}`,
	}
	for _, extra := range overrides {
		raw := []byte("{" + base + "," + extra + "}")
		if err := httpjson.DecodeBytes(raw, &websiteapi.CreateDerivativeRequest{}); err == nil {
			t.Fatalf("client override accepted by strict DTO: %s", extra)
		}
	}
}

func web019AssertWorkerContractTamperingRejected(t *testing.T, profile mediaprofile.Profile, _ []byte) {
	t.Helper()
	valid := web019WorkRequest(uuid.NewString(), uuid.NewString(), uuid.NewString(),
		strings.Repeat("a", 64), strings.Repeat("b", 64), web019ProcessorVersion, web019RenditionSmall, profile)
	if _, err := mediaprofile.ValidateWorkRequest(web019JSON(valid)); err != nil {
		t.Fatalf("canonical work request was rejected: %v", err)
	}
	tampered := valid
	tampered.Profile = profile
	tampered.Profile.Renditions = append([]mediaprofile.Rendition(nil), profile.Renditions...)
	tampered.Profile.Renditions[0].Width++
	if _, err := mediaprofile.ValidateWorkRequest(web019JSON(tampered)); err == nil {
		t.Fatal("changed rendition dimensions were accepted under the original digest")
	}
	tampered = valid
	tampered.ProcessorVersion = "different-processor"
	if _, err := mediaprofile.ValidateWorkRequest(web019JSON(tampered)); err == nil {
		t.Fatal("changed processor version was accepted under the original digest")
	}
	tampered = valid
	tampered.ProfileDigest = strings.Repeat("c", 64)
	if _, err := mediaprofile.ValidateWorkRequest(web019JSON(tampered)); err == nil {
		t.Fatal("mismatched profile digest was accepted")
	}
	withOverride := web019JSON(valid)
	withOverride = []byte(strings.TrimSuffix(string(withOverride), "}") + `,"preset":"attacker"}`)
	if _, err := mediaprofile.ValidateWorkRequest(withOverride); err == nil {
		t.Fatal("client-style preset override was accepted by the worker contract")
	}
}

func web019AssertNoRunnerFallback(t *testing.T, files core.FilesCapability, session core.Session, data media.DataCapability) {
	t.Helper()
	if _, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data, web019NonIsolatedRunner{}, 1, 1); !errors.Is(err, media.ErrNotReady) {
		t.Fatalf("v2 worker accepted a non-isolated runner: %v", err)
	}
}

func web019AssertSandboxState(t *testing.T, ctx context.Context, sandbox *media.DockerSandbox, config media.DockerSandboxConfig) {
	t.Helper()
	state, err := sandbox.Probe(ctx)
	if err != nil {
		t.Fatalf("in-container sandbox preflight: %v", err)
	}
	if state.SeccompMode < 2 || state.CapEff != "0000000000000000" || !state.NoNewPrivs ||
		!state.ReadOnlyRootFS || !state.NetworkDenied || !state.PrivateStaging0700 ||
		state.CPUQuota == "" || state.MemoryLimitBytes != config.MemoryLimitBytes || state.PIDsLimit != config.PIDsLimit ||
		state.VerifiedAt.IsZero() {
		t.Fatalf("sandbox preflight did not prove effective kernel limits: %+v", state)
	}
	if !sandbox.Isolated() {
		t.Fatal("sandbox reported isolated without a successful preflight")
	}
}

func web019AwaitMediaState(t *testing.T, ctx context.Context, service *websiteapp.Service, auth context.Context, jobID, expected string) websiteapi.MediaJob {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		job, err := service.GetMediaJob(auth, jobID)
		if err != nil {
			t.Fatalf("GetMediaJob(%s): %v", jobID, err)
		}
		if job.State == expected {
			return job
		}
		if job.State == "queued" || job.State == "running" || job.State == "retryable_failed" {
			if time.Now().After(deadline) {
				t.Fatalf("media job %s did not reach %s: %+v", jobID, expected, job)
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		t.Fatalf("media job %s reached %s, want %s: %+v", jobID, job.State, expected, job)
	}
}

func web019AwaitReady(t *testing.T, ctx context.Context, service *websiteapp.Service, auth context.Context, jobID string) websiteapi.MediaJob {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		job, err := service.GetMediaJob(auth, jobID)
		if err != nil {
			t.Fatalf("GetMediaJob(%s): %v", jobID, err)
		}
		if job.State == "ready" {
			return job
		}
		if len(job.Outputs) != 0 {
			t.Fatalf("media job %s published outputs before ready: %+v", jobID, job.Outputs)
		}
		if job.State != "queued" && job.State != "running" {
			t.Fatalf("media job %s reached %s before ready: %+v", jobID, job.State, job)
		}
		if time.Now().After(deadline) {
			t.Fatalf("media job %s did not become ready: %+v", jobID, job)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func web019AssertPinnedValueUnchanged(t *testing.T, ctx context.Context, store contracts.RecordDataStore, key contracts.RecordKey,
	before []byte, files core.FilesCapability, session core.Session, sourceID string, source core.File) {
	t.Helper()
	current, err := store.Get(ctx, key)
	if err != nil || !bytes.Equal(current.Payload, before) {
		t.Fatalf("pinned snapshot value changed: err=%v", err)
	}
	actual, err := files.StatFile(ctx, session, sourceID)
	if err != nil || actual.SHA256 != source.SHA256 || actual.Size != source.Size || actual.Revision != source.Revision {
		t.Fatalf("original media source changed: before=%+v after=%+v err=%v", source, actual, err)
	}
}

func web019AssertImmutableDerivative(t *testing.T, ctx context.Context, handler *media.V2Handler,
	files core.FilesCapability, session core.Session, sourceID, snapshotID string,
	profile mediaprofile.Profile, profileDigest string) {
	t.Helper()
	sourceFile, err := files.StatFile(ctx, session, sourceID)
	if err != nil {
		t.Fatalf("stat direct immutability source: %v", err)
	}
	taskID := uuid.NewString()
	request := web019WorkRequest(taskID, snapshotID, sourceID, sourceFile.SHA256, web019SHA(taskID),
		web019ProcessorVersion, web019RenditionSmall, profile)
	request.ProfileDigest = profileDigest
	first, err := handler.Handle(ctx, taskID, request)
	if err != nil {
		t.Fatalf("direct derivative create: %v", err)
	}
	second, err := handler.Handle(ctx, taskID, request)
	if err != nil {
		t.Fatalf("direct derivative replay: %v", err)
	}
	if first.FileID != second.FileID || first.Checksum != second.Checksum || first.Size != second.Size {
		t.Fatalf("replay did not return the immutable output: first=%+v second=%+v", first, second)
	}
	web019TrackFile(t, files, session, first.FileID)
	before, err := files.StatFile(ctx, session, first.FileID)
	if err != nil {
		t.Fatalf("stat immutable output: %v", err)
	}
	body, _, err := files.ReadFile(ctx, session, first.FileID)
	if err != nil {
		t.Fatalf("read immutable output: %v", err)
	}
	hash := sha256.New()
	size, err := io.Copy(hash, body)
	_ = body.Close()
	if err != nil || size != before.Size || hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(before.SHA256) {
		t.Fatalf("immutable output bytes changed: size=%d err=%v", size, err)
	}
}

func web019AssertWorkerRejectsBadMetadata(t *testing.T, ctx context.Context, handler *media.V2Handler,
	files core.FilesCapability, session core.Session, sourceID, snapshotID string,
	profile mediaprofile.Profile, profileDigest string, maxStaged int64) {
	t.Helper()
	sourceFile, err := files.StatFile(ctx, session, sourceID)
	if err != nil {
		t.Fatalf("stat reject-case source: %v", err)
	}
	base := web019WorkRequest(uuid.NewString(), snapshotID, sourceID, sourceFile.SHA256, web019SHA("input"),
		web019ProcessorVersion, web019RenditionSmall, profile)
	base.ProfileDigest = profileDigest
	tests := []struct {
		name string
		wrap func() *web019V2Files
		err  error
	}{
		{"oversize source", func() *web019V2Files {
			size := maxStaged + 1
			return &web019V2Files{testCoreFilesAdapter: testCoreFilesAdapter{files: files, session: session}, size: &size}
		}, media.ErrTaskConflict},
		{"checksum mismatch", func() *web019V2Files {
			return &web019V2Files{testCoreFilesAdapter: testCoreFilesAdapter{files: files, session: session}, checksum: strings.Repeat("0", 64)}
		}, media.ErrTaskConflict},
		{"MIME mismatch", func() *web019V2Files {
			return &web019V2Files{testCoreFilesAdapter: testCoreFilesAdapter{files: files, session: session}, contentType: "application/octet-stream"}
		}, media.ErrInvalidRequest},
	}
	for _, test := range tests {
		rejecting, err := media.NewV2Handler(test.wrap(), web019HandlerData(handler), web019IsolatedProbeRunner{}, 1, maxStaged)
		if err != nil {
			t.Fatalf("construct reject-case worker for %s: %v", test.name, err)
		}
		request := base
		request.JobID = uuid.NewString()
		if _, err := rejecting.Handle(ctx, uuid.NewString(), request); !errors.Is(err, test.err) {
			t.Fatalf("%s = %v, want %v", test.name, err, test.err)
		}
	}
}

func web019AssertResourceBounds(t *testing.T, ctx context.Context, sandboxConfig media.DockerSandboxConfig,
	files core.FilesCapability, session core.Session, data media.DataCapability, snapshotID string,
	profile mediaprofile.Profile, processorVersion, scenarioID string) {
	t.Helper()
	profileDigest, err := mediaprofile.Digest(profile, processorVersion)
	if err != nil {
		t.Fatalf("compute resource-bound profile digest: %v", err)
	}
	resourceSource := web019CreateFile(t, ctx, files, session, scenarioID+"-resource-valid", web019PNG(45), "image/png")
	setName := "web019-limits-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
	fileSet, err := files.CreateManagedFileSet(ctx, session, setName, "media", "features")
	if err != nil {
		t.Fatalf("create resource-bound FileSet: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		current, err := files.GetManagedFileSet(cleanupCtx, session, fileSet.ID)
		if err == nil {
			_ = files.DeleteManagedFileSet(cleanupCtx, session, fileSet.ID, current.Revision)
		}
	})
	if _, err := files.AddFileToManagedSet(ctx, session, fileSet.ID, resourceSource, fileSet.Revision); err != nil {
		t.Fatalf("add valid source to resource-bound FileSet: %v", err)
	}

	oversize := web019CreateFile(t, ctx, files, session, scenarioID+"-pixel-limit", web019PNGSize(80, 80, 55), "image/png")
	currentSet, err := files.GetManagedFileSet(ctx, session, fileSet.ID)
	if err != nil {
		t.Fatalf("read resource-bound FileSet: %v", err)
	}
	if _, err := files.AddFileToManagedSet(ctx, session, fileSet.ID, oversize, currentSet.Revision); err != nil {
		t.Fatalf("add over-pixel source to resource-bound FileSet: %v", err)
	}
	oversizeBefore, err := files.StatFile(ctx, session, oversize)
	if err != nil {
		t.Fatalf("stat over-pixel source: %v", err)
	}
	resourceRunner := &web019Runner{inner: mustWeb019Sandbox(t, ctx, sandboxConfig)}
	resourceHandler, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data,
		resourceRunner, 2, sandboxConfig.MaxInputBytes+sandboxConfig.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct pixel-bound worker: %v", err)
	}
	overPixelRequest := web019WorkRequest(uuid.NewString(), snapshotID, oversize, oversizeBefore.SHA256,
		web019SHA(scenarioID+"-pixel-limit"), processorVersion, web019RenditionSmall, profile)
	overPixelRequest.ProfileDigest = profileDigest
	if _, err := resourceHandler.Handle(ctx, uuid.NewString(), overPixelRequest); !errors.Is(err, media.ErrRunnerFailed) {
		t.Fatalf("source above max_pixels = %v, want FFmpeg worker failure", err)
	}
	web019AssertFileSetMembers(t, ctx, files, session, fileSet.ID, resourceSource, oversize)
	web019AssertMediaStagingEmpty(t, sandboxConfig.StagingRoot)
	oversizeAfter, err := files.StatFile(ctx, session, oversize)
	if err != nil || oversizeAfter.SHA256 != oversizeBefore.SHA256 || oversizeAfter.Revision != oversizeBefore.Revision {
		t.Fatalf("over-pixel source changed: before=%+v after=%+v err=%v", oversizeBefore, oversizeAfter, err)
	}

	outputBoundConfig := sandboxConfig
	outputBoundConfig.MaxOutputBytes = 1
	outputBoundSandbox := mustWeb019Sandbox(t, ctx, outputBoundConfig)
	outputBoundHandler, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data,
		outputBoundSandbox, 1, sandboxConfig.MaxInputBytes+sandboxConfig.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct output-bound worker: %v", err)
	}
	validSource, err := files.StatFile(ctx, session, resourceSource)
	if err != nil {
		t.Fatalf("stat valid source for output bound: %v", err)
	}
	outputBoundRequest := web019WorkRequest(uuid.NewString(), snapshotID, resourceSource, validSource.SHA256,
		web019SHA(scenarioID+"-output-limit"), processorVersion, web019RenditionSmall, profile)
	outputBoundRequest.ProfileDigest = profileDigest
	if _, err := outputBoundHandler.Handle(ctx, uuid.NewString(), outputBoundRequest); !errors.Is(err, media.ErrOutputInvalid) {
		t.Fatalf("derivative above max_output_bytes = %v, want ErrOutputInvalid", err)
	}
	web019AssertFileSetMembers(t, ctx, files, session, fileSet.ID, resourceSource, oversize)
	web019AssertMediaStagingEmpty(t, sandboxConfig.StagingRoot)

	videoProfile, err := mediaprofile.ValidateProfile(json.RawMessage(`{"accept":"video","video":{"maxWidth":32,"maxHeight":32,"poster":"poster"}}`))
	if err != nil {
		t.Fatalf("construct bounded video profile: %v", err)
	}
	videoDigest, err := mediaprofile.Digest(videoProfile, processorVersion)
	if err != nil {
		t.Fatalf("compute video profile digest: %v", err)
	}
	videoBody := web019BuildVideoFixture(t, ctx, sandboxConfig, 1, 10)
	videoAtLimitBody := web019BuildVideoFixture(t, ctx, sandboxConfig, 1, 2)
	frameBoundConfig := sandboxConfig
	frameBoundConfig.MaxFrames = 2
	frameSandbox := mustWeb019Sandbox(t, ctx, frameBoundConfig)
	frameSource := web019CreateFile(t, ctx, files, session, scenarioID+"-frame-limit", videoBody, "video/mp4")
	frameSourceBefore, err := files.StatFile(ctx, session, frameSource)
	if err != nil {
		t.Fatalf("stat frame-bound video source: %v", err)
	}
	frameAtLimitSource := web019CreateFile(t, ctx, files, session, scenarioID+"-frame-at-limit", videoAtLimitBody, "video/mp4")
	frameAtLimitBefore, err := files.StatFile(ctx, session, frameAtLimitSource)
	if err != nil {
		t.Fatalf("stat at-limit video source: %v", err)
	}
	frameSetName := "web019-frame-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
	frameSet, err := files.CreateManagedFileSet(ctx, session, frameSetName, "media", "features")
	if err != nil {
		t.Fatalf("create frame-bound FileSet: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		current, err := files.GetManagedFileSet(cleanupCtx, session, frameSet.ID)
		if err == nil {
			_ = files.DeleteManagedFileSet(cleanupCtx, session, frameSet.ID, current.Revision)
		}
	})
	if _, err := files.AddFileToManagedSet(ctx, session, frameSet.ID, frameSource, frameSet.Revision); err != nil {
		t.Fatalf("add frame-bound source to FileSet: %v", err)
	}
	currentFrameSet, err := files.GetManagedFileSet(ctx, session, frameSet.ID)
	if err != nil {
		t.Fatalf("read frame-bound FileSet before adding boundary source: %v", err)
	}
	if _, err := files.AddFileToManagedSet(ctx, session, frameSet.ID, frameAtLimitSource, currentFrameSet.Revision); err != nil {
		t.Fatalf("add at-limit source to FileSet: %v", err)
	}
	frameHandler, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data,
		frameSandbox, 1, sandboxConfig.MaxInputBytes+sandboxConfig.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct frame-bound worker: %v", err)
	}
	frameRequest := web019WorkRequest(uuid.NewString(), uuid.NewString(), frameSource, frameSourceBefore.SHA256,
		web019SHA(scenarioID+"-frame-limit"), processorVersion, "video", videoProfile)
	frameRequest.ProfileDigest = videoDigest
	if _, err := frameHandler.Handle(ctx, uuid.NewString(), frameRequest); !errors.Is(err, media.ErrFrameLimitExceeded) {
		t.Fatalf("ten-frame input under max_frames=2 = %v, want media.ErrFrameLimitExceeded", err)
	}
	web019AssertExactFileSetMembers(t, ctx, files, session, frameSet.ID, frameSource, frameAtLimitSource)
	frameSourceAfter, err := files.StatFile(ctx, session, frameSource)
	if err != nil || frameSourceAfter.SHA256 != frameSourceBefore.SHA256 || frameSourceAfter.Revision != frameSourceBefore.Revision {
		t.Fatalf("over-limit video source changed: before=%+v after=%+v err=%v", frameSourceBefore, frameSourceAfter, err)
	}
	web019AssertMediaStagingEmpty(t, sandboxConfig.StagingRoot)

	frameAtLimitRequest := web019WorkRequest(uuid.NewString(), uuid.NewString(), frameAtLimitSource, frameAtLimitBefore.SHA256,
		web019SHA(scenarioID+"-frame-at-limit"), processorVersion, "video", videoProfile)
	frameAtLimitRequest.ProfileDigest = videoDigest
	frameResult, err := frameHandler.Handle(ctx, uuid.NewString(), frameAtLimitRequest)
	if err != nil || !frameResult.Ready || frameResult.ContentType != "video/mp4" {
		t.Fatalf("at-limit video result = %+v, %v", frameResult, err)
	}
	web019TrackFile(t, files, session, frameResult.FileID)
	videoOutput, _, err := files.ReadFile(ctx, session, frameResult.FileID)
	if err != nil {
		t.Fatalf("read frame-bounded video output: %v", err)
	}
	videoBytes, err := io.ReadAll(videoOutput)
	_ = videoOutput.Close()
	if err != nil {
		t.Fatalf("read frame-bounded output bytes: %v", err)
	}
	if frames := web019CountVideoFrames(t, ctx, sandboxConfig, videoBytes); frames != 2 {
		t.Fatalf("video rendition frame count = %d, want configured max_frames 2", frames)
	}
	web019AssertExactFileSetMembers(t, ctx, files, session, frameSet.ID, frameSource, frameAtLimitSource, frameResult.FileID)
	frameAtLimitAfter, err := files.StatFile(ctx, session, frameAtLimitSource)
	if err != nil || frameAtLimitAfter.SHA256 != frameAtLimitBefore.SHA256 || frameAtLimitAfter.Revision != frameAtLimitBefore.Revision {
		t.Fatalf("at-limit source changed: before=%+v after=%+v err=%v", frameAtLimitBefore, frameAtLimitAfter, err)
	}
	web019AssertMediaStagingEmpty(t, sandboxConfig.StagingRoot)

	twoStreamBody := web019BuildVideoFixture(t, ctx, sandboxConfig, 2, 2)
	streamBoundConfig := sandboxConfig
	streamBoundConfig.MaxStreams = 1
	streamSandbox := mustWeb019Sandbox(t, ctx, streamBoundConfig)
	streamSource := web019CreateFile(t, ctx, files, session, scenarioID+"-stream-limit", twoStreamBody, "video/mp4")
	streamSourceBefore, err := files.StatFile(ctx, session, streamSource)
	if err != nil {
		t.Fatalf("stat stream-bound source: %v", err)
	}
	streamSetName := "web019-stream-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
	streamSet, err := files.CreateManagedFileSet(ctx, session, streamSetName, "media", "features")
	if err != nil {
		t.Fatalf("create stream-bound FileSet: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		current, err := files.GetManagedFileSet(cleanupCtx, session, streamSet.ID)
		if err == nil {
			_ = files.DeleteManagedFileSet(cleanupCtx, session, streamSet.ID, current.Revision)
		}
	})
	if _, err := files.AddFileToManagedSet(ctx, session, streamSet.ID, streamSource, streamSet.Revision); err != nil {
		t.Fatalf("add stream-bound source to FileSet: %v", err)
	}
	streamHandler, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data,
		streamSandbox, 1, sandboxConfig.MaxInputBytes+sandboxConfig.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct stream-bound worker: %v", err)
	}
	streamRequest := web019WorkRequest(uuid.NewString(), uuid.NewString(), streamSource, streamSourceBefore.SHA256,
		web019SHA(scenarioID+"-stream-limit"), processorVersion, "video", videoProfile)
	streamRequest.ProfileDigest = videoDigest
	if _, err := streamHandler.Handle(ctx, uuid.NewString(), streamRequest); !errors.Is(err, media.ErrRunnerFailed) {
		t.Fatalf("source above max_streams = %v, want FFmpeg worker failure", err)
	}
	web019AssertFileSetContainsOnly(t, ctx, files, session, streamSet.ID, streamSource)
	streamSourceAfter, err := files.StatFile(ctx, session, streamSource)
	if err != nil || streamSourceAfter.SHA256 != streamSourceBefore.SHA256 || streamSourceAfter.Revision != streamSourceBefore.Revision {
		t.Fatalf("stream-bound source changed: before=%+v after=%+v err=%v", streamSourceBefore, streamSourceAfter, err)
	}
	web019AssertMediaStagingEmpty(t, sandboxConfig.StagingRoot)

	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	concurrencyRunner := &web019Runner{inner: mustWeb019Sandbox(t, ctx, sandboxConfig),
		processEntered: entered, processRelease: release}
	concurrentHandler, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data,
		concurrencyRunner, 2, sandboxConfig.MaxInputBytes+sandboxConfig.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct concurrency-bound worker: %v", err)
	}
	type workResult struct {
		index  int
		result mediaprofile.WorkResult
		err    error
	}
	results := make(chan workResult, 3)
	concurrentSources := make([]string, 3)
	concurrentSets := make([]core.FileSet, 3)
	for index := 0; index < 3; index++ {
		concurrentSources[index] = web019CreateFile(t, ctx, files, session,
			fmt.Sprintf("%s-concurrent-source-%d", scenarioID, index), web019PNG(byte(70+index)), "image/png")
		name := "web019-concurrent-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
		concurrentSets[index], err = files.CreateManagedFileSet(ctx, session, name, "media", "features")
		if err != nil {
			t.Fatalf("create concurrency FileSet %d: %v", index, err)
		}
		set := concurrentSets[index]
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			current, err := files.GetManagedFileSet(cleanupCtx, session, set.ID)
			if err == nil {
				_ = files.DeleteManagedFileSet(cleanupCtx, session, set.ID, current.Revision)
			}
		})
		if _, err := files.AddFileToManagedSet(ctx, session, set.ID, concurrentSources[index], set.Revision); err != nil {
			t.Fatalf("add concurrency source %d to FileSet: %v", index, err)
		}
	}
	for index := 0; index < 3; index++ {
		index := index
		go func() {
			source, err := files.StatFile(ctx, session, concurrentSources[index])
			if err != nil {
				results <- workResult{index: index, err: err}
				return
			}
			request := web019WorkRequest(uuid.NewString(), snapshotID, concurrentSources[index], source.SHA256,
				web019SHA(fmt.Sprintf("%s-concurrent-%d", scenarioID, index)), processorVersion, web019RenditionSmall, profile)
			request.ProfileDigest = profileDigest
			result, err := concurrentHandler.Handle(ctx, uuid.NewString(), request)
			results <- workResult{index: index, result: result, err: err}
		}()
	}
	for count := 0; count < 2; count++ {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatalf("only %d media tasks entered configured concurrency: %v", count, ctx.Err())
		case <-time.After(20 * time.Second):
			t.Fatalf("only %d media tasks entered configured concurrency", count)
		}
	}
	select {
	case <-entered:
		t.Fatal("third media task entered while both configured worker slots were occupied")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	for count := 0; count < 3; count++ {
		select {
		case completed := <-results:
			if completed.err != nil || !completed.result.Ready {
				t.Fatalf("concurrent derivative result = %+v, %v", completed.result, completed.err)
			}
			web019TrackFile(t, files, session, completed.result.FileID)
			web019AssertFileSetMembers(t, ctx, files, session, concurrentSets[completed.index].ID,
				concurrentSources[completed.index], completed.result.FileID)
		case <-ctx.Done():
			t.Fatalf("concurrent media tasks did not finish: %v", ctx.Err())
		}
	}
	if concurrencyRunner.maxActive.Load() != 2 {
		t.Fatalf("observed media processing concurrency %d, want 2", concurrencyRunner.maxActive.Load())
	}
	web019AssertMediaStagingEmpty(t, sandboxConfig.StagingRoot)
}

func mustWeb019Sandbox(t *testing.T, ctx context.Context, config media.DockerSandboxConfig) *media.DockerSandbox {
	t.Helper()
	sandbox, err := media.NewDockerSandbox(ctx, config)
	if err != nil {
		t.Fatalf("construct verified Media sandbox: %v", err)
	}
	return sandbox
}

func web019AssertFileSetMembers(t *testing.T, ctx context.Context, files core.FilesCapability,
	session core.Session, fileSetID, expectedSource, expectedOversize string) {
	t.Helper()
	items, _, err := files.ListFileSet(ctx, session, fileSetID, "", 100)
	if err != nil || len(items) != 2 {
		t.Fatalf("FileSet members = %d, err=%v; want the two original source files only", len(items), err)
	}
	seen := map[string]bool{}
	for _, item := range items {
		seen[item.ID] = true
	}
	if !seen[expectedSource] || !seen[expectedOversize] {
		t.Fatalf("FileSet members = %v, want source files %s and %s", seen, expectedSource, expectedOversize)
	}
}

func web019AssertFileSetContainsOnly(t *testing.T, ctx context.Context, files core.FilesCapability,
	session core.Session, fileSetID, expectedSource string) {
	t.Helper()
	items, _, err := files.ListFileSet(ctx, session, fileSetID, "", 100)
	if err != nil || len(items) != 1 || items[0].ID != expectedSource {
		t.Fatalf("FileSet after rejected source = %+v, err=%v; want source %s only", items, err, expectedSource)
	}
}

func web019AssertExactFileSetMembers(t *testing.T, ctx context.Context, files core.FilesCapability,
	session core.Session, fileSetID string, expected ...string) {
	t.Helper()
	items, _, err := files.ListFileSet(ctx, session, fileSetID, "", 100)
	if err != nil || len(items) != len(expected) {
		t.Fatalf("FileSet has %d members, err=%v; want exactly %d", len(items), err, len(expected))
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		seen[item.ID] = true
	}
	for _, id := range expected {
		if !seen[id] {
			t.Fatalf("FileSet lacks expected member %s: %v", id, seen)
		}
	}
}

func web019CreateWorkerFileSet(t *testing.T, ctx context.Context, files core.FilesCapability,
	session core.Session, namespace, label string, sources ...string) string {
	t.Helper()
	setName := "web019-" + label + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
	set, err := files.CreateManagedFileSet(ctx, session, setName, namespace, "features")
	if err != nil {
		t.Fatalf("create %s FileSet: %v", label, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		current, err := files.GetManagedFileSet(cleanupCtx, session, set.ID)
		if err == nil {
			_ = files.DeleteManagedFileSet(cleanupCtx, session, set.ID, current.Revision)
		}
	})
	for _, source := range sources {
		set, err = files.AddFileToManagedSet(ctx, session, set.ID, source, set.Revision)
		if err != nil {
			t.Fatalf("add %s source %s to FileSet: %v", label, source, err)
		}
	}
	return set.ID
}

func web019AssertMediaCancellationRecovery(t *testing.T, ctx context.Context, sandbox *media.DockerSandbox,
	config media.DockerSandboxConfig, files core.FilesCapability, session core.Session, data media.DataCapability,
	snapshotID string, profile mediaprofile.Profile, processorVersion, name string) {
	t.Helper()
	source := web019CreateFile(t, ctx, files, session, name+"-source", web019PNG(83), "image/png")
	sourceBefore, err := files.StatFile(ctx, session, source)
	if err != nil {
		t.Fatalf("stat cancellation source: %v", err)
	}
	setID := web019CreateWorkerFileSet(t, ctx, files, session, "media", "recovery", source)
	taskID := uuid.NewString()
	request := web019WorkRequest(taskID, snapshotID, source, sourceBefore.SHA256,
		web019SHA(name+"-input"), processorVersion, web019RenditionSmall, profile)
	task := contracts.OperationTask{TaskID: taskID, EmissionKey: request.IdempotencyKey, Payload: web019JSON(request)}
	entered := make(chan struct{}, 1)
	gateRunner := &web019Runner{inner: sandbox, processEntered: entered, processRelease: make(chan struct{})}
	first, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data, gateRunner,
		1, config.MaxInputBytes+config.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct cancellation worker: %v", err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	resultCh := make(chan error, 1)
	go func() {
		_, err := first.WorkerHandler(cancelCtx, task)
		resultCh <- err
	}()
	select {
	case <-entered:
		cancel()
	case <-ctx.Done():
		cancel()
		t.Fatalf("worker context expired before cancellation gate: %v", ctx.Err())
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("worker did not enter the cancellation gate")
	}
	select {
	case err := <-resultCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled worker result = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled worker did not return")
	}

	key := contracts.RecordKey{Namespace: media.DataNamespace, ScopeType: media.DataScopeType, ScopeID: taskID, RecordKey: "v2"}
	saved, err := data.Get(ctx, key)
	if err != nil || saved.PayloadVersion != media.V2RunPayloadVersion {
		t.Fatalf("read durable state after cancellation: version=%d err=%v", saved.PayloadVersion, err)
	}
	var durable struct {
		TaskID    string `json:"task_id"`
		State     string `json:"state"`
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(saved.Payload, &durable); err != nil || durable.TaskID != taskID ||
		(durable.State != "processing" && durable.State != "retryable_failed") {
		t.Fatalf("durable cancelled task = %+v, unmarshal err=%v", durable, err)
	}
	web019AssertFileSetContainsOnly(t, ctx, files, session, setID, source)
	web019AssertMediaStagingEmpty(t, config.StagingRoot)

	// Reconstruct the worker over the same Core durable store, then retry with
	// the identical task, profile, source and emission key.
	restarted, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data,
		&web019Runner{inner: sandbox}, 1, config.MaxInputBytes+config.MaxOutputBytes)
	if err != nil {
		t.Fatalf("reconstruct Media worker after cancellation: %v", err)
	}
	retryOutcome, err := restarted.WorkerHandler(ctx, task)
	if err != nil {
		t.Fatalf("retry cancelled durable task: %v", err)
	}
	var firstResult mediaprofile.WorkResult
	if err := json.Unmarshal(retryOutcome.Result, &firstResult); err != nil || !firstResult.Ready || firstResult.FileID == "" {
		t.Fatalf("retry result = %+v, unmarshal err=%v", firstResult, err)
	}
	restartedAgain, err := media.NewV2Handler(testCoreFilesAdapter{files: files, session: session}, data,
		&web019Runner{inner: sandbox}, 1, config.MaxInputBytes+config.MaxOutputBytes)
	if err != nil {
		t.Fatalf("reconstruct Media worker for idempotent replay: %v", err)
	}
	replayOutcome, err := restartedAgain.WorkerHandler(ctx, task)
	if err != nil {
		t.Fatalf("replay completed durable task: %v", err)
	}
	var replay mediaprofile.WorkResult
	if err := json.Unmarshal(replayOutcome.Result, &replay); err != nil || replay.FileID != firstResult.FileID ||
		replay.Checksum != firstResult.Checksum || replay.Size != firstResult.Size {
		t.Fatalf("retry replay changed immutable output: first=%+v replay=%+v err=%v", firstResult, replay, err)
	}
	web019TrackFile(t, files, session, firstResult.FileID)
	web019AssertExactFileSetMembers(t, ctx, files, session, setID, source, firstResult.FileID)
	web019AssertOriginalFileUnchanged(t, ctx, files, session, source, sourceBefore)
	web019AssertMediaStagingEmpty(t, config.StagingRoot)
}

func web019AssertMediaCleanup(t *testing.T, ctx context.Context, sandbox *media.DockerSandbox,
	config media.DockerSandboxConfig, files core.FilesCapability, session core.Session, data media.DataCapability,
	snapshotID string, profile mediaprofile.Profile, processorVersion, name string) {
	t.Helper()
	successSource := web019CreateFile(t, ctx, files, session, name+"-success", web019PNG(103), "image/png")
	failureSource := web019CreateFile(t, ctx, files, session, name+"-over-pixel", web019PNGSize(80, 80, 11), "image/png")
	cancelSource := web019CreateFile(t, ctx, files, session, name+"-cancel", web019PNG(44), "image/png")
	setID := web019CreateWorkerFileSet(t, ctx, files, session, "media", "cleanup", successSource, failureSource, cancelSource)
	adapter := testCoreFilesAdapter{files: files, session: session}
	newTask := func(source, input string) contracts.OperationTask {
		file, err := files.StatFile(ctx, session, source)
		if err != nil {
			t.Fatalf("stat %s cleanup source: %v", input, err)
		}
		taskID := uuid.NewString()
		request := web019WorkRequest(taskID, snapshotID, source, file.SHA256, web019SHA(input),
			processorVersion, web019RenditionSmall, profile)
		return contracts.OperationTask{TaskID: taskID, EmissionKey: request.IdempotencyKey, Payload: web019JSON(request)}
	}

	successTask := newTask(successSource, name+"-success")
	successHandler, err := media.NewV2Handler(adapter, data, &web019Runner{inner: sandbox}, 1,
		config.MaxInputBytes+config.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct cleanup success worker: %v", err)
	}
	successOutcome, err := successHandler.WorkerHandler(ctx, successTask)
	if err != nil {
		t.Fatalf("process successful cleanup case: %v", err)
	}
	var success mediaprofile.WorkResult
	if err := json.Unmarshal(successOutcome.Result, &success); err != nil || !success.Ready || success.FileID == "" {
		t.Fatalf("successful cleanup result = %+v, unmarshal err=%v", success, err)
	}
	web019TrackFile(t, files, session, success.FileID)
	successBefore, err := files.StatFile(ctx, session, success.FileID)
	if err != nil || successBefore.SHA256 != success.Checksum || successBefore.Size != success.Size {
		t.Fatalf("stat committed immutable output: result=%+v file=%+v err=%v", success, successBefore, err)
	}
	web019AssertMediaStagingEmpty(t, config.StagingRoot)

	// A real FFmpeg rejection occurs after the source has been staged; the
	// worker must remove that temporary directory and leave the set untouched.
	failureTask := newTask(failureSource, name+"-failure")
	failureHandler, err := media.NewV2Handler(adapter, data, &web019Runner{inner: sandbox}, 1,
		config.MaxInputBytes+config.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct cleanup failure worker: %v", err)
	}
	if _, err := failureHandler.WorkerHandler(ctx, failureTask); !errors.Is(err, media.ErrRunnerFailed) {
		t.Fatalf("over-pixel cleanup failure = %v, want isolated FFmpeg rejection", err)
	}
	web019AssertExactFileSetMembers(t, ctx, files, session, setID, successSource, failureSource, cancelSource, success.FileID)
	web019AssertMediaStagingEmpty(t, config.StagingRoot)

	// Cancellation while the registered worker operation is processing leaves
	// no new Core output and cannot remove the prior committed immutable file.
	cancelTask := newTask(cancelSource, name+"-cancel")
	entered := make(chan struct{}, 1)
	cancelHandler, err := media.NewV2Handler(adapter, data,
		&web019Runner{inner: sandbox, processEntered: entered, processRelease: make(chan struct{})}, 1,
		config.MaxInputBytes+config.MaxOutputBytes)
	if err != nil {
		t.Fatalf("construct cleanup cancellation worker: %v", err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	resultCh := make(chan error, 1)
	go func() {
		_, err := cancelHandler.WorkerHandler(cancelCtx, cancelTask)
		resultCh <- err
	}()
	select {
	case <-entered:
		cancel()
	case <-ctx.Done():
		cancel()
		t.Fatalf("cleanup context expired before cancellation gate: %v", ctx.Err())
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("cleanup worker did not enter cancellation gate")
	}
	select {
	case err := <-resultCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cleanup cancellation result = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cleanup cancellation did not return")
	}
	web019AssertExactFileSetMembers(t, ctx, files, session, setID, successSource, failureSource, cancelSource, success.FileID)
	web019AssertMediaStagingEmpty(t, config.StagingRoot)
	after, err := files.StatFile(ctx, session, success.FileID)
	if err != nil || after.ID != successBefore.ID || after.SHA256 != successBefore.SHA256 || after.Size != successBefore.Size {
		t.Fatalf("committed output changed during failed/cancelled jobs: before=%+v after=%+v err=%v", successBefore, after, err)
	}
}

func web019AssertOriginalFileUnchanged(t *testing.T, ctx context.Context, files core.FilesCapability,
	session core.Session, source string, before core.File) {
	t.Helper()
	after, err := files.StatFile(ctx, session, source)
	if err != nil || after.ID != before.ID || after.SHA256 != before.SHA256 || after.Size != before.Size || after.Revision != before.Revision {
		t.Fatalf("original source changed: before=%+v after=%+v err=%v", before, after, err)
	}
}

func web019BuildVideoFixture(t *testing.T, ctx context.Context, config media.DockerSandboxConfig, streams, frames int) []byte {
	t.Helper()
	if streams < 1 || frames < 1 {
		t.Fatal("video fixture requires positive stream and frame counts")
	}
	work := t.TempDir()
	if err := os.Chmod(work, 0o700); err != nil {
		t.Fatalf("secure video fixture staging: %v", err)
	}
	containerName := "zubrium-media-fixture-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	args := []string{
		"run", "--rm", "--name", containerName, "--platform", "linux/amd64",
		"--network", "none", "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true", "--security-opt", "apparmor=docker-default",
		"--cpus", config.CPUs, "--memory", strconv.FormatInt(config.MemoryLimitBytes, 10),
		"--pids-limit", strconv.FormatInt(config.PIDsLimit, 10), "--volume", work + ":/work:rw",
		"--entrypoint", "/bin/ffmpeg", config.Image,
		"-nostdin", "-hide_banner", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=32x32:r=2:d=10",
	}
	for index := 0; index < streams; index++ {
		args = append(args, "-map", "0:v:0")
	}
	args = append(args, "-frames:v", strconv.Itoa(frames), "-threads", "1", "-c:v", "libx264",
		"-pix_fmt", "yuv420p", "-f", "mp4", "/work/source.mp4")
	fixtureCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := websiteExecutorCommand(fixtureCtx, config.Executor, args...)
	command.Dir = work
	output, err := command.CombinedOutput()
	if err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		cleanup := websiteExecutorCommand(cleanupCtx, config.Executor, "rm", "-f", containerName)
		_ = cleanup.Run()
		t.Fatalf("generate %d-stream, %d-frame test video: %v: %s", streams, frames, err, strings.TrimSpace(string(output)))
	}
	video, err := os.ReadFile(filepath.Join(work, "source.mp4"))
	if err != nil || len(video) == 0 {
		t.Fatalf("read generated %d-stream test video: bytes=%d err=%v", streams, len(video), err)
	}
	return video
}

func web019CountVideoFrames(t *testing.T, ctx context.Context, config media.DockerSandboxConfig, video []byte) int {
	t.Helper()
	work := t.TempDir()
	if err := os.Chmod(work, 0o700); err != nil {
		t.Fatalf("secure frame-count staging: %v", err)
	}
	path := filepath.Join(work, "output.mp4")
	if err := os.WriteFile(path, video, 0o600); err != nil {
		t.Fatalf("stage frame-count input: %v", err)
	}
	containerName := "zubrium-media-framecount-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	args := []string{
		"run", "--rm", "--name", containerName, "--platform", "linux/amd64",
		"--network", "none", "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true", "--security-opt", "apparmor=docker-default",
		"--cpus", config.CPUs, "--memory", strconv.FormatInt(config.MemoryLimitBytes, 10),
		"--pids-limit", strconv.FormatInt(config.PIDsLimit, 10), "--volume", work + ":/work:ro",
		"--entrypoint", "/bin/ffprobe", config.Image, "-v", "error", "-select_streams", "v:0",
		"-count_frames", "-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", "/work/output.mp4",
	}
	probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := websiteExecutorCommand(probeCtx, config.Executor, args...)
	command.Dir = work
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("count output video frames: %v: %s", err, strings.TrimSpace(string(output)))
	}
	frames, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		t.Fatalf("parse frame count %q: %v", strings.TrimSpace(string(output)), err)
	}
	return frames
}

func web019AssertMediaStagingEmpty(t *testing.T, staging string) {
	t.Helper()
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatalf("Media staging after worker operation has %d entries, err=%v", len(entries), err)
	}
}

// web019IsolatedProbeRunner satisfies construction only; the negative cases
// reject source metadata before execution, so Process is never called.
type web019IsolatedProbeRunner struct{}

func (web019IsolatedProbeRunner) Isolated() bool { return true }
func (web019IsolatedProbeRunner) Process(context.Context, mediaprofile.WorkRequest, mediaprofile.Profile, io.Reader) (media.ProcessedOutput, error) {
	return media.ProcessedOutput{}, errors.New("web019 unexpected processing")
}

// web019HandlerData is intentionally unused for reject cases: each case uses a
// fresh task identity and never reaches a durable state write.
func web019HandlerData(*media.V2Handler) media.DataCapability { return web019RejectData{} }

type web019RejectData struct{}

func (web019RejectData) Get(context.Context, contracts.RecordKey) (contracts.Record, error) {
	return contracts.Record{}, contracts.ErrRecordNotFound
}
func (web019RejectData) Put(context.Context, contracts.RecordKey, contracts.RecordValue, int64) (contracts.Record, error) {
	return contracts.Record{}, contracts.ErrRecordInvalid
}

func web019WorkRequest(jobID, snapshotID, sourceID, sourceSHA, inputDigest, processorVersion, outputName string, profile mediaprofile.Profile) mediaprofile.WorkRequest {
	digest, _ := mediaprofile.Digest(profile, processorVersion)
	return mediaprofile.WorkRequest{
		Version: mediaprofile.WorkContractVersion, JobID: jobID, SnapshotID: snapshotID,
		PlacementID: web019PlacementID, FieldPath: web019FieldPath, SourceFileID: sourceID,
		SourceSHA256: sourceSHA, ProfileDigest: digest, ProcessorVersion: processorVersion,
		OutputName: outputName, IdempotencyKey: "media:direct:" + jobID,
		InputDigest: inputDigest, Profile: profile,
	}
}

func web019Manifest(t *testing.T) ([]byte, mediaprofile.Profile, []byte) {
	t.Helper()
	argumentMedia := map[string]any{
		"accept": "raster-image",
		"renditions": []any{
			map[string]any{"name": web019RenditionSmall, "width": 120, "height": 120, "fit": "cover"},
			map[string]any{"name": web019RenditionLarge, "width": 360, "height": 360, "fit": "contain"},
		},
	}
	argumentRaw, err := json.Marshal(argumentMedia)
	if err != nil {
		t.Fatalf("marshal arguments x-media declaration: %v", err)
	}
	xMedia := map[string]any{
		"accept": "raster-image",
		"renditions": []any{
			map[string]any{"name": web019RenditionSmall, "width": 240, "height": 240, "fit": "cover"},
			map[string]any{"name": web019RenditionLarge, "width": 480, "height": 480, "fit": "contain"},
		},
	}
	raw, err := json.Marshal(xMedia)
	if err != nil {
		t.Fatalf("marshal x-media declaration: %v", err)
	}
	profile, err := mediaprofile.ValidateProfile(raw)
	if err != nil {
		t.Fatalf("invalid x-media fixture: %v", err)
	}
	manifest := web019JSON(map[string]any{
		"formatVersion": 1, "kind": "placement", "dependencies": []any{}, "key": web019FeatureID, "name": "WEB-019 Hero",
		"version": web019FeatureVersion, "engineApi": "website-runtime-api/v2", "slots": []string{"main"},
		"arguments": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"hero": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"image": map[string]any{"type": "string", "format": "media", "x-media": json.RawMessage(argumentRaw)},
					},
				},
			},
		},
		"dataInputs": []any{map[string]any{
			"key": "hero", "kind": "record",
			"fields": []any{map[string]any{
				"path": "/image", "type": "media", "profile": map[string]any{"x-media": json.RawMessage(raw)},
			}},
		}},
		"runtime": map[string]any{"abi": featureruntime.ABI, "entry": "assets/app.js", "styles": []string{}},
	})
	files := map[string]struct{}{"assets/app.js": {}}
	if _, err := featureruntime.ResolveMediaProfile(manifest, files, "dataInputs", web019FieldPath); err != nil {
		t.Fatalf("manifest fixture has no pinned media profile: %v", err)
	}
	return manifest, profile, raw
}

func web019CreateFile(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session, name string, body []byte, contentType string) string {
	t.Helper()
	id, err := files.CreateFile(ctx, core.FileCritical, session, uuid.NewString(), []string{"features"},
		map[string]string{"web019_file": name}, contentType, int64(len(body)), bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create run-owned source file %s: %v", name, err)
	}
	web019TrackFile(t, files, session, id)
	return id
}

func web019TrackFile(t *testing.T, files core.FilesCapability, session core.Session, id string) {
	t.Helper()
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		current, err := files.StatFile(cleanupCtx, session, id)
		if err == nil {
			_ = files.DeleteFile(cleanupCtx, session, id, current.Revision)
		}
	})
}

func web019PNG(color byte) []byte {
	return web019PNGSize(32, 32, color)
}

func web019PNGSize(width, height int, color byte) []byte {
	raw := make([]byte, 0, height*(1+width*3))
	for y := 0; y < height; y++ {
		raw = append(raw, 0)
		for x := 0; x < width; x++ {
			raw = append(raw, color, uint8(x*4), uint8(y*4))
		}
	}
	chunk := func(kind string, data []byte) []byte {
		out := make([]byte, 12+len(data))
		binary.BigEndian.PutUint32(out[:4], uint32(len(data)))
		copy(out[4:], kind)
		copy(out[8:], data)
		crc := crc32.ChecksumIEEE(out[4 : 8+len(data)])
		binary.BigEndian.PutUint32(out[8+len(data):], crc)
		return out
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8], ihdr[9], ihdr[10], ihdr[11], ihdr[12] = 8, 2, 0, 0, 0
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	_, _ = writer.Write(raw)
	_ = writer.Close()
	result := []byte("\x89PNG\r\n\x1a\n")
	result = append(result, chunk("IHDR", ihdr)...)
	result = append(result, chunk("IDAT", compressed.Bytes())...)
	return append(result, chunk("IEND", nil)...)
}

func web019SHA(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func web019Digest(value []byte) string { return web019SHA(string(value)) }

func web019DifferentPayloadFields(first, second []byte) []string {
	var firstObject, secondObject map[string]json.RawMessage
	if json.Unmarshal(first, &firstObject) != nil || json.Unmarshal(second, &secondObject) != nil {
		return []string{"<invalid-json>"}
	}
	different := make([]string, 0)
	for key, value := range firstObject {
		if string(value) != string(secondObject[key]) {
			different = append(different, key)
		}
		delete(secondObject, key)
	}
	for key := range secondObject {
		different = append(different, key)
	}
	return different
}

func web019PreflightMediaInputs(t *testing.T, ctx, writeCtx context.Context, service *websiteapp.Service, store contracts.RecordDataStore,
	files core.FilesCapability, session core.Session, snapshotID, featureID, version, fieldPath, sourceID, processorVersion, idempotencyKey string) {
	t.Helper()
	snapshot, err := service.GetSnapshot(writeCtx, snapshotID)
	if err != nil || snapshot.State != "ready" || snapshot.Payload == nil {
		t.Fatalf("preflight seeded snapshot = %+v, %v", snapshot, err)
	}
	var config struct {
		FormatVersion int `json:"format_version"`
		Page          struct {
			ID         string `json:"id"`
			Placements []struct {
				ID    string `json:"id"`
				Build *struct {
					FeatureKey string `json:"featureKey"`
					Version    string `json:"version"`
				} `json:"build"`
			} `json:"placements"`
		} `json:"page"`
	}
	if err := json.Unmarshal(snapshot.Payload.Config, &config); err != nil || config.FormatVersion != 3 ||
		len(config.Page.Placements) != 1 || config.Page.Placements[0].Build == nil ||
		config.Page.Placements[0].Build.FeatureKey != featureID || config.Page.Placements[0].Build.Version != version {
		t.Fatalf("preflight snapshot config: config=%s err=%v", snapshot.Payload.Config, err)
	}
	record, err := store.Get(ctx, websiterepo.FeatureVersionKey(featureID, version))
	if err != nil {
		t.Fatalf("preflight pinned feature record: %v", err)
	}
	var catalog struct {
		FeatureID string            `json:"feature_id"`
		Version   string            `json:"version"`
		Manifest  []byte            `json:"manifest"`
		Files     map[string]string `json:"files"`
		State     string            `json:"state"`
	}
	if err := json.Unmarshal(record.Payload, &catalog); err != nil || catalog.FeatureID != featureID ||
		catalog.Version != version || catalog.State != "ready" || len(catalog.Manifest) == 0 {
		t.Fatalf("preflight pinned feature payload: %s err=%v", record.Payload, err)
	}
	fileNames := make(map[string]struct{}, len(catalog.Files))
	for name := range catalog.Files {
		fileNames[name] = struct{}{}
	}
	profile, err := featureruntime.ResolveMediaProfile(catalog.Manifest, fileNames, "dataInputs", fieldPath)
	if err != nil {
		t.Fatalf("preflight pinned media profile: %v", err)
	}
	if _, err := mediaprofile.Digest(profile, processorVersion); err != nil {
		t.Fatalf("preflight canonical digest: %v", err)
	}
	probe, err := files.StatFile(ctx, session, sourceID)
	if err != nil || probe.ID != sourceID {
		t.Fatalf("preflight source file = %+v, %v", probe, err)
	}
	shaPattern := regexp.MustCompile(`^[a-f0-9]{64}$`)
	idPattern := regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	keyPattern := regexp.MustCompile(`^[A-Za-z0-9._:-]{16,128}$`)
	if len(probe.SHA256) != 64 || !shaPattern.MatchString(probe.SHA256) || probe.Size <= 0 {
		t.Fatalf("preflight source metadata = %+v", probe)
	}
	if !idPattern.MatchString(snapshotID) || !idPattern.MatchString(sourceID) || !keyPattern.MatchString(idempotencyKey) {
		t.Fatalf("preflight identifier patterns failed: snapshot=%s source=%s key=%q len=%d", snapshotID, sourceID, idempotencyKey, len(idempotencyKey))
	}
	if _, valid := featureruntime.DataInputPathSegments(fieldPath); !valid {
		t.Fatalf("preflight data-input field path invalid: %q", fieldPath)
	}
}

func web019JobWorkflowID(ctx context.Context, store contracts.RecordDataStore, jobID string) (uuid.UUID, error) {
	record, err := store.Get(ctx, websiterepo.MediaJobKey(jobID))
	if err != nil {
		return uuid.Nil, err
	}
	var payload struct {
		WorkflowID string `json:"workflow_id"`
	}
	if err := json.Unmarshal(record.Payload, &payload); err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(payload.WorkflowID)
}

func web019WebsiteSandboxState(state media.SandboxState) websiteapi.MediaSandboxState {
	return websiteapi.MediaSandboxState{
		Backend: state.Backend, Image: state.Image, SeccompMode: state.SeccompMode,
		CapEff: state.CapEff, NoNewPrivs: state.NoNewPrivs, CPUQuota: state.CPUQuota,
		MemoryLimitBytes: state.MemoryLimitBytes, PIDsLimit: state.PIDsLimit,
		ReadOnlyRootFS: state.ReadOnlyRootFS, NetworkDenied: state.NetworkDenied,
		PrivateStaging0700: state.PrivateStaging0700, VerifiedAt: state.VerifiedAt,
	}
}

func web019JSON(value any) []byte {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return encoded
}
