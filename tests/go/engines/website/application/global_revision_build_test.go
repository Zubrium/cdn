package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/google/uuid"
)

// Core assigns revisions from a database-wide sequence. A build record's next
// revision therefore cannot be derived from its previous revision; every CAS
// must use the revision Core actually returned.
type globalRevisionBuildStore struct {
	records      map[recorddata.RecordKey]recorddata.Record
	nextRevision int64
}

func (s *globalRevisionBuildStore) Get(_ context.Context, key recorddata.RecordKey) (recorddata.Record, error) {
	record, ok := s.records[key]
	if !ok {
		return recorddata.Record{}, recorddata.ErrRecordNotFound
	}
	return record, nil
}

func (s *globalRevisionBuildStore) List(context.Context, string, string, string, string, []recorddata.RecordSelector, int) ([]recorddata.RecordKey, []recorddata.Record, string, error) {
	return nil, nil, "", nil
}

func (s *globalRevisionBuildStore) Batch(_ context.Context, mutations []recorddata.RecordMutation) error {
	for _, mutation := range mutations {
		current := s.records[mutation.Key]
		if current.Revision != mutation.ExpectedRevision {
			return recorddata.ErrRecordConflict
		}
	}
	for _, mutation := range mutations {
		s.nextRevision++
		s.records[mutation.Key] = recorddata.Record{
			Payload:        append(json.RawMessage(nil), mutation.Value.Payload...),
			PayloadVersion: mutation.Value.PayloadVersion,
			IndexData:      append(json.RawMessage(nil), mutation.Value.IndexData...),
			Revision:       s.nextRevision,
		}
	}
	return nil
}

func (s *globalRevisionBuildStore) MaxPageSize() int     { return 100 }
func (s *globalRevisionBuildStore) MaxBatchSize() int    { return 100 }
func (s *globalRevisionBuildStore) MaxPayloadBytes() int { return 1 << 20 }

func TestAdvanceBuildUsesCoreIssuedRevisionBetweenTransitions(t *testing.T) {
	buildID := "22222222-2222-4222-8222-222222222222"
	key := websiterepo.BuildKey(buildID)
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{}, nextRevision: 20}
	shellDigest, err := documentshell.Digest(documentshell.Standard())
	if err != nil {
		t.Fatal(err)
	}
	trusted := prerendercontract.TrustedInput{
		Version: prerendercontract.TrustedInputVersion, SnapshotID: buildID, SnapshotRevision: 1,
		SnapshotDigest: strings.Repeat("a", 64), SystemModelRevision: 1, SystemModelDigest: strings.Repeat("b", 64),
		Locale: "en-US", LocaleCatalogRevision: 1, ContentPublicationRevision: 1,
		DocumentShellRevision: 0, DocumentShellDigest: shellDigest,
		LocaleSelectionDigest: strings.Repeat("c", 64), ContentDataDigest: strings.Repeat("9", 64), FeaturePackageDigest: strings.Repeat("d", 64),
		DependencyLockDigest: strings.Repeat("e", 64), RuntimeABI: prerendercontract.RuntimeABI,
		RuntimeAPIVersion: prerendercontract.RuntimeAPIVersion, RouteID: "11111111-1111-4111-8111-111111111111",
		RoutePath: "/", RouteRevision: 1,
	}
	inputDigest, err := prerendercontract.InputDigest(trusted)
	if err != nil {
		t.Fatal(err)
	}
	initial := buildRecord{ID: buildID, SnapshotID: buildID, State: buildStateQueued, Locale: "en-US", InputDigest: inputDigest, TrustedInput: trusted}
	payload, index, err := buildModuleDataValue(initial, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Other module records have already consumed revisions 8..20 since this
	// build record was written; Core will issue 21 on the next CAS.
	store.records[key] = recorddata.Record{Payload: payload, PayloadVersion: 1, IndexData: index, Revision: 7}

	service := &Service{store: store}
	current := buildState{record: initial, key: key, revision: 7}
	current, err = service.advanceBuild(context.Background(), current, buildStateResolving, nil)
	if err != nil {
		t.Fatalf("first transition: %v", err)
	}
	current, err = service.advanceBuild(context.Background(), current, buildStatePrerender, nil)
	if err != nil {
		t.Fatalf("second transition after a global-revision CAS: %v", err)
	}
	if current.record.State != buildStatePrerender {
		t.Fatalf("state = %q, want %q", current.record.State, buildStatePrerender)
	}
}

func TestLoadBuildStateRejectsLegacyRecordWithoutPinnedRouteIdentity(t *testing.T) {
	buildID := "22222222-2222-4222-8222-222222222222"
	legacy := buildRecord{ID: buildID, SnapshotID: buildID, State: buildStateQueued, Locale: "en-US", InputDigest: strings.Repeat("a", 64)}
	payload, index, err := buildModuleDataValue(legacy, 1)
	if err != nil {
		t.Fatal(err)
	}
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{
		websiterepo.BuildKey(buildID): {Payload: payload, PayloadVersion: 1, IndexData: index, Revision: 7},
	}}
	service := &Service{store: store}
	if _, err := service.loadBuildState(context.Background(), buildID); !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("legacy build without a pinned route = %v, want unavailable", err)
	}
}

