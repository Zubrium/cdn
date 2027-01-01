//go:build website_acceptance

package main

import (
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
	"os/exec"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	routerengine "github.com/Zubrium/cdn/engines/router"
	routesapp "github.com/Zubrium/cdn/engines/router/features/routes/application"
	routermodel "github.com/Zubrium/cdn/engines/router/features/routes/model"
	routesrepo "github.com/Zubrium/cdn/engines/router/features/routes/repository"
	routerapi "github.com/Zubrium/cdn/engines/router/presentation"
	websiteengine "github.com/Zubrium/cdn/engines/website"
	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/composition"
	"github.com/Zubrium/cdn/pkg/contracts"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	routerpresent "github.com/Zubrium/cdn/presentation/router"
	"github.com/Zubrium/cdn/workers/prerender"
	core "github.com/Zubrium/core/v3/presentation"
	"github.com/google/uuid"
)

const (
	web020ImageDigest    = "zenika/alpine-chrome@sha256:1727e672844c93a15b5f32991febcf67d2d4f23ac4dbc2dec2f310c582aa36a2"
	web020FeatureID      = "web020page"
	web020FeatureVersion = "1.0.0"
	web020Locale         = "en-US"
	web020RouteID        = "11111111-1111-4111-8111-111111111111"
)

type web020RouteProjection struct{}

func (web020RouteProjection) ResolveBuildRouteProjection(_ context.Context, routeID string) (websiteapp.BuildRouteProjection, error) {
	if routeID != web020RouteID {
		return websiteapp.BuildRouteProjection{}, websiteapi.ErrNotFound
	}
	return websiteapp.BuildRouteProjection{ID: routeID, Path: "/catalog/item", Revision: 4, State: "active"}, nil
}

