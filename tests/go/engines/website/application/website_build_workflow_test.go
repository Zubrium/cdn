//go:build website_acceptance
// +build website_acceptance

package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
	"testing"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/google/uuid"
)

const (
	buildOperationID    = "engine.website.build-page"
	buildRouteID        = "11111111-1111-4111-8111-111111111111"
	buildRootFormat     = "website.build-root/v3"
	buildTaskFormat     = prerendercontract.BuildResultFormat
	buildLocale         = "en-US"
	buildIdempotencyKey = "web-build-workflow-key-000001"
	buildWorkflowIDText = "77777777-7777-4777-8777-777777777777"
	buildRootTaskText   = "88888888-8888-4888-8888-888888888888"
	buildPrerenderText  = "55555555-5555-4555-8555-555555555555"
	buildManifestFileID = "66666666-6666-4666-8666-666666666666"
	buildSnapshotDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	buildStateQueued    = "queued"
	buildStateResolving = "resolving"
	buildStatePrerender = "prerendering"
	buildStateReady     = "ready"
	buildStateFailed    = "failed"
)

type buildWorkflowFake struct {
	startCalls    []platform.WorkflowStartRequest
	startErr      error
	workflowID    uuid.UUID
	rootTaskID    uuid.UUID
	workflow      platform.Workflow
	getErr        error
	beforeGet     func()
	taskResult    platform.TaskResult
	taskErr       error
	taskCalls     int
	resolveCalls  int
	resolvedError error
}

type uniqueBuildWorkflowFake struct{ *buildWorkflowFake }

func newUniqueBuildWorkflowFake() *uniqueBuildWorkflowFake {
	return &uniqueBuildWorkflowFake{buildWorkflowFake: newBuildWorkflowFake()}
}

func (f *uniqueBuildWorkflowFake) Start(_ context.Context, request platform.WorkflowStartRequest) (platform.WorkflowReceipt, error) {
	f.startCalls = append(f.startCalls, platform.WorkflowStartRequest{
		OperationID: request.OperationID, ContractVersion: request.ContractVersion,
		IdempotencyKey: request.IdempotencyKey, Payload: append(json.RawMessage(nil), request.Payload...),
	})
	if f.startErr != nil {
		return platform.WorkflowReceipt{}, f.startErr
	}
	sequence := len(f.startCalls)
	workflowID := uuid.MustParse(fmt.Sprintf("aaaaaaaa-aaaa-4aaa-8aaa-%012d", sequence))
	rootTaskID := uuid.MustParse(fmt.Sprintf("bbbbbbbb-bbbb-4bbb-8bbb-%012d", sequence))
	return platform.WorkflowReceipt{WorkflowID: workflowID, RootTaskID: rootTaskID, State: buildStateQueued, Created: true}, nil
}

func newBuildWorkflowFake() *buildWorkflowFake {
	return &buildWorkflowFake{
		workflowID: uuid.MustParse(buildWorkflowIDText),
		rootTaskID: uuid.MustParse(buildRootTaskText),
	}
}

func (f *buildWorkflowFake) Start(_ context.Context, request platform.WorkflowStartRequest) (platform.WorkflowReceipt, error) {
	f.startCalls = append(f.startCalls, platform.WorkflowStartRequest{
		OperationID: request.OperationID, ContractVersion: request.ContractVersion,
		IdempotencyKey: request.IdempotencyKey, Payload: append(json.RawMessage(nil), request.Payload...),
	})
	if f.startErr != nil {
		return platform.WorkflowReceipt{}, f.startErr
	}
	return platform.WorkflowReceipt{WorkflowID: f.workflowID, RootTaskID: f.rootTaskID, State: buildStateQueued, Created: true}, nil
}

func (f *buildWorkflowFake) Get(_ context.Context, _ uuid.UUID) (platform.Workflow, error) {
	if f.beforeGet != nil {
		f.beforeGet()
	}
	if f.getErr != nil {
		return platform.Workflow{}, f.getErr
	}
	workflow := f.workflow
	if workflow.ID == uuid.Nil {
		workflow.ID = f.workflowID
	}
	if workflow.RootTaskID == uuid.Nil {
		workflow.RootTaskID = f.rootTaskID
	}
	return workflow, nil
}

func (f *buildWorkflowFake) GetTaskResult(_ context.Context, _, _ uuid.UUID) (platform.TaskResult, error) {
	f.taskCalls++
	if f.taskErr != nil {
		return platform.TaskResult{}, f.taskErr
	}
	return f.taskResult, nil
}

func (f *buildWorkflowFake) ResolveTaskID(_ context.Context, _ uuid.UUID, _ string) (uuid.UUID, error) {
	f.resolveCalls++
	if f.resolvedError != nil {
		return uuid.Nil, f.resolvedError
	}
	return uuid.MustParse(buildPrerenderText), nil
}

type buildCatalogFake struct {
	revision int64
	err      error
	locales  []string
}

type buildInputFake struct{}

func (buildInputFake) ResolveBuildInput(_ context.Context, snapshot websiteapi.Snapshot, routeID, locale string, catalogRevision int64) (prerendercontract.TrustedInput, error) {
	selectionDigest, _ := recorddata.ContentSelectionDigest([]recorddata.PublishedContentSelection{})
	contentDigest, _ := recorddata.ContentDataDigest([]recorddata.PublishedContentRecord{}, []recorddata.PublishedContentSelection{})
	featureDigest, lockDigest := buildFeatureDigests()
	return prerendercontract.TrustedInput{
		Version: prerendercontract.TreeTrustedInputVersion, SnapshotID: snapshot.ID, SnapshotRevision: snapshot.Revision,
		SnapshotDigest: snapshot.Digest, SystemModelRevision: 1, SystemModelDigest: strings.Repeat("b", 64),
		Locale: locale, LocaleCatalogRevision: catalogRevision, ContentPublicationRevision: 1,
		DocumentShellRevision: 0, DocumentShellDigest: "",
		LocaleSelectionDigest: selectionDigest, ContentDataDigest: contentDigest, FeaturePackageDigest: featureDigest,
		DependencyLockDigest: lockDigest, RuntimeABI: prerendercontract.RuntimeABI,
		RuntimeAPIVersion: prerendercontract.RuntimeAPIVersion,
		RouteID:           routeID, RoutePath: "/catalog/item", RouteRevision: 1,
	}, nil
}

type buildPlanResolverFake struct{}