type fixedContentBuildProjection struct{ revision int64 }

func (f fixedContentBuildProjection) ResolveContentBuildProjection(context.Context, string, string) (ContentBuildProjection, error) {
	return ContentBuildProjection{PublicationRevision: f.revision, SelectionDigest: strings.Repeat("c", 64),
		ContentDigest: strings.Repeat("9", 64), Records: []recorddata.PublishedContentRecord{}, Selections: []recorddata.PublishedContentSelection{}}, nil
}

type fixedBuildRouteProjection struct{ route BuildRouteProjection }

func (f fixedBuildRouteProjection) ResolveBuildRouteProjection(_ context.Context, routeID string) (BuildRouteProjection, error) {
	if routeID != f.route.ID {
		return BuildRouteProjection{}, websiteapi.ErrNotFound
	}
	return f.route, nil
}

type currentOnlyProjection struct{}

func (currentOnlyProjection) ResolveContentBuildProjection(context.Context, string, string) (ContentBuildProjection, error) {
	return ContentBuildProjection{PublicationRevision: 1, SelectionDigest: strings.Repeat("c", 64),
		ContentDigest: strings.Repeat("9", 64), Records: []recorddata.PublishedContentRecord{}, Selections: []recorddata.PublishedContentSelection{}}, nil
}

func (f fixedContentBuildProjection) ResolveContentBuildProjectionPinned(ctx context.Context, snapshot, locale string, _ int64) (ContentBuildProjection, error) {
	return f.ResolveContentBuildProjection(ctx, snapshot, locale)
}