// TestWebsitePrerenderAcceptance uses the real v4 runner, immutable Core
// inputs and durable Coordinator. It injects lost and stale acknowledgements
// at the Website workflow boundary.
func TestWebsitePrerenderAcceptance(t *testing.T) {
	t.Run("WEB-020", func(t *testing.T) {
		image := os.Getenv("WEBSITE_QA_PRERENDER_IMAGE")
		if image == "" {
			t.Fatal("set WEBSITE_QA_PRERENDER_IMAGE to a locally built digest-pinned image")
		}
		dockerBinary := os.Getenv("WEBSITE_TEST_DOCKER_BINARY")
		if dockerBinary == "" {
			t.Fatal("set WEBSITE_TEST_DOCKER_BINARY to the run-scoped Docker wrapper")
		}
		imageHash, pinned := pinnedDockerImageDigest(image)
		if !pinned {
			t.Fatal("prerender image must be pinned")
		}
		env := websitePersistenceEnvironment(t)
		websiteProxyPrivateS3Checks(t, &env)
		scenarioID := env.runID + "-" + uuid.NewString()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()

		bootstrap := websiteRunBootstrapSecret(env.runID)
		config := websiteRuntimeConfig(env, bootstrap)
		config.AccessGroups["features"] = core.AccessLevelWrite
		config.AccessGroups["router_routes"] = core.AccessLevelWrite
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
		if err := runtime.Registry().Register(routerengine.RecordDescriptor().OwnerID); err != nil {
			t.Fatalf("register Router module: %v", err)
		}
		if err := runtime.Registry().Register(prerender.DataModuleID); err != nil {
			t.Fatalf("register prerender worker module: %v", err)
		}
		websiteData, err := websiteAcceptanceRecordStore(t, runtime, websiteengine.RecordDescriptor())
		if err != nil {
			t.Fatalf("register Website module data: %v", err)
		}
		routerData, err := websiteAcceptanceRecordStore(t, runtime, routerengine.RecordDescriptor())
		if err != nil {
			t.Fatalf("register Router module data: %v", err)
		}
		owned := &websiteOwnedKeys{store: websiteData}
		t.Cleanup(func() { owned.deleteAll(t) })

		identity := runtime.Identity()
		serviceSession, _, err := identity.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate service identity: %v", err)
		}
		files := runtime.Files()
		ports, err := composition.NewWebsiteCorePorts(runtime, credential, []string{"features"})
		if err != nil {
			t.Fatalf("build Website module DataBus ports: %v", err)
		}

		base, err := websiteapp.NewService(websiteapp.Config{
			AccessGroup: "features", CoordinatorAccessGroup: "features",
		}, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("construct bootstrap Website service: %v", err)
		}
		baseCtx, err := base.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate bootstrap Website service: %v", err)
		}
		if _, err := base.GetContentModel(baseCtx); err != nil {
			if _, err := base.SaveContentModel(baseCtx, websiteapi.SaveContentModelRequest{
				ExpectedRevision: 0, DataModel: json.RawMessage(`{"formatVersion":1,"entities":[]}`),
			}); err != nil {
				t.Fatalf("seed scoped content model: %v", err)
			}
		}

		featureManifest := web020JSON(map[string]any{
			"formatVersion": 1, "kind": "placement", "dependencies": []any{}, "key": web020FeatureID, "name": "WEB-020 Page",
			"version": web020FeatureVersion, "engineApi": "website-runtime-api/v2", "slots": []string{"main"},
			"arguments": map[string]any{}, "dataInputs": []any{},
			"runtime": map[string]any{"abi": featureruntime.ABI, "entry": "assets/app.js", "styles": []string{}},
		})
		featureEntry := []byte(`
export function render(root, context) {
  const heading = document.createElement('h1');
  heading.textContent = 'Verified feature: ' + context.route.path;
  root.append(heading);
}
export function hydrate(root) { root.dataset.hydrated = 'true'; }
export function update() {}
export function dispose() {}
`)
		entryID, err := files.CreateFileVerified(ctx, core.FileCritical, serviceSession, uuid.NewString(),
			[]string{"features"}, map[string]string{}, "text/javascript", int64(len(featureEntry)),
			prerendercontract.HexDigest(featureEntry), bytes.NewReader(featureEntry))
		if err != nil {
			t.Fatal(err)
		}
		web020TrackFile(t, files, serviceSession, entryID)
		featureKey := websiterepo.FeatureVersionKey(web020FeatureID, web020FeatureVersion)
		owned.add(featureKey)
		featurePayload := web020JSON(map[string]any{
			"record_type": "feature_version", "feature_id": web020FeatureID,
			"version": web020FeatureVersion, "manifest": featureManifest,
			"files":       map[string]string{"assets/app.js": entryID},
			"file_set_id": uuid.NewString(),
			"digest":      prerendercontract.HexDigest(featureManifest), "artifact_size": len(featureManifest),
			"state": "ready", "created_at": time.Now().UTC(),
		})
		if _, err := websiteData.Put(ctx, featureKey, contracts.RecordValue{
			Payload: featurePayload, PayloadVersion: 1,
			IndexData: web020JSON(map[string]any{"record_type": "feature_version", "feature_id": web020FeatureID,
				"version": web020FeatureVersion, "state": "ready"}),
		}, 0); err != nil {
			t.Fatalf("seed pinned feature version: %v", err)
		}

		pageID, snapshotID := uuid.NewString(), uuid.NewString()
		pageConfig := web020JSON(map[string]any{
			"format_version": 1,
			"pages": []map[string]any{map[string]any{
				"id": pageID, "name": "WEB-020",
				"placements": []any{map[string]any{
					"id": "main-placement", "slot": "main",
					"build":     map[string]any{"featureKey": web020FeatureID, "version": web020FeatureVersion},
					"arguments": map[string]any{}, "dataBindings": []any{},
				}},
			}},
		})
		snapshotKey := websiteSnapshotKey(pageID, snapshotID)
		pageKey := websiterepo.PageKey(pageID)
		registryKey := websiteSnapshotRegistryKey(pageID)
		owned.add(snapshotKey, pageKey, registryKey)
		createdAt := time.Now().UTC()
		snapshotPayload := web020JSON(map[string]any{
			"id": snapshotID, "page_id": pageID, "name": "WEB-020", "sequence": 1,
			"revision": 1, "content_revision": 2, "digest": prerendercontract.HexDigest(pageConfig),
			"feature_pins": map[string]string{web020FeatureID: web020FeatureVersion}, "state": "ready",
			"created_at": createdAt,
			"payload": map[string]any{
				"config": json.RawMessage(pageConfig), "metadata": json.RawMessage(`{"formatVersion":1,"siteName":"WEB-020"}`),
			},
		})
		seedWebsiteRecord(t, ctx, websiteData, snapshotKey, snapshotPayload, map[string]any{
			"record_type": "snapshot", "snapshot_id": snapshotID, "page_id": pageID,
			"state": "ready", "parent_id": "",
		})
		seedWebsiteRecord(t, ctx, websiteData, pageKey, web020JSON(map[string]any{"page": map[string]any{
			"id": pageID, "name": "WEB-020", "revision": 1, "lifecycle_state": "active",
			"latest_snapshot_id": snapshotID, "latest_snapshot_state": "ready", "created_at": createdAt,
		}}), map[string]any{"record_type": "page", "page_id": pageID, "snapshot_id": snapshotID,
			"state": "ready", "revision": int64(1), "lifecycle_state": "active"})
		seedWebsiteRecord(t, ctx, websiteData, registryKey, web020JSON(map[string]any{"last_sequence": int64(1)}),
			map[string]any{"record_type": "page_tree_registry", "revision": int64(1)})
		snapshot, err := base.GetSnapshot(baseCtx, snapshotID)
		if err != nil || snapshot.State != "ready" || snapshot.Revision < 1 {
			t.Fatalf("read seeded snapshot: %+v, %v", snapshot, err)
		}

		// The full digest must change when any trusted locale-bound input
		// changes. These values are assembled only from Core-backed records and
		// composition-owned resolvers, never from the build request.
		catalog := &web020LocaleCatalog{revision: atomic.Int64{}}
		catalog.revision.Store(7)
		projection := &web020ContentProjection{
			publicationRevision: atomic.Int64{}, selectionDigest: atomic.Value{},
		}
		projection.publicationRevision.Store(4)
		selectionDigest, err := contracts.ContentSelectionDigest([]contracts.PublishedContentSelection{})
		if err != nil {
			t.Fatal(err)
		}
		projection.selectionDigest.Store(selectionDigest)
		resolver, err := websiteapp.NewModuleBuildInputResolver(websiteData, projection, web020RouteProjection{}, imageHash)
		if err != nil {
			t.Fatalf("construct trusted build input resolver: %v", err)
		}
		input, err := resolver.ResolveBuildInput(ctx, snapshot, web020RouteID, web020Locale, 7)
		if err != nil {
			t.Fatalf("resolve trusted build input: %v", err)
		}
		digest, err := prerendercontract.InputDigest(input)
		if err != nil {
			t.Fatalf("compute trusted input digest: %v", err)
		}
		if _, err := resolver.ResolveBuildInput(ctx, snapshot, web020RouteID, "fr-FR", 7); err != nil {
			t.Fatalf("resolve alternate locale input: %v", err)
		}
		alternateLocale, err := resolver.ResolveBuildInput(ctx, snapshot, web020RouteID, "fr-FR", 7)
		if err != nil {
			t.Fatal(err)
		}
		alternateCatalog, err := resolver.ResolveBuildInput(ctx, snapshot, web020RouteID, web020Locale, 8)
		if err != nil {
			t.Fatal(err)
		}
		projection.publicationRevision.Store(9)
		alternateContent, err := resolver.ResolveBuildInput(ctx, snapshot, web020RouteID, web020Locale, 7)
		if err != nil {
			t.Fatal(err)
		}
		projection.publicationRevision.Store(4)
		projection.selectionDigest.Store(strings.Repeat("b", 64))
		alternateSelection, err := resolver.ResolveBuildInput(ctx, snapshot, web020RouteID, web020Locale, 7)
		if err != nil {
			t.Fatal(err)
		}
		projection.selectionDigest.Store(selectionDigest)
		for name, variant := range map[string]prerendercontract.TrustedInput{
			"locale": alternateLocale, "locale catalog revision": alternateCatalog,
			"content publication revision": alternateContent, "locale selection digest": alternateSelection,
		} {
			variantDigest, err := prerendercontract.InputDigest(variant)
			if err != nil || variantDigest == digest {
				t.Fatalf("trusted digest did not bind %s: variant=%s base=%s err=%v", name, variantDigest, digest, err)
			}
		}
		for name, mutate := range map[string]func(*prerendercontract.TrustedInput){
			"snapshot revision":     func(v *prerendercontract.TrustedInput) { v.SnapshotRevision++ },
			"snapshot digest":       func(v *prerendercontract.TrustedInput) { v.SnapshotDigest = strings.Repeat("c", 64) },
			"system model revision": func(v *prerendercontract.TrustedInput) { v.SystemModelRevision++ },
			"system model digest":   func(v *prerendercontract.TrustedInput) { v.SystemModelDigest = strings.Repeat("d", 64) },
			"feature package":       func(v *prerendercontract.TrustedInput) { v.FeaturePackageDigest = strings.Repeat("e", 64) },
			"dependency lock":       func(v *prerendercontract.TrustedInput) { v.DependencyLockDigest = strings.Repeat("f", 64) },
		} {
			variant := input
			mutate(&variant)
			variantDigest, err := prerendercontract.InputDigest(variant)
			if err != nil || variantDigest == digest {
				t.Fatalf("trusted digest did not bind %s: variant=%s base=%s err=%v", name, variantDigest, digest, err)
			}
		}
		for name, mutate := range map[string]func(*prerendercontract.TrustedInput){
			"runtime ABI": func(v *prerendercontract.TrustedInput) { v.RuntimeABI = "other" },
			"runtime API": func(v *prerendercontract.TrustedInput) { v.RuntimeAPIVersion = "other" },
		} {
			variant := input
			mutate(&variant)
			if _, err := prerendercontract.InputDigest(variant); !errors.Is(err, prerendercontract.ErrInvalidInput) {
				t.Fatalf("untrusted %s was accepted: %v", name, err)
			}
		}

		// The fail-closed path must remain unavailable when a trusted resolver,
		// workflow, or artifact reader was not supplied by composition.
		unavailable, err := websiteapp.NewService(websiteapp.Config{
			AccessGroup: "features", CoordinatorAccessGroup: "features",
		}, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("construct fail-closed Website service: %v", err)
		}
		unavailableCtx, err := unavailable.Authenticate(ctx, credential)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := unavailable.BuildSnapshot(unavailableCtx, websiteapi.BuildSnapshotRequest{
			SnapshotID: snapshotID, ExpectedSnapshotRevision: snapshot.Revision, RouteID: web020RouteID,
			Locale: web020Locale, IdempotencyKey: scenarioID + "-closed",
		}); !errors.Is(err, websiteapi.ErrUnavailable) {
			t.Fatalf("build without trusted capabilities = %v, want ErrUnavailable", err)
		}

		staging := t.TempDir()
		if err := os.Chmod(staging, 0o700); err != nil {
			t.Fatalf("secure run-owned prerender staging: %v", err)
		}
		sandboxConfig := prerender.DockerSandboxConfig{
			Image: image, Platform: "linux/" + goruntime.GOARCH, Executor: websiteTestExecutor(t),
			StagingRoot: staging, CPUs: "1", MemoryLimitBytes: 512 << 20, PIDsLimit: 128,
			MaxDocumentBytes: 1 << 20, Timeout: 90 * time.Second,
		}
		workerLimits := prerender.Limits{
			MaxPlanBytes: 1 << 20, MaxArtifacts: 16, MaxArtifactBytes: 2 << 20, MaxTotalBytes: 4 << 20,
		}
		filePorts := web020CoreArtifactWriter{files: files, session: serviceSession}
		worker, err := prerender.NewDockerWorker(ctx, prerender.Config{
			Sandbox: sandboxConfig, Limits: workerLimits,
			Files: filePorts, Inputs: filePorts,
		})
		if err != nil {
			t.Fatalf("construct verified prerender worker: %v", err)
		}
		if !worker.Isolated() {
			t.Fatal("prerender worker is not kernel-isolated")
		}
		state := worker.SandboxState()
		if state.Backend != "docker-linux" || state.Image != image || state.SeccompMode < 2 ||
			!strings.EqualFold(state.CapEff, "0000000000000000") || !state.NoNewPrivs ||
			!state.ReadOnlyRootFS || !state.NetworkDenied || state.CPUQuota == "" ||
			state.MemoryLimitBytes != sandboxConfig.MemoryLimitBytes || state.PIDsLimit != sandboxConfig.PIDsLimit || state.BrowserVersion == "" {
			t.Fatalf("in-container isolation proof incomplete: %+v", state)
		}
		t.Logf("WEB-020 in-container proof: seccomp=%d cap_eff=%s no_new_privs=%t cpu=%s memory=%d pids=%d rootfs=ro network=denied browser=%q",
			state.SeccompMode, state.CapEff, state.NoNewPrivs, state.CPUQuota, state.MemoryLimitBytes,
			state.PIDsLimit, state.BrowserVersion)

		planResolver, err := websiteapp.NewModuleBuildPlanResolver(websiteData, projection, ports.Files, "")
		if err != nil {
			t.Fatal(err)
		}
		resolvedPlan, err := planResolver.ResolveBuildPlan(baseCtx, snapshot, input)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := prerendercontract.MarshalPlan(resolvedPlan)
		if err != nil {
			t.Fatalf("marshal contract plan: %v", err)
		}
		web020AssertPlanRejections(t, plan, digest, workerLimits)

		cancelledCtx, cancelWork := context.WithCancel(ctx)
		cancelWork()
		if _, err := worker.Render(cancelledCtx, web020PlanRequest("cancel-task", "cancel-key", plan, digest)); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled render = %v, want context.Canceled", err)
		}
		acceptanceOwner := t
		var directResult prerender.Result
		if !t.Run("WORKER-PRERENDER-001", func(t *testing.T) {
			if !worker.Isolated() {
				t.Fatal("worker is not running with the verified sandbox")
			}
			result, err := worker.Render(ctx, web020PlanRequest("worker-prerender-001", scenarioID+"-worker-prerender-001", plan, digest))
			if err != nil {
				t.Fatalf("render pinned v5 feature under explicit CPU/memory/PID/time bounds: %v", err)
			}
			manifestBytes := web020ReadCoreFile(t, ctx, files, serviceSession, result.Manifest.FileID, 1<<20)
			manifest, err := prerendercontract.VerifyManifest(manifestBytes, digest)
			if err != nil || manifest.Render.SeccompMode < 2 || !manifest.Render.NoNewPrivs ||
				!manifest.Render.ReadOnlyRootFS || !manifest.Render.NetworkDenied ||
				manifest.Render.MemoryLimitBytes != sandboxConfig.MemoryLimitBytes || manifest.Render.PIDsLimit != sandboxConfig.PIDsLimit {
				t.Fatalf("bounded render proof = %+v, %v", manifest.Render, err)
			}
			var document []byte
			for _, artifact := range manifest.Artifacts {
				web020TrackFile(acceptanceOwner, files, serviceSession, artifact.FileID)
				if artifact.Path == "index.html" {
					document = web020ReadCoreFile(t, ctx, files, serviceSession, artifact.FileID, 1<<20)
				}
			}
			if !bytes.Contains(document, []byte("<h1>Verified feature: /catalog/item</h1>")) ||
				!bytes.Contains(document, []byte(`data-lifecycle="hydrate"`)) {
				t.Fatalf("render result is not hydratable feature markup: %s", document)
			}
			web020TrackFile(acceptanceOwner, files, serviceSession, result.Manifest.FileID)
			directResult = result
		}) {
			t.FailNow()
		}
		workflowHandler, err := websiteworkflow.NewHandler(websiteworkflow.Config{MaxAttempts: 3})
		if err != nil {
			t.Fatalf("construct Website build workflow handler: %v", err)
		}
		workflowKey := contracts.Key{ID: websiteworkflow.OperationID, Version: websiteworkflow.ContractVersion}
		prerenderKey := contracts.Key{ID: prerender.OperationID, Version: prerendercontract.WorkerContractVersion}
		bindings := map[contracts.Key]composition.TaskOperationBinding{
			workflowKey:  {TaskClass: websiteworkflow.ComponentID, Handler: workflowHandler.WorkerHandler},
			prerenderKey: {TaskClass: prerender.DataModuleID, Handler: worker.WorkerHandler},
		}
		dispatcher := websiteAcceptanceExecutor(t, bindings)
		fingerprint := sha256.Sum256([]byte("web020-" + scenarioID))
		if err := runtime.Coordinator().Start(ctx, core.CoordinatorRuntimeConfig{
			Fingerprint: hex.EncodeToString(fingerprint[:]), InstanceLease: 30 * time.Second,
			HeartbeatInterval: 5 * time.Second,
			RetryBase:         50 * time.Millisecond, RetryMaximum: 250 * time.Millisecond,
			MaxAttempts: 3, MaxWorkflowTasks: 32, MaxChildrenPerTask: 8,
			WorkflowRetention: 24 * time.Hour, ShutdownTimeout: 15 * time.Second,
			TaskClasses: []string{websiteworkflow.ComponentID, prerender.DataModuleID}, Admissions: core.UniformAdmission([]string{websiteworkflow.ComponentID, prerender.DataModuleID}, core.AdmissionPolicy{Mode: core.AllowQueued, Freshness: core.FreshnessPolicy{Mode: core.KeepUntilComplete}, MaxPending: 1024}),
			Pools: websiteAcceptancePools(t, dispatcher, bindings,
				composition.TaskPoolSpec{ClassID: websiteworkflow.ComponentID, Concurrency: 2, LeaseDuration: 20 * time.Second, TaskTimeout: 90 * time.Second, PollInterval: 25 * time.Millisecond},
				composition.TaskPoolSpec{ClassID: prerender.DataModuleID, Concurrency: 2, LeaseDuration: 20 * time.Second, TaskTimeout: 90 * time.Second, PollInterval: 25 * time.Millisecond}),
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
		workflowControl, err := runtime.Coordinator().WorkflowControl()
		if err != nil {
			t.Fatalf("issue workflow task-graph capability: %v", err)
		}
		tracking := &web020WorkflowClient{
			client:     composition.NewWebsiteWorkflowClient(runtime, websiteworkflow.ComponentID, credential, []string{"features"}),
			coreClient: workflowClient, control: workflowControl, maxPages: 4,
			started: map[uuid.UUID]web020StartedWorkflow{},
		}

		serviceConfig := websiteapp.Config{
			AccessGroup: "features", CoordinatorAccessGroup: "features",
			BuildWorkflow: tracking, LocaleCatalog: catalog, BuildInputResolver: resolver, BuildPlanResolver: planResolver,
			BuildFiles: ports.Files, BuildOperationID: websiteworkflow.OperationID,
			BuildContractVersion: websiteworkflow.ContractVersion, PrerenderImageDigest: image,
		}
		service, err := websiteapp.NewService(serviceConfig, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("construct configured Website service: %v", err)
		}
		writeCtx, err := service.Authenticate(ctx, credential)
		if err != nil {
			t.Fatalf("authenticate configured Website service: %v", err)
		}
		buildRequest := websiteapi.BuildSnapshotRequest{
			SnapshotID: snapshotID, ExpectedSnapshotRevision: snapshot.Revision, RouteID: web020RouteID,
			Locale: web020Locale, IdempotencyKey: scenarioID + "-build",
		}
		tracking.loseNextReply = true
		job, err := service.BuildSnapshot(writeCtx, buildRequest)
		if !errors.Is(err, websiteapi.ErrUnavailable) || job.ID == "" || job.State != "queued" {
			t.Fatalf("lost Coordinator acknowledgement = %+v, %v", job, err)
		}
		firstBuildID := job.ID
		job, err = service.BuildSnapshot(writeCtx, buildRequest)
		if err != nil || job.ID == "" || job.InputDigest != digest {
			t.Fatalf("BuildSnapshot = %+v, %v; want input digest %s", job, err, digest)
		}
		if job.ID != firstBuildID || len(tracking.startOrder) != 1 {
			t.Fatalf("retry created another build or workflow: %+v starts=%d", job, len(tracking.startOrder))
		}
		owned.add(websiterepo.BuildKey(job.ID))
		ready := web020AwaitBuild(t, writeCtx, service, job.ID)
		if ready.State != "ready" || ready.ArtifactManifestFileID == "" || ready.ErrorCode != "" {
			if started, found := tracking.startedFor(job.ID); found {
				detail, detailErr := workflowControl.Get(ctx, started.receipt.WorkflowID, core.WorkflowDetailFilter{Limit: 100})
				if detailErr == nil {
					for _, task := range detail.TaskPage.Items {
						t.Logf("WEB-020 Coordinator task id=%s state=%s error=%s operation=%+v", task.ID, task.State, task.ErrorCode, task.Operation)
						if task.State == "failed" {
							result, resultErr := tracking.GetTaskResult(ctx, started.receipt.WorkflowID, task.ID)
							if resultErr == nil {
								t.Logf("WEB-020 failed task result state=%s error=%s", result.State, result.ErrorCode)
							}
						}
					}
				}
			}
			t.Fatalf("build did not become ready: %+v", ready)
		}
		if ready.LocaleCatalogRevision != 7 || ready.Locale != web020Locale || ready.InputDigest != digest {
			t.Fatalf("ready build identity = %+v", ready)
		}

		manifestBytes := web020ReadCoreFile(t, ctx, files, serviceSession, ready.ArtifactManifestFileID, 1<<20)
		manifest, err := prerendercontract.VerifyManifest(manifestBytes, digest)
		if err != nil {
			t.Fatalf("verify Core-stored manifest: %v", err)
		}
		if manifest.Locale != web020Locale || manifest.Render.Locale != web020Locale ||
			manifest.Render.Image != image || manifest.Render.SeccompMode < 2 ||
			!strings.EqualFold(manifest.Render.CapEff, "0000000000000000") || !manifest.Render.NoNewPrivs ||
			!manifest.Render.ReadOnlyRootFS || !manifest.Render.NetworkDenied || manifest.Render.CPUQuota == "" ||
			manifest.Render.MemoryLimitBytes != sandboxConfig.MemoryLimitBytes || manifest.Render.PIDsLimit != sandboxConfig.PIDsLimit ||
			manifest.Render.BrowserVersion == "" || manifest.Render.DOMMarker == "" {
			t.Fatalf("artifact render proof is incomplete: %+v", manifest.Render)
		}
		var documentArtifact prerendercontract.Artifact
		for _, artifact := range manifest.Artifacts {
			web020TrackFile(t, files, serviceSession, artifact.FileID)
			if artifact.Path == "index.html" {
				documentArtifact = artifact
			}
		}
		if len(manifest.Artifacts) != 4 || documentArtifact.MediaType != prerendercontract.HTMLMediaType {
			t.Fatalf("artifact set lacks the document or lifecycle resources: %+v", manifest.Artifacts)
		}
		documentID := documentArtifact.FileID
		owned.add(websiterepo.BuildIdempotencyKey(strings.Join([]string{snapshot.ID, web020RouteID, web020Locale, digest, buildRequest.IdempotencyKey}, "\x00")))
		owned.add(websiterepo.BuildIdempotencyKey("caller/" + buildRequest.IdempotencyKey))
		web020TrackFile(t, files, serviceSession, ready.ArtifactManifestFileID)
		document := web020ReadCoreFile(t, ctx, files, serviceSession, documentID, 1<<20)
		if !bytes.Contains(document, []byte("<h1>Verified feature: /catalog/item</h1>")) ||
			!bytes.Contains(document, []byte(`data-lifecycle="hydrate"`)) {
			t.Fatalf("artifact is not a real Chromium-rendered locale document: %s", document)
		}
		storedManifest, err := files.StatFile(ctx, serviceSession, ready.ArtifactManifestFileID)
		if err != nil || storedManifest.SHA256 != prerendercontract.HexDigest(manifestBytes) ||
			storedManifest.ContentType != prerendercontract.ArtifactMediaType ||
			len(storedManifest.Groups) != 1 || storedManifest.Groups[0] != "features" {
			t.Fatalf("manifest is not an immutable Core-owned artifact: %+v, %v", storedManifest, err)
		}
		storedDocument, err := files.StatFile(ctx, serviceSession, documentID)
		if err != nil || storedDocument.SHA256 != documentArtifact.SHA256 || storedDocument.Size != documentArtifact.Size {
			t.Fatalf("document checksum does not match manifest: %+v, %v", storedDocument, err)
		}

		// The child task identity is stable across retries and restart. Replaying
		// the exact Task.ID and emission key must return the same Core files.
		started, found := tracking.startedFor(ready.ID)
		if !found {
			t.Fatal("workflow start payload was not recorded")
		}
		rootTask := contracts.OperationTask{
			TaskID: started.receipt.RootTaskID.String(), WorkflowID: started.receipt.WorkflowID.String(),
			IdempotencyKey: "build/" + ready.ID, EmissionKey: "root", Payload: started.payload,
		}
		outcome, err := workflowHandler.WorkerHandler(ctx, rootTask)
		if err != nil || len(outcome.Children) != 1 ||
			outcome.Children[0].OperationID != prerender.OperationID ||
			outcome.Children[0].EmissionKey != "prerender:"+ready.ID {
			t.Fatalf("root workflow child = %+v, %v", outcome, err)
		}
		childTaskID, err := tracking.ResolveTaskID(ctx, started.receipt.WorkflowID, outcome.Children[0].EmissionKey)
		if err != nil || childTaskID == uuid.Nil {
			t.Fatalf("resolve child task by emission key: %v", err)
		}
		var childRequest prerender.Request
		if err := json.Unmarshal(outcome.Children[0].Payload, &childRequest); err != nil {
			t.Fatalf("decode child request: %v", err)
		}
		childRequest.TaskID = childTaskID.String()
		replayTask := contracts.OperationTask{
			TaskID: childTaskID.String(), WorkflowID: started.receipt.WorkflowID.String(),
			IdempotencyKey: "build/" + ready.ID, EmissionKey: outcome.Children[0].EmissionKey,
			Payload: outcome.Children[0].Payload,
		}
		replayOutcome, err := worker.WorkerHandler(ctx, replayTask)
		if err != nil {
			t.Fatalf("replay child task by stable identity: %v", err)
		}
		var replayResult prerender.Result
		if err := json.Unmarshal(replayOutcome.Result, &replayResult); err != nil ||
			replayResult.InputDigest != digest || replayResult.Manifest.FileID != ready.ArtifactManifestFileID {
			t.Fatalf("replayed artifact identity changed: %+v, %v", replayResult, err)
		}

		restarted, err := websiteapp.NewService(serviceConfig, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("restart Website service: %v", err)
		}
		restartedCtx, err := restarted.Authenticate(ctx, credential)
		if err != nil {
			t.Fatal(err)
		}
		replayed, err := restarted.BuildSnapshot(restartedCtx, buildRequest)
		if err != nil || replayed.ID != ready.ID || replayed.State != "ready" ||
			replayed.ArtifactManifestFileID != ready.ArtifactManifestFileID {
			t.Fatalf("restart replay = %+v, %v; want the same ready build", replayed, err)
		}

		// A stale child result cannot activate a different artifact, and the
		// previously ready artifact remains untouched and readable.
		staleServiceConfig := serviceConfig
		staleServiceConfig.BuildWorkflow = &web020StaleWorkflow{web020WorkflowClient: tracking, inputDigest: strings.Repeat("0", 64)}
		staleService, err := websiteapp.NewService(staleServiceConfig, websiteData, ports.Authority, ports.Sessions)
		if err != nil {
			t.Fatalf("construct stale-result Website service: %v", err)
		}
		staleCtx, err := staleService.Authenticate(ctx, credential)
		if err != nil {
			t.Fatal(err)
		}
		staleRequest := buildRequest
		staleRequest.IdempotencyKey = scenarioID + "-stale"
		staleJob, err := staleService.BuildSnapshot(staleCtx, staleRequest)
		if err != nil || staleJob.ID == "" {
			t.Fatalf("start stale-result build: %+v, %v", staleJob, err)
		}
		owned.add(websiterepo.BuildKey(staleJob.ID))
		staleReady := web020AwaitBuild(t, staleCtx, staleService, staleJob.ID)
		if staleReady.State != "failed" || staleReady.ErrorCode != "stale_input_digest" || staleReady.ArtifactManifestFileID != "" {
			t.Fatalf("stale child result was accepted: %+v", staleReady)
		}
		afterFailure, err := service.GetBuild(writeCtx, ready.ID)
		if err != nil || afterFailure.State != "ready" || afterFailure.ArtifactManifestFileID != ready.ArtifactManifestFileID {
			t.Fatalf("prior ready artifact was changed by failed build: %+v, %v", afterFailure, err)
		}
		if _, err := files.StatFile(ctx, serviceSession, ready.ArtifactManifestFileID); err != nil {
			t.Fatalf("prior manifest vanished after failed build: %v", err)
		}

		t.Run("WEB-031", func(t *testing.T) {
			web031Run(t, ctx, runtime, credential, image, websiteData, routerData, files, serviceSession,
				ports, tracking, worker, owned)
		})

		t.Run("WEB-032", func(t *testing.T) {
			t.Run("WORKER-PRERENDER-002", func(t *testing.T) {
				// Replay the durable Coordinator child through a newly constructed
				// worker instance. The child identity and Core idempotency key remain
				// unchanged across this worker restart.
				restartedWorker, err := prerender.NewDockerWorker(ctx, prerender.Config{
					Sandbox: sandboxConfig, Limits: workerLimits, Files: filePorts, Inputs: filePorts,
				})
				if err != nil {
					t.Fatalf("construct replacement prerender worker: %v", err)
				}
				restartedOutcome, err := restartedWorker.WorkerHandler(ctx, replayTask)
				if err != nil {
					t.Fatalf("replay durable child task after worker restart: %v", err)
				}
				var restartedResult prerender.Result
				if err := json.Unmarshal(restartedOutcome.Result, &restartedResult); err != nil ||
					restartedResult.InputDigest != digest || restartedResult.Manifest.FileID != ready.ArtifactManifestFileID {
					t.Fatalf("replacement worker changed durable artifact identity: %+v, %v", restartedResult, err)
				}

				t.Run("WORKER-PRERENDER-003", func(t *testing.T) {
					timedStaging := t.TempDir()
					if err := os.Chmod(timedStaging, 0o700); err != nil {
						t.Fatalf("secure WEB-032 staging directory: %v", err)
					}
					timeoutSandbox := sandboxConfig
					timeoutSandbox.StagingRoot = timedStaging
					timeoutSandbox.Timeout = 15 * time.Second
					successWorker, err := prerender.NewDockerWorker(ctx, prerender.Config{
						Sandbox: timeoutSandbox, Limits: workerLimits, Files: filePorts, Inputs: filePorts,
					})
					if err != nil {
						t.Fatalf("construct bounded success worker: %v", err)
					}
					committed, err := successWorker.Render(ctx, web020PlanRequest("worker-prerender-003-success",
						scenarioID+"-worker-prerender-003-success", plan, digest))
					if err != nil || committed.InputDigest != digest || committed.Manifest.FileID == "" {
						t.Fatalf("bounded successful render = %+v, %v", committed, err)
					}
					for _, artifact := range committed.Artifacts {
						web020TrackFile(t, files, serviceSession, artifact.FileID)
					}
					web020TrackFile(t, files, serviceSession, committed.Manifest.FileID)
					committedManifestBytes := web020ReadCoreFile(t, ctx, files, serviceSession, committed.Manifest.FileID, 1<<20)
					committedManifest, err := prerendercontract.VerifyManifest(committedManifestBytes, digest)
					if err != nil {
						t.Fatalf("verify successful immutable artifact: %v", err)
					}
					var committedDocumentID string
					for _, artifact := range committedManifest.Artifacts {
						web020TrackFile(t, files, serviceSession, artifact.FileID)
						if artifact.Path == "index.html" {
							committedDocumentID = artifact.FileID
						}
					}
					if committedDocumentID == "" {
						t.Fatal("successful immutable artifact has no document")
					}
					committedDocument := web020ReadCoreFile(t, ctx, files, serviceSession, committedDocumentID, 1<<20)
					committedDocumentStat, err := files.StatFile(ctx, serviceSession, committedDocumentID)
					if err != nil || committedDocumentStat.SHA256 != prerendercontract.HexDigest(committedDocument) {
						t.Fatalf("successful document metadata = %+v, %v", committedDocumentStat, err)
					}
					web032WaitForEmptyStaging(t, timedStaging)

					// A fully re-digested plan with a corrupted pinned checksum must fail
					// while loading Core inputs, before a sandbox or artifact write starts.
					badAssetPlan := web032BadAssetPlan(t, plan)
					countingWriter := &web032CountingArtifactWriter{inner: filePorts}
					failureWorker, err := prerender.NewDockerWorker(ctx, prerender.Config{
						Sandbox: timeoutSandbox, Limits: workerLimits, Files: countingWriter, Inputs: filePorts,
					})
					if err != nil {
						t.Fatalf("construct bounded failure worker: %v", err)
					}
					badAssetRequest := web020PlanRequest("web032-bad-asset", scenarioID+"-web032-bad-asset", badAssetPlan, digest)
					if _, err := failureWorker.Render(ctx, badAssetRequest); !errors.Is(err, prerender.ErrInputMismatch) {
						t.Fatalf("corrupt pinned asset = %v, want ErrInputMismatch", err)
					}
					if countingWriter.writes.Load() != 0 {
						t.Fatalf("corrupt input wrote %d artifact files", countingWriter.writes.Load())
					}

					// The slow feature keeps its lifecycle promise pending. Cancel only
					// after the browser container has started, then prove the process and
					// its private staging directory are removed.
					slowEntry := []byte("export function render() { return new Promise(() => {}); }\n" +
						"export function hydrate() {}\nexport function update() {}\nexport function dispose() {}\n")
					slowEntryID, err := files.CreateFileVerified(ctx, core.FileCritical, serviceSession, uuid.NewString(), []string{"features"},
						map[string]string{"scenario": "WEB-032 slow input"}, "text/javascript", int64(len(slowEntry)),
						prerendercontract.HexDigest(slowEntry), bytes.NewReader(slowEntry))
					if err != nil {
						t.Fatalf("create pinned slow feature input: %v", err)
					}
					web020TrackFile(t, files, serviceSession, slowEntryID)
					slowPlan, slowDigest := web032ReplaceFeatureEntryPlan(t, plan, slowEntryID, slowEntry)
					cancelCtx, cancelRender := context.WithCancel(ctx)
					cancelled := make(chan error, 1)
					cancelContainersBefore := web032DockerContainers(t, dockerBinary)
					go func() {
						_, renderErr := failureWorker.Render(cancelCtx,
							web020PlanRequest("web032-cancel", scenarioID+"-web032-cancel", slowPlan, slowDigest))
						cancelled <- renderErr
					}()
					web032WaitForNewContainer(t, dockerBinary, cancelContainersBefore)
					cancelRender()
					select {
					case err := <-cancelled:
						if !errors.Is(err, context.Canceled) {
							t.Fatalf("in-flight render cancellation = %v, want context.Canceled", err)
						}
					case <-time.After(15 * time.Second):
						t.Fatal("cancelled renderer did not stop")
					}
					web032WaitForEmptyStaging(t, timedStaging)
					web032AssertNoNewContainers(t, dockerBinary, cancelContainersBefore)
					if countingWriter.writes.Load() != 0 {
						t.Fatalf("cancelled render wrote %d artifact files", countingWriter.writes.Load())
					}

					// This second render reaches its caller deadline before the longer
					// feature lifecycle timeout. The container must stop without partial
					// immutable artifacts or staging files.
					timeoutCtx, cancelTimeout := context.WithTimeout(ctx, 6*time.Second)
					defer cancelTimeout()
					timedOut := make(chan error, 1)
					timeoutContainersBefore := web032DockerContainers(t, dockerBinary)
					go func() {
						_, renderErr := failureWorker.Render(timeoutCtx,
							web020PlanRequest("web032-timeout", scenarioID+"-web032-timeout", slowPlan, slowDigest))
						timedOut <- renderErr
					}()
					web032WaitForNewContainer(t, dockerBinary, timeoutContainersBefore)
					select {
					case err := <-timedOut:
						if !errors.Is(err, context.DeadlineExceeded) {
							t.Fatalf("render caller deadline = %v, want context.DeadlineExceeded", err)
						}
					case <-time.After(12 * time.Second):
						t.Fatal("renderer did not stop at the caller deadline")
					}
					web032WaitForEmptyStaging(t, timedStaging)
					web032AssertNoNewContainers(t, dockerBinary, timeoutContainersBefore)
					if countingWriter.writes.Load() != 0 {
						t.Fatalf("timed-out render wrote %d artifact files", countingWriter.writes.Load())
					}
					preservedDocument := web020ReadCoreFile(t, ctx, files, serviceSession, committedDocumentID, 1<<20)
					preservedDocumentStat, err := files.StatFile(ctx, serviceSession, committedDocumentID)
					if err != nil || !bytes.Equal(preservedDocument, committedDocument) ||
						preservedDocumentStat.SHA256 != committedDocumentStat.SHA256 ||
						preservedDocumentStat.Size != committedDocumentStat.Size {
						t.Fatalf("failed renders changed committed immutable document: %+v, %v", preservedDocumentStat, err)
					}
				})

				// Bind a real Router route to an immutable prior artifact, verify public
				// delivery, advance its locale CAS with a competing artifact, and then
				// reject the stale prerender candidate against the old CAS revision.
				routerOwned := &websiteOwnedKeys{store: routerData}
				routeRepository, err := routesrepo.NewModuleDataRepository(routerData)
				if err != nil {
					t.Fatalf("construct Router repository: %v", err)
				}
				initialManifest := web032StaticManifest(t, ctx, files, serviceSession,
					scenarioID+"-web032-prior", "<!doctype html><html><body>WEB-032 prior artifact</body></html>")
				competitorManifest := web032StaticManifest(t, ctx, files, serviceSession,
					scenarioID+"-web032-competitor", "<!doctype html><html><body>WEB-032 competing artifact</body></html>")
				candidateManifest := web032PrerenderManifest(t, ctx, files, serviceSession, directResult)
				routeTarget, err := routermodel.NewStaticArtifactTarget(web020Locale, []routermodel.LocaleArtifactTarget{{
					Locale: web020Locale, Revision: 1, ArtifactManifestFileID: initialManifest,
				}})
				if err != nil {
					t.Fatalf("construct initial static route target: %v", err)
				}
				routeModel, err := routermodel.NewRoute(web020RouteID, "/catalog/item", routermodel.MatchPrefix,
					routeTarget, time.Now().UTC())
				if err != nil {
					t.Fatalf("construct pinned test route: %v", err)
				}
				seedKey := scenarioID + "-web032-route"
				if _, err := routeRepository.Create(ctx, routeModel, seedKey, prerendercontract.HexDigest([]byte(seedKey))); err != nil {
					t.Fatalf("seed Router route for the exact build identity: %v", err)
				}
				routerOwned.add(web032RouteRecordKey(routeModel.Path))
				routerOwned.add(web032RouteIdempotencyKey(seedKey))
				t.Cleanup(func() { routerOwned.deleteAll(t) })

				targetValidator, err := routerpresent.NewCoreTargetValidator(filePorts, nil)
				if err != nil {
					t.Fatalf("construct Router target validator: %v", err)
				}
				routerAccess, err := composition.NewCoreAccess(runtime, credential, []string{"router_routes"})
				if err != nil {
					t.Fatalf("construct Router DataBus access: %v", err)
				}
				routeService, err := routesapp.New(routeRepository, routerAccess, routerAccess, targetValidator,
					routesapp.Config{AccessGroup: "router_routes", DefaultPageSize: 10, MaxPageSize: 100})
				if err != nil {
					t.Fatalf("construct Router application: %v", err)
				}
				routerAdapter, err := routerapi.NewAPIAdapter(routeService, nil)
				if err != nil {
					t.Fatalf("construct Router HTTP contract adapter: %v", err)
				}
				routerCtx, err := routerAdapter.Authenticate(ctx, credential)
				if err != nil {
					t.Fatalf("authenticate Router contract: %v", err)
				}
				routeResolver := web032RouteResolver{api: routerAdapter, authCtx: routerCtx, routeID: routeModel.ID}
				delivery, err := routerpresent.NewCoreDelivery(filePorts, routeResolver, nil)
				if err != nil {
					t.Fatalf("construct actual Router artifact delivery: %v", err)
				}
				httpHandler, err := routerpresent.NewHandler(web032RouterHTTPAPI{Contract: routerAdapter, delivery: delivery},
					routerpresent.Config{MaxJSONBytes: 1 << 20, DefaultPageSize: 10, MaxPageSize: 100})
				if err != nil {
					t.Fatalf("construct Router public HTTP handler: %v", err)
				}
				publicGet := func() *httptest.ResponseRecorder {
					recorder := httptest.NewRecorder()
					request := httptest.NewRequest(http.MethodGet, "http://public.example/catalog/item", nil)
					httpHandler.PublicHTTPHandler().ServeHTTP(recorder, request)
					return recorder
				}
				if response := publicGet(); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "WEB-032 prior artifact") {
					t.Fatalf("prior public artifact: status=%d body=%q", response.Code, response.Body.String())
				}
				priorRoute, err := routerAdapter.GetRoute(routerCtx, routeModel.ID)
				if err != nil {
					t.Fatalf("read prior route target: %v", err)
				}
				priorSlot, ok := priorRoute.Target.LocaleTarget(web020Locale)
				if !ok || priorSlot.Revision != 1 || priorSlot.ArtifactManifestFileID != initialManifest {
					t.Fatalf("prior route target changed after failed renders: %+v", priorRoute.Target)
				}
				competingKey := scenarioID + "-web032-competing-cas"
				staleKey := scenarioID + "-web032-stale-cas"
				routerOwned.add(web032RouteIdempotencyKey(competingKey))
				routerOwned.add(web032RouteIdempotencyKey(staleKey))
				competingRoute, err := routerAdapter.ReplaceLocaleTarget(routerCtx, routerapi.ReplaceLocaleTargetRequest{
					RouteID: routeModel.ID, Locale: web020Locale, ArtifactManifestFileID: competitorManifest,
					ExpectedRouteRevision: priorRoute.Revision, ExpectedRevision: priorSlot.Revision,
					IdempotencyKey: competingKey,
				})
				if err != nil {
					t.Fatalf("activate competing artifact: %v", err)
				}
				if _, err := routerAdapter.ReplaceLocaleTarget(routerCtx, routerapi.ReplaceLocaleTargetRequest{
					RouteID: routeModel.ID, Locale: web020Locale, ArtifactManifestFileID: candidateManifest,
					ExpectedRouteRevision: priorRoute.Revision, ExpectedRevision: priorSlot.Revision,
					IdempotencyKey: staleKey,
				}); !errors.Is(err, routerapi.ErrConflict) {
					t.Fatalf("stale render CAS = %v, want Router conflict", err)
				}
				finalRoute, err := routerAdapter.GetRoute(routerCtx, routeModel.ID)
				if err != nil {
					t.Fatalf("read route after stale activation: %v", err)
				}
				finalSlot, ok := finalRoute.Target.LocaleTarget(web020Locale)
				if !ok || finalSlot.Revision != 2 || finalSlot.ArtifactManifestFileID != competitorManifest ||
					competingRoute.Target.LocaleTargets[0].ArtifactManifestFileID != competitorManifest {
					t.Fatalf("stale result displaced competing artifact: route=%+v competitor=%+v", finalRoute.Target, competingRoute.Target)
				}
				if response := publicGet(); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "WEB-032 competing artifact") {
					t.Fatalf("competing public artifact after stale CAS: status=%d body=%q", response.Code, response.Body.String())
				}
			})
		})
	})
}