func (buildPlanResolverFake) ResolveBuildPlan(_ context.Context, _ websiteapi.Snapshot, input prerendercontract.TrustedInput) (prerendercontract.Plan, error) {
	manifest := buildFeatureManifest()
	fileID := "33333333-3333-4333-8333-333333333333"
	contentRecords := []recorddata.PublishedContentRecord{}
	contentSelections := []recorddata.PublishedContentSelection{}
	contentDigest, _ := recorddata.ContentDataDigest(contentRecords, contentSelections)
	digest, _ := prerendercontract.InputDigest(input)
	return prerendercontract.Plan{
		Version: prerendercontract.PlanVersion, InputDigest: digest, Input: input,
		Page: prerendercontract.PagePlan{Title: "Catalog", TreeVersion: 1, Placements: []prerendercontract.PlacementPlan{{
			ID: "placement-1", Mode: "prerender", Region: "main", FeatureKey: "catalog-card", Version: "1.0.0",
			Context: prerendercontract.FeatureContextPlan{Document: &prerendercontract.DocumentContext{Title: "Catalog"}, Arguments: map[string]any{}, Content: map[string]any{},
				Route: prerendercontract.RouteContext{Path: input.RoutePath, Params: map[string]string{}},
				SDK:   []string{}, Locale: input.Locale},
		}}},
		Features: []prerendercontract.FeaturePackage{{Key: "catalog-card", Version: "1.0.0", Digest: strings.Repeat("a", 64), Manifest: manifest,
			Files: []prerendercontract.FeatureFile{{Path: "entry.mjs", FileID: fileID, MediaType: "text/javascript", SHA256: strings.Repeat("d", 64), Size: 128}}}},
		Content: prerendercontract.ContentProjection{Revision: input.ContentPublicationRevision, Digest: contentDigest,
			Records: contentRecords, Selections: contentSelections}, Assets: []prerendercontract.InputAsset{},
	}, nil
}