func TestModuleBuildInputResolverRejectsStalePinnedContentRevision(t *testing.T) {
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{}, nextRevision: 20}
	dataModel := json.RawMessage(`{"entities":[],"formatVersion":1}`)
	model := websiteapi.ContentModel{Version: websiteapi.ContentProjectionVersion, ModelRevision: 1, DataModel: dataModel}
	digest, err := contentModelDigest(model)
	if err != nil {
		t.Fatal(err)
	}
	model.Digest = digest
	payload, err := json.Marshal(contentModelRecord{DataModel: dataModel, Digest: digest})
	if err != nil {
		t.Fatal(err)
	}
	index, err := json.Marshal(map[string]any{"record_type": "content_model", "revision": 1, "digest": digest})
	if err != nil {
		t.Fatal(err)
	}
	store.records[contentModelKey()] = recorddata.Record{Payload: payload, PayloadVersion: 1, IndexData: index, Revision: 21}

	featureID, featureVersion := "feature", "1.0.0"
	featureFileID := "55555555-5555-4555-8555-555555555555"
	featureManifest := []byte(`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"feature","name":"Feature","version":"1.0.0","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	feature := featureVersionRecord{RecordType: "feature_version", FeatureID: featureID, Version: featureVersion,
		Manifest: featureManifest, FileSetID: "66666666-6666-4666-8666-666666666666", Files: map[string]string{"entry.mjs": featureFileID},
		Digest: strings.Repeat("b", 64), ArtifactSize: int64(len(featureManifest)), State: importStateReady, CreatedAt: time.Unix(1, 0).UTC()}
	featurePayload, err := json.Marshal(feature)
	if err != nil {
		t.Fatal(err)
	}
	featureIndex, err := json.Marshal(map[string]any{"record_type": "feature_version", "feature_id": featureID, "version": featureVersion, "state": importStateReady})
	if err != nil {
		t.Fatal(err)
	}
	store.records[websiterepo.FeatureVersionKey(featureID, featureVersion)] = recorddata.Record{Payload: featurePayload, PayloadVersion: 1, IndexData: featureIndex, Revision: 22}

	routeID := "44444444-4444-4444-8444-444444444444"
	routes := fixedBuildRouteProjection{route: BuildRouteProjection{ID: routeID, Path: "/catalog/item", Revision: 7, State: "active"}}
	resolver, err := NewModuleBuildInputResolver(store, fixedContentBuildProjection{revision: 1}, routes, "sha256:"+strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	snapshot := websiteapi.Snapshot{
		ID: "33333333-3333-4333-8333-333333333333", PageID: "11111111-1111-4111-8111-111111111111",
		Revision: 1, Digest: strings.Repeat("e", 64), State: "ready",
		FeaturePins:    map[string]string{featureID: featureVersion},
		DependencyLock: []recorddata.AdminWebsiteFeatureDependencyLockEntry{},
		Payload:        &websiteapi.SnapshotPayload{Config: json.RawMessage(`{"formatVersion":1}`), Metadata: json.RawMessage(`{}`)},
	}
	if _, err := resolver.ResolveBuildInputPinned(context.Background(), snapshot, routeID, "en-US", 1, 2); err == nil {
		t.Fatal("build input accepted a Content projection from revision 1 while revision 2 was pinned")
	}
	if _, err := resolver.ResolveBuildInputPinned(context.Background(), snapshot, routeID, "en-US", 1, 1); err != nil {
		t.Fatalf("matching pinned revision was rejected: %v", err)
	}
	currentOnly, err := NewModuleBuildInputResolver(store, currentOnlyProjection{}, routes, "sha256:"+strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := currentOnly.ResolveBuildInputPinned(context.Background(), snapshot, routeID, "en-US", 1, 1); err == nil {
		t.Fatal("pinned build accepted a resolver that only supports current content")
	}
}

type recoverBuildWorkflow struct {
	requests []platform.WorkflowStartRequest
	fail     bool
}

func (f *recoverBuildWorkflow) Start(_ context.Context, request platform.WorkflowStartRequest) (platform.WorkflowReceipt, error) {
	f.requests = append(f.requests, request)
	if f.fail {
		return platform.WorkflowReceipt{}, errors.New("lost acknowledgement")
	}
	return platform.WorkflowReceipt{WorkflowID: uuid.MustParse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"), RootTaskID: uuid.MustParse("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")}, nil
}
func (*recoverBuildWorkflow) Get(context.Context, uuid.UUID) (platform.Workflow, error) {
	return platform.Workflow{}, nil
}
func (*recoverBuildWorkflow) GetTaskResult(context.Context, uuid.UUID, uuid.UUID) (platform.TaskResult, error) {
	return platform.TaskResult{}, nil
}
func (*recoverBuildWorkflow) ResolveTaskID(context.Context, uuid.UUID, string) (uuid.UUID, error) {
	return uuid.Nil, nil
}

func TestQueuedBuildRecoversLostWorkflowAcknowledgement(t *testing.T) {
	id := "22222222-2222-4222-8222-222222222222"
	shellDigest, err := documentshell.Digest(documentshell.Standard())
	if err != nil {
		t.Fatal(err)
	}
	input := prerendercontract.TrustedInput{Version: prerendercontract.TrustedInputVersion, SnapshotID: id, SnapshotRevision: 1,
		SnapshotDigest: strings.Repeat("a", 64), SystemModelRevision: 1, SystemModelDigest: strings.Repeat("b", 64),
		Locale: "en-US", LocaleCatalogRevision: 1, DocumentShellRevision: 0, DocumentShellDigest: shellDigest,
		RuntimeABI: prerendercontract.RuntimeABI, RuntimeAPIVersion: prerendercontract.RuntimeAPIVersion,
		RouteID: "11111111-1111-4111-8111-111111111111", RoutePath: "/catalog/item", RouteRevision: 1}
	manifest := json.RawMessage(`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	input.FeaturePackageDigest, input.DependencyLockDigest = buildPlanFeatureDigests(manifest, "33333333-3333-4333-8333-333333333333")
	input.LocaleSelectionDigest, _ = recorddata.ContentSelectionDigest([]recorddata.PublishedContentSelection{})
	input.ContentDataDigest, _ = recorddata.ContentDataDigest([]recorddata.PublishedContentRecord{}, []recorddata.PublishedContentSelection{})
	digest, err := prerendercontract.InputDigest(input)
	if err != nil {
		t.Fatal(err)
	}
	planJSON, err := prerendercontract.MarshalPlan(validBuildPlanForTest(input))
	if err != nil {
		t.Fatal(err)
	}
	record := buildRecord{ID: id, SnapshotID: id, Locale: input.Locale, State: buildStateQueued, InputDigest: digest, TrustedInput: input,
		Plan: planJSON, PlanDigest: prerendercontract.HexDigest(planJSON)}
	payload, index, err := buildModuleDataValue(record, 1)
	if err != nil {
		t.Fatal(err)
	}
	key := websiterepo.BuildKey(id)
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{key: {Payload: payload, IndexData: index, PayloadVersion: 1, Revision: 7}}, nextRevision: 20}
	workflow := &recoverBuildWorkflow{fail: true}
	service := &Service{store: store, config: Config{BuildWorkflow: workflow, BuildOperationID: "build", BuildContractVersion: 1}}
	snapshot := websiteapi.Snapshot{ID: id, State: "ready", Digest: input.SnapshotDigest, Revision: 1, DependencyLock: []recorddata.AdminWebsiteFeatureDependencyLockEntry{}, Payload: &websiteapi.SnapshotPayload{Config: json.RawMessage(`{"format_version":1,"pages":[{"id":"page-1","name":"Catalog","placements":[]}]}`)}}
	state, err := service.loadBuildState(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.startQueuedBuild(context.Background(), state, snapshot); err == nil {
		t.Fatal("lost acknowledgement was accepted")
	}
	state, err = service.loadBuildState(context.Background(), id)
	if err != nil || state.record.State != buildStateQueued {
		t.Fatalf("queued state lost: %+v %v", state.record, err)
	}
	workflow.fail = false
	job, err := service.startQueuedBuild(context.Background(), state, snapshot)
	if err != nil || job.State != buildStateResolving {
		t.Fatalf("recovery = %+v %v", job, err)
	}
	if len(workflow.requests) != 2 || workflow.requests[0].IdempotencyKey != workflow.requests[1].IdempotencyKey || string(workflow.requests[0].Payload) != string(workflow.requests[1].Payload) {
		t.Fatalf("recovery changed workflow start: %+v", workflow.requests)
	}
}