func pinnedDockerImageDigest(image string) (string, bool) {
	if !contracts.IsPinnedDockerImageReference(image) {
		return "", false
	}
	if _, digest, hasRepository := strings.Cut(image, "@"); hasRepository {
		return digest, true
	}
	return image, true
}

func TestPinnedDockerImageDigestSupportsImmutableLocalImageID(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, test := range []struct {
		image string
		want  string
		ok    bool
	}{
		{image: "registry.example/worker@" + digest, want: digest, ok: true},
		{image: digest, want: digest, ok: true},
		{image: "worker:latest", ok: false},
	} {
		got, ok := pinnedDockerImageDigest(test.image)
		if got != test.want || ok != test.ok {
			t.Fatalf("pinnedDockerImageDigest(%q) = %q, %t; want %q, %t", test.image, got, ok, test.want, test.ok)
		}
	}
}

type web020LocaleCatalog struct{ revision atomic.Int64 }

func (c *web020LocaleCatalog) LocaleCatalogRevision(_ context.Context, locale string) (int64, error) {
	if locale == "" {
		return 0, websiteapi.ErrUnavailable
	}
	return c.revision.Load(), nil
}

type web020ContentProjection struct {
	publicationRevision atomic.Int64
	selectionDigest     atomic.Value
}

func (p *web020ContentProjection) ResolveContentBuildProjectionPinned(ctx context.Context, snapshotID, locale string, revision int64) (websiteapp.ContentBuildProjection, error) {
	projection, err := p.ResolveContentBuildProjection(ctx, snapshotID, locale)
	if err != nil {
		return websiteapp.ContentBuildProjection{}, err
	}
	if projection.PublicationRevision != revision {
		return websiteapp.ContentBuildProjection{}, websiteapi.ErrConflict
	}
	return projection, nil
}