func buildFeatureManifest() json.RawMessage {
	return json.RawMessage(`{"formatVersion":3,"key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v2","composition":{"ui":true,"document":true,"modes":["prerender","client"],"slots":[],"exports":[]},"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
}

func buildFeatureDigests() (string, string) {
	fileID := "33333333-3333-4333-8333-333333333333"
	manifest := buildFeatureManifest()
	packageDigest, _ := prerendercontract.FeatureManifestDigest(manifest, []string{fileID})
	fileMap := map[string]string{"entry.mjs": fileID}
	lockPayload, _ := json.Marshal(struct {
		FeatureID string            `json:"feature_id"`
		Version   string            `json:"version"`
		Digest    string            `json:"digest"`
		Files     map[string]string `json:"files"`
	}{FeatureID: "catalog-card", Version: "1.0.0", Digest: strings.Repeat("a", 64), Files: fileMap})
	lockDigest, _ := prerendercontract.MergeInputDigests(map[string]string{"catalog-card": prerendercontract.HexDigest(lockPayload)})
	mergedPackageDigest, _ := prerendercontract.MergeInputDigests(map[string]string{"catalog-card": packageDigest})
	return mergedPackageDigest, lockDigest
}

type buildFilesFake struct{ workflow *buildWorkflowFake }

func (f buildFilesFake) ReadFile(_ context.Context, _ platform.Session, id string) (io.ReadCloser, platform.File, error) {
	if id != buildManifestFileID || len(f.workflow.startCalls) == 0 {
		return nil, platform.File{}, errors.New("unknown manifest")
	}
	var payload struct {
		InputDigest string `json:"input_digest"`
	}
	if err := json.Unmarshal(f.workflow.startCalls[0].Payload, &payload); err != nil {
		return nil, platform.File{}, err
	}
	return io.NopCloser(strings.NewReader(string(buildManifest(payload.InputDigest)))), platform.File{}, nil
}

func buildManifest(digest string) []byte {
	manifest := prerendercontract.Manifest{
		Format: prerendercontract.ArtifactFormat, InputDigest: digest, Locale: buildLocale,
		Artifacts: []prerendercontract.Artifact{{Path: "index.html", FileID: "77777777-7777-4777-8777-777777777777", MediaType: prerendercontract.HTMLMediaType, SHA256: strings.Repeat("f", 64), Size: 1}},
		Render: prerendercontract.RenderProof{Backend: "docker-linux", Image: "sha256:test", SeccompMode: 2,
			CapEff: "0000000000000000", NoNewPrivs: true, ReadOnlyRootFS: true, NetworkDenied: true,
			CPUQuota: "100000 100000", MemoryLimitBytes: 1024, PIDsLimit: 64, BrowserVersion: "Chromium", Locale: buildLocale, DOMMarker: "ready"},
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		panic(err)
	}
	return encoded
}

type buildContentProjectionResolverFake struct {
	wantSnapshotID string
	gotSnapshotID  string
	projection     websiteapp.ContentBuildProjection
}

type buildRouteProjectionResolverFake struct {
	projections map[string]websiteapp.BuildRouteProjection
}

func (f buildRouteProjectionResolverFake) ResolveBuildRouteProjection(_ context.Context, routeID string) (websiteapp.BuildRouteProjection, error) {
	projection, ok := f.projections[routeID]
	if !ok {
		return websiteapp.BuildRouteProjection{}, websiteapi.ErrNotFound
	}
	return projection, nil
}

func (f *buildContentProjectionResolverFake) ResolveContentBuildProjection(_ context.Context, pageSnapshotID, _ string) (websiteapp.ContentBuildProjection, error) {
	f.gotSnapshotID = pageSnapshotID
	if pageSnapshotID != f.wantSnapshotID {
		return websiteapp.ContentBuildProjection{}, errors.New("unexpected page snapshot ID")
	}
	return f.projection, nil
}

func TestModuleBuildInputResolverUsesPageSnapshotIDForContentProjection(t *testing.T) {
	store := newMemoryStore()
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	model, err := service.SaveContentModel(ctx, websiteapi.SaveContentModelRequest{
		ExpectedRevision: 0, DataModel: json.RawMessage(`{"formatVersion":1,"entities":[]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	seedTreeDocumentRecord(t, store)
	projection := &buildContentProjectionResolverFake{
		wantSnapshotID: snapshotA,
		projection: websiteapp.ContentBuildProjection{PublicationRevision: 1, SelectionDigest: strings.Repeat("c", 64),
			ContentDigest: strings.Repeat("9", 64), Records: []recorddata.PublishedContentRecord{}, Selections: []recorddata.PublishedContentSelection{}},
	}
	routeID := "11111111-1111-4111-8111-111111111111"
	secondRouteID := "22222222-2222-4222-8222-222222222222"
	routes := buildRouteProjectionResolverFake{projections: map[string]websiteapp.BuildRouteProjection{
		routeID:       {ID: routeID, Path: "/catalog/item", Revision: 4, State: "active"},
		secondRouteID: {ID: secondRouteID, Path: "/catalog/item-alt", Revision: 2, State: "active"},
	}}
	resolver, err := websiteapp.NewModuleBuildInputResolver(store, projection, routes, "sha256:"+strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	config := *treePageRequest("Catalog", "build-fixture-001").FeatureConfig
	config.Page.ID = pageA
	config.DependencyLock = []wire.LibraryPin{}
	configJSON, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := websiteapi.Snapshot{
		ID: snapshotA, PageID: pageA, Revision: 1, Digest: buildSnapshotDigest, State: "ready",
		FeaturePins: map[string]string{"document": "1.0.0"},
		Payload:     &websiteapi.SnapshotPayload{Config: configJSON, Metadata: json.RawMessage(`{}`)},
	}
	input, err := resolver.ResolveBuildInput(ctx, snapshot, routeID, buildLocale, 1)
	if err != nil {
		t.Fatalf("ResolveBuildInput(): %v", err)
	}
	if input.RouteID != routeID || input.RoutePath != "/catalog/item" || input.RouteRevision != 4 {
		t.Fatalf("trusted route projection = (%q, %q, %d)", input.RouteID, input.RoutePath, input.RouteRevision)
	}
	secondInput, err := resolver.ResolveBuildInput(ctx, snapshot, secondRouteID, buildLocale, 1)
	if err != nil {
		t.Fatalf("ResolveBuildInput(second route): %v", err)
	}
	firstDigest, firstErr := prerendercontract.InputDigest(input)
	secondDigest, secondErr := prerendercontract.InputDigest(secondInput)
	if firstErr != nil || secondErr != nil || firstDigest == secondDigest {
		t.Fatalf("route-specific inputs were not distinguished: first=%q second=%q errors=%v/%v", firstDigest, secondDigest, firstErr, secondErr)
	}
	if projection.gotSnapshotID != snapshot.ID || projection.gotSnapshotID == snapshot.PageID {
		t.Fatalf("Content projection snapshot ID = %q, want page snapshot %q (page ID %q)", projection.gotSnapshotID, snapshot.ID, snapshot.PageID)
	}
	if !model.VerifyDigest() {
		t.Fatal("test fixture content model digest is invalid")
	}
}

func (f *buildCatalogFake) LocaleCatalogRevision(_ context.Context, locale string) (int64, error) {
	f.locales = append(f.locales, locale)
	if f.err != nil {
		return 0, f.err
	}
	return f.revision, nil
}

func buildTestConfig(workflow *buildWorkflowFake, catalog *buildCatalogFake) websiteapp.Config {
	config := websiteConfig()
	config.BuildWorkflow = workflow
	config.LocaleCatalog = catalog
	config.BuildInputResolver = buildInputFake{}
	config.BuildPlanResolver = buildPlanResolverFake{}
	config.BuildFiles = buildFilesFake{workflow: workflow}
	config.BuildOperationID = buildOperationID
	config.BuildContractVersion = 2
	return config
}

func buildReadySnapshot(t *testing.T, store *memoryStore) websiteapi.Snapshot {
	t.Helper()
	putSnapshotWithState(t, store, snapshotA, 3, "ready")
	key := snapshotRecordKey(snapshotA)
	record := store.records[key]
	var snapshot websiteapi.Snapshot
	if err := json.Unmarshal(record.Payload, &snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.Digest = buildSnapshotDigest
	snapshot.ContentRevision = 2
	record.Payload = mustJSON(snapshot)
	store.records[key] = record
	return snapshot
}

func buildCreateRequest() websiteapi.BuildSnapshotRequest {
	return websiteapi.BuildSnapshotRequest{SnapshotID: snapshotA, ExpectedSnapshotRevision: 3,
		RouteID: buildRouteID, Locale: buildLocale, IdempotencyKey: buildIdempotencyKey}
}

func buildRootEnvelope(buildID, inputDigest string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"format":%q,"build_id":%q,"prerender_task_id":%q,"input_digest":%q}`, buildRootFormat, buildID, buildPrerenderText, inputDigest))
}

func buildRootEnvelopeByEmission(buildID, inputDigest, emissionKey string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"format":%q,"build_id":%q,"prerender_emission_key":%q,"input_digest":%q}`, buildRootFormat, buildID, emissionKey, inputDigest))
}

func buildTaskEnvelope(inputDigest string) json.RawMessage {
	manifest := buildManifest(inputDigest)
	return json.RawMessage(fmt.Sprintf(`{"format":%q,"input_digest":%q,"manifest":{"file_id":%q,"checksum":%q,"content_type":%q,"size":%d}}`, buildTaskFormat, inputDigest, buildManifestFileID, prerendercontract.HexDigest(manifest), prerendercontract.ArtifactMediaType, len(manifest)))
}

func buildValidTaskResult(inputDigest string) platform.TaskResult {
	return platform.TaskResult{
		TaskID: uuid.MustParse(buildPrerenderText), WorkflowID: uuid.MustParse(buildWorkflowIDText),
		Operation: &platform.OperationRef{ClassID: "worker.prerender", ID: "render-page", Version: prerendercontract.WorkerContractVersion},
		State:     "succeeded", Result: buildTaskEnvelope(inputDigest),
	}
}

func buildRecordForJob(t *testing.T, store *memoryStore, jobID string) (recorddata.Record, map[string]json.RawMessage) {
	t.Helper()
	record, err := store.Get(context.Background(), websiterepo.BuildKey(jobID))
	if err != nil {
		t.Fatal(err)
	}
	if record.PayloadVersion != 2 {
		t.Fatalf("build payload version = %d, want 2", record.PayloadVersion)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(record.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	return record, payload
}

func buildRecordFields(t *testing.T) []string {
	t.Helper()
	fields := make([]string, 0, 13)
	for field := range buildRecordFieldsExpected {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	return fields
}

var buildRecordFieldsExpected = map[string]bool{
	"id": true, "snapshot_id": true, "locale": true, "locale_catalog_revision": true,
	"input_digest": true, "state": true, "workflow_id": true, "root_task_id": true,
	"trusted_input": true, "plan": true, "plan_digest": true,
	"prerender_task_id": true, "artifact_manifest_file_id": true, "error_code": true,
	"created_at": true, "updated_at": true,
}

func buildIndex(t *testing.T, record recorddata.Record) map[string]any {
	t.Helper()
	var index map[string]any
	if err := json.Unmarshal(record.IndexData, &index); err != nil {
		t.Fatal(err)
	}
	return index
}

func buildMutateRecord(t *testing.T, store *memoryStore, jobID string, mutate func(map[string]any)) {
	t.Helper()
	key := websiterepo.BuildKey(jobID)
	record := store.records[key]
	var payload map[string]any
	if err := json.Unmarshal(record.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	mutate(payload)
	var index map[string]any
	if err := json.Unmarshal(record.IndexData, &index); err != nil {
		t.Fatal(err)
	}
	if state, ok := payload["state"].(string); ok {
		index["state"] = state
	}
	record.Payload = mustJSON(payload)
	record.IndexData = mustJSON(index)
	record.Revision++
	index["revision"] = record.Revision
	record.IndexData = mustJSON(index)
	store.records[key] = record
}

type buildStateRecordingStore struct {
	*memoryStore
	states []string
}

func (s *buildStateRecordingStore) Batch(ctx context.Context, mutations []recorddata.RecordMutation) error {
	for _, mutation := range mutations {
		if mutation.Key.Namespace != "website/builds" || mutation.Value == nil || !strings.HasPrefix(mutation.Key.RecordKey, "build/") {
			continue
		}
		var index map[string]any
		if err := json.Unmarshal(mutation.Value.IndexData, &index); err != nil {
			return err
		}
		if state, ok := index["state"].(string); ok {
			s.states = append(s.states, state)
		}
	}
	return s.memoryStore.Batch(ctx, mutations)
}

func newBuildStateRecordingService(t *testing.T, store *buildStateRecordingStore, config websiteapp.Config) *websiteapp.Service {
	t.Helper()
	service, err := websiteapp.NewService(config, store, &fakeAuthority{level: platform.AccessLevelWrite, coordinatorLevel: platform.AccessLevelWrite}, fakeSessions{})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestWebsiteBuildWorkflowFailClosedWithoutCapabilities(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	service := newService(t, store, platform.AccessLevelWrite, websiteConfig())
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("build without capabilities = %#v, %v, want unavailable", job, err)
	}
	if !reflect.DeepEqual(job, websiteapi.BuildJob{}) {
		t.Fatalf("unavailable build exposed a partial job: %#v", job)
	}
	for key := range store.records {
		if key.Namespace == "website/builds" {
			t.Fatalf("fail-closed build wrote %#v", key)
		}
	}

	reader := newService(t, store, platform.AccessLevelRead, websiteConfig())
	readCtx, err := reader.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.GetBuild(readCtx, buildWorkflowIDText); !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("build read without workflow capability = %v, want unavailable", err)
	}
}

func TestWebsiteBuildWorkflowCreateIdempotentReplayAndTypedPayload(t *testing.T) {
	store := newMemoryStore()
	snapshot := buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	catalog := &buildCatalogFake{revision: 7}
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, catalog))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatalf("build create: %v", err)
	}
	if job.ID == "" || job.SnapshotID != snapshot.ID || job.Locale != buildLocale || job.LocaleCatalogRevision != 7 ||
		job.State != buildStateResolving || len(job.InputDigest) != 64 || job.CreatedAt.IsZero() || job.UpdatedAt.IsZero() {
		t.Fatalf("created build = %#v", job)
	}
	if job.ArtifactManifestFileID != "" || job.ErrorCode != "" {
		t.Fatalf("created build exposed artifact or error: %#v", job)
	}
	if len(workflow.startCalls) != 1 {
		t.Fatalf("workflow starts = %d, want 1", len(workflow.startCalls))
	}
	start := workflow.startCalls[0]
	if start.OperationID != buildOperationID || start.ContractVersion != 2 {
		t.Fatalf("workflow start identity = %#v", start)
	}
	if start.IdempotencyKey == "" || strings.ContainsAny(start.IdempotencyKey, "\x00\n") {
		t.Fatalf("workflow idempotency key = %q", start.IdempotencyKey)
	}
	var startPayload map[string]any
	if err := json.Unmarshal(start.Payload, &startPayload); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"version", "build_id", "input", "page", "input_digest"} {
		if _, present := startPayload[field]; !present {
			t.Fatalf("workflow payload lacks %q: %s", field, start.Payload)
		}
	}
	for _, forbidden := range []string{"operation_id", "route", "url", "records", "secret", "token", "file_set_id"} {
		if _, present := startPayload[forbidden]; present {
			t.Fatalf("workflow payload exposes %q: %s", forbidden, start.Payload)
		}
	}
	input, ok := startPayload["input"].(map[string]any)
	if !ok || startPayload["version"] != float64(prerendercontract.BuildPayloadVersion) || startPayload["build_id"] != job.ID || input["snapshot_id"] != snapshot.ID || input["locale"] != buildLocale ||
		startPayload["input_digest"] != job.InputDigest || input["locale_catalog_revision"] != float64(7) {
		t.Fatalf("typed workflow payload = %#v", startPayload)
	}
	if !reflect.DeepEqual(catalog.locales, []string{buildLocale}) {
		t.Fatalf("locale catalog lookups = %#v", catalog.locales)
	}
	if _, exists := reflect.TypeOf(websiteapi.BuildSnapshotRequest{}).FieldByName("OperationID"); exists {
		t.Fatal("BuildSnapshotRequest must not accept an operation ID")
	}

	record, payload := buildRecordForJob(t, store, job.ID)
	fields := buildRecordFields(t)
	actual := make([]string, 0, len(payload))
	for field := range payload {
		actual = append(actual, field)
	}
	sort.Strings(actual)
	if !reflect.DeepEqual(actual, fields) {
		t.Fatalf("build payload keys = %#v, want %#v", actual, fields)
	}
	index := buildIndex(t, record)
	if index["record_type"] != "build" || index["state"] != buildStateResolving || index["snapshot_id"] != snapshot.ID || index["revision"] != float64(record.Revision) {
		t.Fatalf("build index = %#v", index)
	}
	for _, field := range []string{"workflow_id", "root_task_id", "prerender_task_id", "artifact_manifest_file_id", "error_code"} {
		if _, present := payload[field]; !present {
			t.Fatalf("build payload lacks %q", field)
		}
	}
	if string(payload["workflow_id"]) != `"`+buildWorkflowIDText+`"` || string(payload["root_task_id"]) != `"`+buildRootTaskText+`"` || string(payload["prerender_task_id"]) != `""` {
		t.Fatalf("workflow identity was not pinned: %#v", payload)
	}

	buildRecords := 0
	idempotencyRecords := 0
	for key := range store.records {
		if key.Namespace != "website/builds" {
			continue
		}
		if key.ScopeType != "job" {
			t.Fatalf("build record escaped its namespace/scope: %#v", key)
		}
		switch {
		case strings.HasPrefix(key.RecordKey, "build/"):
			buildRecords++
		case strings.HasPrefix(key.RecordKey, "idempotency/"):
			idempotencyRecords++
		default:
			t.Fatalf("unexpected build record key %q", key.RecordKey)
		}
	}
	if buildRecords != 1 || idempotencyRecords != 2 {
		t.Fatalf("build persistence = builds:%d idempotency:%d", buildRecords, idempotencyRecords)
	}

	replay, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if replay.ID != job.ID || replay.InputDigest != job.InputDigest || replay.State != job.State ||
		!replay.CreatedAt.Equal(job.CreatedAt) || !replay.UpdatedAt.Equal(job.UpdatedAt) {
		t.Fatalf("idempotent replay changed the job: first=%#v replay=%#v", job, replay)
	}
	if len(workflow.startCalls) != 1 {
		t.Fatalf("idempotent replay started %d workflows", len(workflow.startCalls))
	}
	if len(store.records) != 5 {
		t.Fatalf("replay wrote unexpected records: %d", len(store.records))
	}
}