func (p *web020ContentProjection) ResolveContentBuildProjection(_ context.Context, pageSnapshotID, locale string) (websiteapp.ContentBuildProjection, error) {
	if pageSnapshotID == "" || locale == "" {
		return websiteapp.ContentBuildProjection{}, websiteapi.ErrUnavailable
	}
	digest, _ := p.selectionDigest.Load().(string)
	records := []contracts.PublishedContentRecord{}
	selections := []contracts.PublishedContentSelection{}
	contentDigest, err := contracts.ContentDataDigest(records, selections)
	if err != nil {
		return websiteapp.ContentBuildProjection{}, err
	}
	return websiteapp.ContentBuildProjection{PublicationRevision: p.publicationRevision.Load(), SelectionDigest: digest,
		ContentDigest: contentDigest, Records: records, Selections: selections}, nil
}

type web020CoreArtifactWriter struct {
	files   core.FilesCapability
	session core.Session
}

func (w web020CoreArtifactWriter) StatFile(ctx context.Context, id string) (contracts.File, error) {
	file, err := w.files.StatFile(ctx, w.session, id)
	return contracts.File{ID: file.ID, ContentType: file.ContentType, Size: file.Size, SHA256: file.SHA256, Revision: file.Revision}, err
}

func (w web020CoreArtifactWriter) ReadFile(ctx context.Context, id string) (io.ReadCloser, contracts.File, error) {
	body, file, err := w.files.ReadFile(ctx, w.session, id)
	return body, contracts.File{ID: file.ID, ContentType: file.ContentType, Size: file.Size, SHA256: file.SHA256, Revision: file.Revision}, err
}

func (w web020CoreArtifactWriter) WriteArtifact(ctx context.Context, requestKey, path, contentType string, size int64, checksum string, body io.Reader) (string, error) {
	key := uuid.NewSHA1(uuid.NameSpaceURL, []byte("web020/"+requestKey)).String()
	return w.files.CreateFileVerified(ctx, core.FileCritical, w.session, key, []string{"features"},
		map[string]string{"artifact_path": path, "scenario": "WEB-020"}, contentType, size, checksum, body)
}

type web020StartedWorkflow struct {
	receipt contracts.WorkflowStartReceipt
	payload json.RawMessage
}

type web020WorkflowClient struct {
	client        websiteapp.BuildWorkflowClient
	coreClient    *core.WorkflowClient
	control       *core.WorkflowControl
	maxPages      int
	started       map[uuid.UUID]web020StartedWorkflow
	startOrder    []uuid.UUID
	loseNextReply bool
}

func (c *web020WorkflowClient) Start(ctx context.Context, request contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	receipt, err := c.client.Start(ctx, request)
	if err != nil {
		return contracts.WorkflowStartReceipt{}, err
	}
	var payload struct {
		BuildID uuid.UUID `json:"build_id"`
	}
	if json.Unmarshal(request.Payload, &payload) == nil && payload.BuildID != uuid.Nil && c.started != nil {
		if _, exists := c.started[payload.BuildID]; !exists {
			c.started[payload.BuildID] = web020StartedWorkflow{receipt: receipt, payload: append(json.RawMessage(nil), request.Payload...)}
			c.startOrder = append(c.startOrder, payload.BuildID)
		}
	}
	if c.loseNextReply {
		c.loseNextReply = false
		return contracts.WorkflowStartReceipt{}, errors.New("simulated lost Coordinator acknowledgement")
	}
	return receipt, nil
}