func TestWebsiteBuildWorkflowReplayPinsInputAndRejectsChangedRequest(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	catalog := &buildCatalogFake{revision: 7}
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, catalog))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatal(err)
	}

	catalog.revision = 8
	before := len(store.records)
	replay, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil || replay.ID != first.ID || replay.InputDigest != first.InputDigest || replay.LocaleCatalogRevision != 7 {
		t.Fatalf("replay after catalog change = %#v, %v; first=%#v", replay, err, first)
	}
	changed := buildCreateRequest()
	changed.Locale = "fr-FR"
	job, err := service.BuildSnapshot(ctx, changed)
	if !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("changed pinned input = %#v, %v, want conflict", job, err)
	}
	if !reflect.DeepEqual(job, websiteapi.BuildJob{}) {
		t.Fatalf("conflicting build exposed a partial job: %#v", job)
	}
	if len(workflow.startCalls) != 1 || len(store.records) != before {
		t.Fatalf("conflicting build started work or wrote records: starts=%d records=%d", len(workflow.startCalls), len(store.records))
	}
	persisted, _ := buildRecordForJob(t, store, first.ID)
	if buildIndex(t, persisted)["state"] != buildStateResolving {
		t.Fatalf("conflicting build changed the first job state: %#v", persisted)
	}
}

func TestWebsiteBuildWorkflowStaleRevisionReconciliationCannotOverwrite(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	catalog := &buildCatalogFake{revision: 7}
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, catalog))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	workflow.workflow = platform.Workflow{State: "running", Result: buildRootEnvelope(job.ID, job.InputDigest)}
	workflow.beforeGet = func() {
		buildMutateRecord(t, store, job.ID, func(payload map[string]any) {
			payload["state"] = buildStateFailed
			payload["error_code"] = "external_override"
		})
	}

	stale, err := service.GetBuild(ctx, job.ID)
	if !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("stale reconciliation = %#v, %v, want conflict", stale, err)
	}
	record, payload := buildRecordForJob(t, store, job.ID)
	if string(payload["state"]) != `"`+buildStateFailed+`"` || string(payload["error_code"]) != `"external_override"` || string(payload["prerender_task_id"]) != `""` {
		t.Fatalf("stale reconciliation overwrote the record: %#v", payload)
	}
	if string(record.Payload) == "" || buildIndex(t, record)["state"] != buildStateFailed {
		t.Fatalf("stale reconciliation left an inconsistent index: %#v", record)
	}
}

func TestWebsiteBuildWorkflowFailClosedWithoutWorkflowClient(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, &buildCatalogFake{revision: 7}))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	before := len(store.records)

	reader := newService(t, store, platform.AccessLevelRead, websiteConfig())
	readCtx, err := reader.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	got, err := reader.GetBuild(readCtx, job.ID)
	if !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("build read without workflow client = %#v, %v, want unavailable", got, err)
	}
	if len(store.records) != before || len(workflow.startCalls) != 1 {
		t.Fatalf("fail-closed read mutated state: records=%d starts=%d", len(store.records), len(workflow.startCalls))
	}
}

func TestWebsiteBuildWorkflowRetriesTransientCoordinatorReads(t *testing.T) {
	for _, stage := range []string{"workflow", "resolve", "task"} {
		t.Run(stage, func(t *testing.T) {
			store := newMemoryStore()
			buildReadySnapshot(t, store)
			workflow := newBuildWorkflowFake()
			service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, &buildCatalogFake{revision: 7}))
			ctx, err := service.Authenticate(context.Background(), "credential")
			if err != nil {
				t.Fatal(err)
			}
			job, err := service.BuildSnapshot(ctx, buildCreateRequest())
			if err != nil {
				t.Fatal(err)
			}
			workflow.workflow = platform.Workflow{State: "running", Result: buildRootEnvelope(job.ID, job.InputDigest)}
			if stage == "task" {
				job, err = service.GetBuild(ctx, job.ID)
				if err != nil || job.State != buildStatePrerender {
					t.Fatalf("advance: %#v, %v", job, err)
				}
				workflow.taskErr = platform.ErrUnavailable
			} else if stage == "resolve" {
				workflow.workflow.Result = buildRootEnvelopeByEmission(job.ID, job.InputDigest, "prerender:"+job.ID)
				workflow.resolvedError = platform.ErrUnavailable
			} else {
				workflow.getErr = platform.ErrUnavailable
			}
			_, err = service.GetBuild(ctx, job.ID)
			if !errors.Is(err, websiteapi.ErrUnavailable) {
				t.Fatalf("transient read = %v, want unavailable", err)
			}
			_, payload := buildRecordForJob(t, store, job.ID)
			if string(payload["state"]) != `"`+job.State+`"` {
				t.Fatalf("transient read changed state: %s", payload["state"])
			}
			workflow.getErr, workflow.taskErr, workflow.resolvedError = nil, nil, nil
			workflow.taskResult = buildValidTaskResult(job.InputDigest)
			resumed, err := service.GetBuild(ctx, job.ID)
			if err != nil || resumed.State == buildStateFailed {
				t.Fatalf("retry = %#v, %v", resumed, err)
			}
		})
	}
}

func TestWebsiteBuildWorkflowGrantsAndMissingConfiguration(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	readerWrite := newServiceWithLevels(t, store, platform.AccessLevelRead, platform.AccessLevelWrite, buildTestConfig(newBuildWorkflowFake(), &buildCatalogFake{revision: 7}))
	readCtx, err := readerWrite.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readerWrite.BuildSnapshot(readCtx, buildCreateRequest()); !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("build without website write = %v, want forbidden", err)
	}

	coordinatorRead := newServiceWithLevels(t, store, platform.AccessLevelWrite, platform.AccessLevelRead, buildTestConfig(newBuildWorkflowFake(), &buildCatalogFake{revision: 7}))
	writeCtx, err := coordinatorRead.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := coordinatorRead.BuildSnapshot(writeCtx, buildCreateRequest()); !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("build without coordinator write = %v, want forbidden", err)
	}
	for key := range store.records {
		if key.Namespace == "website/builds" {
			t.Fatalf("forbidden build wrote %#v", key)
		}
	}

	denied := newService(t, store, platform.AccessLevelDenied, buildTestConfig(newBuildWorkflowFake(), &buildCatalogFake{revision: 7}))
	deniedCtx, err := denied.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := denied.GetBuild(deniedCtx, buildWorkflowIDText); !errors.Is(err, websiteapi.ErrForbidden) {
		t.Fatalf("build read without grant = %v, want forbidden", err)
	}

	workflow := newBuildWorkflowFake()
	catalog := &buildCatalogFake{revision: 7}
	for _, config := range []websiteapp.Config{
		func() websiteapp.Config {
			value := buildTestConfig(workflow, catalog)
			value.BuildOperationID = ""
			return value
		}(),
		func() websiteapp.Config {
			value := buildTestConfig(workflow, catalog)
			value.BuildContractVersion = 0
			return value
		}(),
	} {
		incompleteStore := newMemoryStore()
		buildReadySnapshot(t, incompleteStore)
		incomplete := newService(t, incompleteStore, platform.AccessLevelWrite, config)
		incompleteCtx, err := incomplete.Authenticate(context.Background(), "credential")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := incomplete.BuildSnapshot(incompleteCtx, buildCreateRequest()); !errors.Is(err, websiteapi.ErrUnavailable) {
			t.Fatalf("build with incomplete workflow configuration = %v, want unavailable", err)
		}
	}
	if len(workflow.startCalls) != 0 {
		t.Fatalf("incomplete configuration started %d workflows", len(workflow.startCalls))
	}
}