func (c *web020WorkflowClient) Get(ctx context.Context, id uuid.UUID) (contracts.WorkflowState, error) {
	return c.client.Get(ctx, id)
}

func (c *web020WorkflowClient) GetTaskResult(ctx context.Context, workflowID, taskID uuid.UUID) (contracts.WorkflowTaskResult, error) {
	return c.client.GetTaskResult(ctx, workflowID, taskID)
}

func (c *web020WorkflowClient) ResolveTaskID(ctx context.Context, workflowID uuid.UUID, emissionKey string) (uuid.UUID, error) {
	var before *core.TaskCursor
	for page := 0; page < c.maxPages; page++ {
		detail, err := c.control.Get(ctx, workflowID, core.WorkflowDetailFilter{Limit: 100, Before: before})
		if err != nil {
			return uuid.Nil, err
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

func (c *web020WorkflowClient) startedFor(buildID string) (web020StartedWorkflow, bool) {
	parsed, err := uuid.Parse(buildID)
	if err != nil {
		return web020StartedWorkflow{}, false
	}
	started, found := c.started[parsed]
	return started, found
}

type web020StaleWorkflow struct {
	*web020WorkflowClient
	inputDigest string
}

func (c *web020StaleWorkflow) GetTaskResult(ctx context.Context, workflowID, taskID uuid.UUID) (contracts.WorkflowTaskResult, error) {
	result, err := c.web020WorkflowClient.GetTaskResult(ctx, workflowID, taskID)
	if err != nil {
		return contracts.WorkflowTaskResult{}, err
	}
	result.Result = web020JSON(map[string]any{
		"format": prerendercontract.BuildResultFormat, "input_digest": c.inputDigest,
		"manifest": map[string]any{
			"file_id": uuid.NewString(), "checksum": strings.Repeat("a", 64),
			"content_type": prerendercontract.ArtifactMediaType, "size": 32,
		},
	})
	return result, nil
}

func web020AwaitBuild(t *testing.T, ctx context.Context, service *websiteapp.Service, buildID string) websiteapi.BuildJob {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		job, err := service.GetBuild(ctx, buildID)
		if err != nil {
			t.Fatalf("poll build %s: %v", buildID, err)
		}
		if job.State == "ready" || job.State == "failed" {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("build %s did not reach a terminal state: %+v", buildID, job)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("build wait cancelled: %v", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func web020PlanRequest(taskID, idempotencyKey string, plan []byte, inputDigest string) prerender.Request {
	sum := sha256.Sum256(plan)
	return prerender.Request{
		TaskID: taskID, IdempotencyKey: idempotencyKey, Plan: plan,
		PlanDigest: hex.EncodeToString(sum[:]), InputDigest: inputDigest,
	}
}

func web020AssertPlanRejections(t *testing.T, plan []byte, inputDigest string, limits prerender.Limits) {
	t.Helper()
	if err := prerender.ValidatePlan(web020PlanRequest("task-1", "key-1", plan, inputDigest), limits); err != nil {
		t.Fatalf("valid plan rejected: %v", err)
	}
	tampered := append([]byte(nil), plan...)
	tampered[len(tampered)-1] = ' '
	tamperedRequest := web020PlanRequest("task-1", "key-1", plan, inputDigest)
	tamperedRequest.Plan = tampered
	if err := prerender.ValidatePlan(tamperedRequest, limits); !errors.Is(err, prerender.ErrPlanDigestMismatch) {
		t.Fatalf("tampered plan accepted: %v", err)
	}
	if err := prerender.ValidatePlan(web020PlanRequest("task-1", "key-1", plan, strings.Repeat("0", 64)), limits); !errors.Is(err, prerender.ErrInvalidPlan) {
		t.Fatalf("stale input digest accepted: %v", err)
	}
	duplicated := string(plan)
	duplicated = duplicated[:len(duplicated)-1] + `,"version":"render-plan/v4"}`
	if err := prerender.ValidatePlan(web020PlanRequest("task-1", "key-1", []byte(duplicated), inputDigest), limits); !errors.Is(err, prerender.ErrInvalidPlan) {
		t.Fatalf("duplicate plan key accepted: %v", err)
	}
}

func web020ReadCoreFile(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session, fileID string, limit int64) []byte {
	t.Helper()
	reader, _, err := files.ReadFile(ctx, session, fileID)
	if err != nil {
		t.Fatalf("read Core file %s: %v", fileID, err)
	}
	defer reader.Close()
	body, err := io.ReadAll(io.LimitReader(reader, limit))
	if err != nil || len(body) == 0 || int64(len(body)) >= limit {
		t.Fatalf("bounded read of Core file %s: bytes=%d err=%v", fileID, len(body), err)
	}
	return body
}

func web020TrackFile(t *testing.T, files core.FilesCapability, session core.Session, fileID string) {
	t.Helper()
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		current, err := files.StatFile(cleanupCtx, session, fileID)
		if err == nil {
			_ = files.DeleteFile(cleanupCtx, session, fileID, current.Revision)
		}
	})
}

type web032CountingArtifactWriter struct {
	inner  prerender.ArtifactWriter
	writes atomic.Int64
}

func (writer *web032CountingArtifactWriter) WriteArtifact(ctx context.Context, requestKey, path, contentType string,
	size int64, checksum string, body io.Reader) (string, error) {
	if writer == nil || writer.inner == nil {
		return "", prerender.ErrRenderUnavailable
	}
	writer.writes.Add(1)
	return writer.inner.WriteArtifact(ctx, requestKey, path, contentType, size, checksum, body)
}

type web032RouteResolver struct {
	api interface {
		GetRoute(context.Context, string) (routerapi.Route, error)
	}
	authCtx context.Context
	routeID string
}

func (resolver web032RouteResolver) ResolveRoute(_ context.Context, requestPath string) (contracts.Route, error) {
	if resolver.api == nil || resolver.authCtx == nil || resolver.routeID == "" {
		return contracts.Route{}, contracts.ErrPublicNotFound
	}
	route, err := resolver.api.GetRoute(resolver.authCtx, resolver.routeID)
	if err != nil || route.State != contracts.RouteStateActive || !contracts.PathMatches(route.Path, requestPath, route.Match) {
		return contracts.Route{}, contracts.ErrPublicNotFound
	}
	return route, nil
}

type web032RouterHTTPAPI struct {
	routerapi.Contract
	delivery contracts.DeliveryAPI
}

func (api web032RouterHTTPAPI) Deliver(ctx context.Context, request contracts.DeliveryRequest) (contracts.DeliveryResponse, error) {
	return api.delivery.Deliver(ctx, request)
}

func web032BadAssetPlan(t *testing.T, encoded []byte) []byte {
	t.Helper()
	var plan prerendercontract.Plan
	if err := json.Unmarshal(encoded, &plan); err != nil || len(plan.Features) == 0 || len(plan.Features[0].Files) == 0 {
		t.Fatalf("decode plan for bad asset scenario: features=%d err=%v", len(plan.Features), err)
	}
	plan.Features[0].Files[0].SHA256 = strings.Repeat("0", 64)
	bad, err := prerendercontract.MarshalPlan(plan)
	if err != nil {
		t.Fatalf("marshal structurally valid plan with corrupt pinned checksum: %v", err)
	}
	return bad
}

func web032ReplaceFeatureEntryPlan(t *testing.T, encoded []byte, fileID string, body []byte) ([]byte, string) {
	t.Helper()
	var plan prerendercontract.Plan
	if err := json.Unmarshal(encoded, &plan); err != nil || len(plan.Features) == 0 {
		t.Fatalf("decode plan for slow feature scenario: features=%d err=%v", len(plan.Features), err)
	}
	found := false
	featureDigests := make(map[string]string, len(plan.Features))
	lockDigests := make(map[string]string, len(plan.Features))
	for index := range plan.Features {
		feature := &plan.Features[index]
		for fileIndex := range feature.Files {
			if feature.Files[fileIndex].Path == "assets/app.js" {
				feature.Files[fileIndex].FileID = fileID
				feature.Files[fileIndex].SHA256 = prerendercontract.HexDigest(body)
				feature.Files[fileIndex].Size = int64(len(body))
				found = true
			}
		}
		fileIDs := make([]string, 0, len(feature.Files))
		filesByPath := make(map[string]string, len(feature.Files))
		for _, file := range feature.Files {
			fileIDs = append(fileIDs, file.FileID)
			filesByPath[file.Path] = file.FileID
		}
		packageDigest, err := prerendercontract.FeatureManifestDigest(feature.Manifest, fileIDs)
		if err != nil {
			t.Fatalf("digest replacement feature %q: %v", feature.Key, err)
		}
		featureDigests[feature.Key] = packageDigest
		lockPayload, err := json.Marshal(struct {
			FeatureID string            `json:"feature_id"`
			Version   string            `json:"version"`
			Digest    string            `json:"digest"`
			Files     map[string]string `json:"files"`
		}{feature.Key, feature.Version, feature.Digest, filesByPath})
		if err != nil {
			t.Fatalf("encode replacement feature lock %q: %v", feature.Key, err)
		}
		lockDigests[feature.Key] = prerendercontract.HexDigest(lockPayload)
	}
	if !found {
		t.Fatal("plan has no assets/app.js feature entry")
	}
	var err error
	plan.Input.FeaturePackageDigest, err = prerendercontract.MergeInputDigests(featureDigests)
	if err != nil {
		t.Fatalf("digest replacement feature packages: %v", err)
	}
	plan.Input.DependencyLockDigest, err = prerendercontract.MergeInputDigests(lockDigests)
	if err != nil {
		t.Fatalf("digest replacement dependency lock: %v", err)
	}
	inputDigest, err := prerendercontract.InputDigest(plan.Input)
	if err != nil {
		t.Fatalf("digest replacement trusted input: %v", err)
	}
	plan.InputDigest = inputDigest
	encoded, err = prerendercontract.MarshalPlan(plan)
	if err != nil {
		t.Fatalf("marshal re-pinned slow feature plan: %v", err)
	}
	return encoded, inputDigest
}

func web032StaticManifest(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session,
	key, document string) string {
	t.Helper()
	body := []byte(document)
	documentID, err := files.CreateFileVerified(ctx, core.FileCritical, session, uuid.NewSHA1(uuid.NameSpaceURL, []byte(key+"/document")).String(),
		[]string{"features"}, map[string]string{"artifact_path": "index.html"}, "text/html; charset=utf-8",
		int64(len(body)), prerendercontract.HexDigest(body), bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create %s document: %v", key, err)
	}
	web020TrackFile(t, files, session, documentID)
	manifest := featureruntime.ArtifactManifest{Format: "static-page-artifact/v1", Assets: map[string]featureruntime.ArtifactFile{},
		Document: featureruntime.ArtifactFile{FileID: documentID, ContentType: "text/html; charset=utf-8",
			SHA256: prerendercontract.HexDigest(body), Size: int64(len(body))}}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal %s artifact manifest: %v", key, err)
	}
	manifest.Digest, err = featureruntime.ArtifactDigest(encoded)
	if err != nil {
		t.Fatalf("digest %s artifact manifest: %v", key, err)
	}
	encoded, err = json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode %s artifact manifest: %v", key, err)
	}
	manifestID, err := files.CreateFileVerified(ctx, core.FileCritical, session, uuid.NewSHA1(uuid.NameSpaceURL, []byte(key+"/manifest")).String(),
		[]string{"features"}, map[string]string{"artifact_path": "manifest.json"}, "application/json",
		int64(len(encoded)), prerendercontract.HexDigest(encoded), bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("create %s manifest: %v", key, err)
	}
	web020TrackFile(t, files, session, manifestID)
	return manifestID
}

func web032PrerenderManifest(t *testing.T, ctx context.Context, files core.FilesCapability, session core.Session,
	result prerender.Result) string {
	t.Helper()
	encoded := web020ReadCoreFile(t, ctx, files, session, result.Manifest.FileID, 1<<20)
	source, err := prerendercontract.VerifyManifest(encoded, result.InputDigest)
	if err != nil {
		t.Fatalf("verify prerender candidate before Router CAS: %v", err)
	}
	manifest := featureruntime.ArtifactManifest{Format: "static-page-artifact/v1", Assets: map[string]featureruntime.ArtifactFile{}}
	for _, artifact := range source.Artifacts {
		entry := featureruntime.ArtifactFile{FileID: artifact.FileID, ContentType: artifact.MediaType,
			SHA256: artifact.SHA256, Size: artifact.Size}
		if artifact.Path == "index.html" {
			if manifest.Document.FileID != "" {
				t.Fatal("prerender candidate has multiple documents")
			}
			manifest.Document = entry
			continue
		}
		manifest.Assets[artifact.Path] = entry
	}
	if manifest.Document.FileID == "" {
		t.Fatal("prerender candidate has no document")
	}
	encoded, err = json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal Router candidate manifest: %v", err)
	}
	manifest.Digest, err = featureruntime.ArtifactDigest(encoded)
	if err != nil {
		t.Fatalf("digest Router candidate manifest: %v", err)
	}
	encoded, err = json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode Router candidate manifest: %v", err)
	}
	manifestID, err := files.CreateFileVerified(ctx, core.FileCritical, session, uuid.NewSHA1(uuid.NameSpaceURL,
		[]byte(result.InputDigest+"/WEB-032-router-manifest")).String(), []string{"features"},
		map[string]string{"artifact_path": "manifest.json", "scenario": "WEB-032"}, "application/json",
		int64(len(encoded)), prerendercontract.HexDigest(encoded), bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("persist Router candidate manifest: %v", err)
	}
	web020TrackFile(t, files, session, manifestID)
	return manifestID
}