func TestWebsiteBuildWorkflowStartFailureDoesNotLeaveReadyJob(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	workflow.startErr = errors.New("coordinator rejected operation")
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, &buildCatalogFake{revision: 7}))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("failed workflow start = %#v, %v, want unavailable", job, err)
	}
	if job.State == buildStateReady || job.ArtifactManifestFileID != "" {
		t.Fatalf("failed workflow start exposed a ready job: %#v", job)
	}
	if job.ID == "" || job.State != buildStateQueued {
		t.Fatalf("failed workflow start must retain a recoverable queued job: %#v", job)
	}
	records := 0
	for key, record := range store.records {
		if key.Namespace != "website/builds" {
			continue
		}
		records++
		var index map[string]any
		if err := json.Unmarshal(record.IndexData, &index); err != nil {
			t.Fatal(err)
		}
		if index["state"] == buildStateReady {
			t.Fatalf("failed workflow start persisted a ready record: %#v", index)
		}
	}
	if records != 3 {
		t.Fatalf("failed workflow start persistence = %d records", records)
	}
	workflow.startErr = nil
	replay, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil || replay.ID != job.ID || replay.State != buildStateResolving {
		t.Fatalf("replay after failed start = %#v, %v; original=%#v", replay, err, job)
	}
	if len(workflow.startCalls) != 2 || workflow.startCalls[0].IdempotencyKey != workflow.startCalls[1].IdempotencyKey ||
		string(workflow.startCalls[0].Payload) != string(workflow.startCalls[1].Payload) {
		t.Fatalf("replay changed workflow identity or payload: %#v", workflow.startCalls)
	}
}