func web032RouteRecordKey(path string) contracts.RecordKey {
	sum := sha256.Sum256([]byte(path))
	return contracts.RecordKey{Namespace: "router/routes", ScopeType: "global", ScopeID: "global", RecordKey: "route:" + hex.EncodeToString(sum[:])}
}

func web032RouteIdempotencyKey(value string) contracts.RecordKey {
	sum := sha256.Sum256([]byte(value))
	return contracts.RecordKey{Namespace: "router/routes", ScopeType: "global", ScopeID: "global", RecordKey: "idem:" + hex.EncodeToString(sum[:])}
}

func web032WaitForEmptyStaging(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir(path)
		if err != nil {
			t.Fatalf("read prerender staging directory after termination: %v", err)
		}
		if len(entries) == 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	entries, _ := os.ReadDir(path)
	t.Fatalf("prerender staging was not cleaned after termination: %v", entries)
}

func web032DockerContainers(t *testing.T, dockerBinary string) map[string]bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, dockerBinary, "ps", "-a", "--format", "{{.Names}}").Output()
	if err != nil {
		t.Fatalf("list Docker container names for WEB-032: %v", err)
	}
	containers := make(map[string]bool)
	for _, line := range strings.Split(string(output), "\n") {
		name := strings.TrimSpace(line)
		if name != "" {
			containers[name] = true
		}
	}
	return containers
}

func web032WaitForNewContainer(t *testing.T, dockerBinary string, before map[string]bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		for name := range web032DockerContainers(t, dockerBinary) {
			if strings.HasPrefix(name, "zubrium-prerender-") && !before[name] {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("WEB-032 render never started a new prerender container")
}

func web032AssertNoNewContainers(t *testing.T, dockerBinary string, before map[string]bool) {
	t.Helper()
	for name := range web032DockerContainers(t, dockerBinary) {
		if strings.HasPrefix(name, "zubrium-prerender-") && !before[name] {
			t.Errorf("prerender container remains after termination: %s", name)
		}
	}
}

func web020JSON(value any) []byte {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("marshal WEB-020 fixture: %v", err))
	}
	return encoded
}