func TestWebsiteBuildRecoveryAcceptance(t *testing.T) {
	t.Run("WEB-036", func(t *testing.T) {
		store := newMemoryStore()
		store.maxPageSize = 1
		buildReadySnapshot(t, store)
		firstWorkflow := newBuildWorkflowFake()
		firstWorkflow.startErr = errors.New("Coordinator start interrupted before acceptance")
		firstService := newService(t, store, platform.AccessLevelWrite,
			buildTestConfig(firstWorkflow, &buildCatalogFake{revision: 7}))
		writeCtx, err := firstService.Authenticate(context.Background(), "credential")
		if err != nil {
			t.Fatal(err)
		}
		requests := []websiteapi.BuildSnapshotRequest{buildCreateRequest(), buildCreateRequest()}
		requests[1].IdempotencyKey = "web-build-workflow-key-000002"
		queuedJobs := make([]websiteapi.BuildJob, 0, len(requests))
		for _, request := range requests {
			queued, err := firstService.BuildSnapshot(writeCtx, request)
			if !errors.Is(err, websiteapi.ErrUnavailable) || queued.State != buildStateQueued {
				t.Fatalf("interrupted initial start = %#v, %v; want a persisted queued job", queued, err)
			}
			queuedJobs = append(queuedJobs, queued)
		}
		if len(firstWorkflow.startCalls) != len(requests) {
			t.Fatalf("initial Coordinator start calls = %d, want %d interrupted attempts", len(firstWorkflow.startCalls), len(requests))
		}

		// A restarted Website has only the durable plan and Coordinator capability;
		// mutable projection resolvers are intentionally absent.
		recoveryWorkflow := newUniqueBuildWorkflowFake()
		recoveryConfig := websiteConfig()
		recoveryConfig.BuildWorkflow = recoveryWorkflow
		recoveryConfig.BuildOperationID = buildOperationID
		recoveryConfig.BuildContractVersion = 2
		recoveryService := newService(t, store, platform.AccessLevelDenied, recoveryConfig)
		if err := recoveryService.RecoverQueuedBuilds(context.Background()); err != nil {
			t.Fatalf("RecoverQueuedBuilds(): %v", err)
		}
		if len(recoveryWorkflow.startCalls) != len(queuedJobs) {
			t.Fatalf("recovery Coordinator start calls = %d, want %d across pages", len(recoveryWorkflow.startCalls), len(queuedJobs))
		}
		initialPayloads := make(map[string]string, len(firstWorkflow.startCalls))
		for _, initialStart := range firstWorkflow.startCalls {
			initialPayloads[initialStart.IdempotencyKey] = string(initialStart.Payload)
		}
		recoveredKeys := map[string]bool{}
		for _, recoveredStart := range recoveryWorkflow.startCalls {
			if recoveredKeys[recoveredStart.IdempotencyKey] || initialPayloads[recoveredStart.IdempotencyKey] == "" ||
				string(recoveredStart.Payload) != initialPayloads[recoveredStart.IdempotencyKey] {
				t.Fatalf("recovery changed or repeated idempotency key/payload: recovered=%+v", recoveredStart)
			}
			recoveredKeys[recoveredStart.IdempotencyKey] = true
		}
		for _, queued := range queuedJobs {
			if !recoveredKeys["build/"+queued.ID] {
				t.Fatalf("queued build %s was skipped during paginated recovery", queued.ID)
			}
			record, _ := buildRecordForJob(t, store, queued.ID)
			if buildIndex(t, record)["state"] != buildStateResolving {
				t.Fatalf("recovered build state = %v, want resolving", buildIndex(t, record)["state"])
			}
		}
	})

	t.Run("WEB-037", func(t *testing.T) {
		for _, test := range []struct {
			name      string
			mutate    func(*testing.T, *memoryStore)
			errorCode string
		}{
			{name: "missing snapshot", mutate: func(_ *testing.T, store *memoryStore) {
				delete(store.records, snapshotRecordKey(snapshotA))
			}, errorCode: "snapshot_missing"},
			{name: "snapshot not ready", mutate: func(t *testing.T, store *memoryStore) {
				putSnapshotWithState(t, store, snapshotA, 3, "provisioning")
			}, errorCode: "snapshot_not_ready"},
			{name: "snapshot revision changed", mutate: func(t *testing.T, store *memoryStore) {
				putSnapshotWithState(t, store, snapshotA, 4, "ready")
			}, errorCode: "snapshot_changed"},
		} {
			t.Run(test.name, func(t *testing.T) {
				store := newMemoryStore()
				buildReadySnapshot(t, store)
				interrupted := newBuildWorkflowFake()
				interrupted.startErr = errors.New("Coordinator start interrupted before acceptance")
				initialService := newService(t, store, platform.AccessLevelWrite,
					buildTestConfig(interrupted, &buildCatalogFake{revision: 7}))
				writeCtx, err := initialService.Authenticate(context.Background(), "credential")
				if err != nil {
					t.Fatal(err)
				}
				queued, err := initialService.BuildSnapshot(writeCtx, buildCreateRequest())
				if !errors.Is(err, websiteapi.ErrUnavailable) || queued.State != buildStateQueued {
					t.Fatalf("interrupted initial start = %#v, %v", queued, err)
				}
				test.mutate(t, store)

				recoveryWorkflow := newBuildWorkflowFake()
				recoveryConfig := websiteConfig()
				recoveryConfig.BuildWorkflow = recoveryWorkflow
				recoveryConfig.BuildOperationID = buildOperationID
				recoveryConfig.BuildContractVersion = 2
				recoveryService := newService(t, store, platform.AccessLevelDenied, recoveryConfig)
				if err := recoveryService.RecoverQueuedBuilds(context.Background()); err != nil {
					t.Fatalf("RecoverQueuedBuilds(): %v", err)
				}
				if len(recoveryWorkflow.startCalls) != 0 {
					t.Fatalf("stale build started Coordinator work: %+v", recoveryWorkflow.startCalls)
				}
				record, payload := buildRecordForJob(t, store, queued.ID)
				if string(payload["state"]) != `"failed"` || string(payload["error_code"]) != `"`+test.errorCode+`"` ||
					buildIndex(t, record)["state"] != buildStateFailed {
					t.Fatalf("stale build was not durably failed: payload=%v index=%v", payload, buildIndex(t, record))
				}
			})
		}
	})

	t.Run("WEB-039", func(t *testing.T) {
		store := newMemoryStore()
		buildReadySnapshot(t, store)
		interrupted := newBuildWorkflowFake()
		interrupted.startErr = errors.New("Coordinator start interrupted before acceptance")
		initialService := newService(t, store, platform.AccessLevelWrite,
			buildTestConfig(interrupted, &buildCatalogFake{revision: 7}))
		writeCtx, err := initialService.Authenticate(context.Background(), "credential")
		if err != nil {
			t.Fatal(err)
		}
		queued, err := initialService.BuildSnapshot(writeCtx, buildCreateRequest())
		if !errors.Is(err, websiteapi.ErrUnavailable) || queued.State != buildStateQueued {
			t.Fatalf("interrupted initial start = %#v, %v", queued, err)
		}

		recoveryWorkflow := newUniqueBuildWorkflowFake()
		recoveryWorkflow.startErr = errors.New("temporary Coordinator outage")
		recoveryConfig := websiteConfig()
		recoveryConfig.BuildWorkflow = recoveryWorkflow
		recoveryConfig.BuildOperationID = buildOperationID
		recoveryConfig.BuildContractVersion = 2
		recoveryService := newService(t, store, platform.AccessLevelDenied, recoveryConfig)
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := recoveryService.RecoverQueuedBuilds(canceledCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled recovery = %v, want context.Canceled", err)
		}
		if len(recoveryWorkflow.startCalls) != 0 {
			t.Fatalf("canceled recovery started Coordinator work: %+v", recoveryWorkflow.startCalls)
		}

		if err := recoveryService.RecoverQueuedBuilds(context.Background()); !errors.Is(err, websiteapi.ErrUnavailable) {
			t.Fatalf("recovery during Coordinator outage = %v, want unavailable", err)
		}
		if len(recoveryWorkflow.startCalls) != 1 {
			t.Fatalf("Coordinator outage attempts = %d, want one attempt without hidden retry", len(recoveryWorkflow.startCalls))
		}
		record, _ := buildRecordForJob(t, store, queued.ID)
		if buildIndex(t, record)["state"] != buildStateQueued {
			t.Fatalf("Coordinator outage lost queued state: %v", buildIndex(t, record)["state"])
		}

		recoveryWorkflow.startErr = nil
		if err := recoveryService.RecoverQueuedBuilds(context.Background()); err != nil {
			t.Fatalf("recovery after Coordinator returns: %v", err)
		}
		if len(recoveryWorkflow.startCalls) != 2 ||
			recoveryWorkflow.startCalls[0].IdempotencyKey != recoveryWorkflow.startCalls[1].IdempotencyKey ||
			string(recoveryWorkflow.startCalls[0].Payload) != string(recoveryWorkflow.startCalls[1].Payload) {
			t.Fatalf("retry changed workflow key or immutable payload: %+v", recoveryWorkflow.startCalls)
		}
		record, _ = buildRecordForJob(t, store, queued.ID)
		if buildIndex(t, record)["state"] != buildStateResolving {
			t.Fatalf("recovered state = %v, want resolving", buildIndex(t, record)["state"])
		}
	})
}

func TestWebsiteBuildWorkflowRejectsInvalidAndStaleChildResults(t *testing.T) {
	for _, test := range []struct {
		name      string
		result    json.RawMessage
		errorCode string
	}{
		{name: "arbitrary artifact JSON", result: json.RawMessage(`{"format":"static-page-artifact/v1","document":{"file_id":"66666666-6666-4666-8666-666666666666"}}`), errorCode: "invalid_task_result"},
		{name: "stale input digest", result: buildTaskEnvelope(strings.Repeat("c", 64)), errorCode: "stale_input_digest"},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newMemoryStore()
			buildReadySnapshot(t, store)
			workflow := newBuildWorkflowFake()
			service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, &buildCatalogFake{revision: 7}))
			ctx, err := service.Authenticate(context.Background(), "credential")
			if err != nil {
				t.Fatal(err)
			}
			job, err := service.BuildSnapshot(ctx, buildCreateRequest())
			if err != nil {
				t.Fatal(err)
			}
			workflow.workflow = platform.Workflow{State: "running", Result: buildRootEnvelope(job.ID, job.InputDigest)}
			advancing, err := service.GetBuild(ctx, job.ID)
			if err != nil || advancing.State != buildStatePrerender || advancing.ArtifactManifestFileID != "" {
				t.Fatalf("prerender advancement = %#v, %v", advancing, err)
			}

			result := buildValidTaskResult(job.InputDigest)
			result.Result = test.result
			workflow.taskResult = result
			failed, err := service.GetBuild(ctx, job.ID)
			if err != nil {
				t.Fatalf("rejected child result returned a transport error: %v", err)
			}
			if failed.State != buildStateFailed || failed.ErrorCode != test.errorCode || failed.ArtifactManifestFileID != "" {
				t.Fatalf("rejected child result = %#v, want failed/%s", failed, test.errorCode)
			}
			record, payload := buildRecordForJob(t, store, job.ID)
			if string(payload["state"]) != `"`+buildStateFailed+`"` || string(payload["error_code"]) != `"`+test.errorCode+`"` || string(payload["artifact_manifest_file_id"]) != `""` {
				t.Fatalf("rejected result persisted partial state: %#v", payload)
			}
			if buildIndex(t, record)["state"] != buildStateFailed {
				t.Fatalf("failed state was not indexed: %#v", record)
			}
		})
	}
}

func TestWebsiteBuildWorkflowReadyOnlyAfterValidChildResult(t *testing.T) {
	store := &buildStateRecordingStore{memoryStore: newMemoryStore()}
	buildReadySnapshot(t, store.memoryStore)
	workflow := newBuildWorkflowFake()
	catalog := &buildCatalogFake{revision: 7}
	config := buildTestConfig(workflow, catalog)
	service := newBuildStateRecordingService(t, store, config)
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	workflow.workflow = platform.Workflow{State: "running", Result: buildRootEnvelope(job.ID, job.InputDigest)}
	prerendering, err := service.GetBuild(ctx, job.ID)
	if err != nil || prerendering.State != buildStatePrerender || prerendering.ArtifactManifestFileID != "" {
		t.Fatalf("root reconciliation = %#v, %v", prerendering, err)
	}
	if prerendering.State == buildStateReady {
		t.Fatal("build became ready before a valid child result")
	}

	workflow.taskResult = buildValidTaskResult(job.InputDigest)
	ready, err := service.GetBuild(ctx, job.ID)
	if err != nil {
		t.Fatalf("valid child result reconciliation: %v", err)
	}
	if ready.State != buildStateReady || ready.ArtifactManifestFileID != buildManifestFileID || ready.ErrorCode != "" {
		t.Fatalf("ready build = %#v", ready)
	}
	if workflow.taskCalls != 1 {
		t.Fatalf("child result reads = %d, want 1", workflow.taskCalls)
	}
	record, payload := buildRecordForJob(t, store.memoryStore, job.ID)
	if string(payload["artifact_manifest_file_id"]) != `"`+buildManifestFileID+`"` || string(payload["state"]) != `"`+buildStateReady+`"` || string(payload["error_code"]) != `""` {
		t.Fatalf("ready record = %#v", payload)
	}
	if buildIndex(t, record)["state"] != buildStateReady {
		t.Fatalf("ready state was not indexed: %#v", record)
	}
	wantStates := []string{buildStateQueued, buildStateResolving, buildStatePrerender, "packaging", "verifying", buildStateReady}
	if !reflect.DeepEqual(store.states, wantStates) {
		t.Fatalf("build transitions = %#v, want %#v", store.states, wantStates)
	}

	stable, err := service.GetBuild(ctx, job.ID)
	if err != nil || !reflect.DeepEqual(stable, ready) {
		t.Fatalf("stable ready build = %#v, %v; first=%#v", stable, err, ready)
	}
	if workflow.taskCalls != 1 {
		t.Fatalf("ready reconciliation reread the child result: %d", workflow.taskCalls)
	}
}

func TestWebsiteBuildWorkflowResolvesPrerenderEmissionKey(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, &buildCatalogFake{revision: 7}))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	emissionKey := "prerender:" + job.ID
	workflow.workflow = platform.Workflow{State: "running", Result: buildRootEnvelopeByEmission(job.ID, job.InputDigest, emissionKey)}
	workflow.taskResult = buildValidTaskResult(job.InputDigest)

	prerendering, err := service.GetBuild(ctx, job.ID)
	if err != nil || prerendering.State != buildStatePrerender {
		t.Fatalf("emission-key root reconciliation = %#v, %v", prerendering, err)
	}
	ready, err := service.GetBuild(ctx, job.ID)
	if err != nil {
		t.Fatalf("emission-key reconciliation: %v", err)
	}
	if ready.State != buildStateReady || ready.ArtifactManifestFileID != buildManifestFileID {
		t.Fatalf("emission-key build = %#v", ready)
	}
	if workflow.resolveCalls != 1 || workflow.taskCalls != 1 {
		t.Fatalf("resolution/read calls = %d/%d, want 1/1", workflow.resolveCalls, workflow.taskCalls)
	}
	_, payload := buildRecordForJob(t, store, job.ID)
	if string(payload["prerender_task_id"]) != `"`+buildPrerenderText+`"` {
		t.Fatalf("resolved task identity was not pinned: %#v", payload)
	}

	stable, err := service.GetBuild(ctx, job.ID)
	if err != nil || stable.State != buildStateReady || workflow.resolveCalls != 1 {
		t.Fatalf("stable emission-key build = %#v, %v; resolutions=%d", stable, err, workflow.resolveCalls)
	}
}

func TestWebsiteBuildWorkflowFailsWhenPrerenderEmissionCannotBeResolved(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	workflow.resolvedError = platform.ErrTaskMissing
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, &buildCatalogFake{revision: 7}))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	workflow.workflow = platform.Workflow{State: "succeeded", Result: buildRootEnvelopeByEmission(job.ID, job.InputDigest, "prerender:"+job.ID)}

	failed, err := service.GetBuild(ctx, job.ID)
	if err != nil {
		t.Fatalf("unresolvable emission reconciliation: %v", err)
	}
	if failed.State != buildStateFailed || failed.ErrorCode != "task_result_missing" {
		t.Fatalf("unresolvable emission build = %#v", failed)
	}
	if workflow.taskCalls != 0 {
		t.Fatalf("child result was read after failed resolution: %d", workflow.taskCalls)
	}
}

func TestWebsiteBuildWaitsForRenderTask(t *testing.T) {
	store := newMemoryStore()
	buildReadySnapshot(t, store)
	workflow := newBuildWorkflowFake()
	service := newService(t, store, platform.AccessLevelWrite, buildTestConfig(workflow, &buildCatalogFake{revision: 7}))
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	job, err := service.BuildSnapshot(ctx, buildCreateRequest())
	if err != nil {
		t.Fatal(err)
	}
	workflow.workflow = platform.Workflow{State: "running", Result: buildRootEnvelope(job.ID, job.InputDigest)}
	if _, err := service.GetBuild(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"queued", "running"} {
		workflow.taskResult = buildValidTaskResult(job.InputDigest)
		workflow.taskResult.State = state
		workflow.taskResult.Result = nil
		current, err := service.GetBuild(ctx, job.ID)
		if err != nil || current.State != buildStatePrerender || current.ErrorCode != "" || current.ArtifactManifestFileID != "" {
			t.Fatalf("%s task changed build: %#v %v", state, current, err)
		}
	}
	workflow.taskResult = buildValidTaskResult(job.InputDigest)
	ready, err := service.GetBuild(ctx, job.ID)
	if err != nil || ready.State != buildStateReady {
		t.Fatalf("completed task: %#v %v", ready, err)
	}
}
