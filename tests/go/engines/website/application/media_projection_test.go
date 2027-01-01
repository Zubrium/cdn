package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	"github.com/google/uuid"
)

func TestProjectFeatureMediaUsesPrimaryURLAndPlacementVariants(t *testing.T) {
	profile := map[string]any{
		"accept": "raster-image",
		"renditions": []any{
			map[string]any{"name": "card", "width": float64(640), "height": float64(480), "fit": "cover"},
			map[string]any{"name": "detail", "width": float64(1600), "height": float64(1200), "fit": "contain"},
		},
	}
	register := func(sourceID string, got mediaprofile.Profile) (map[string]string, error) {
		if sourceID != "source-core-id" || !reflect.DeepEqual(got, mediaprofile.Profile{
			Accept: "raster-image", Renditions: []mediaprofile.Rendition{
				{Name: "card", Width: 640, Height: 480, Fit: "cover"},
				{Name: "detail", Width: 1600, Height: 1200, Fit: "contain"},
			},
		}) {
			t.Fatalf("media resolver got source %q profile %#v", sourceID, got)
		}
		return map[string]string{"card": "/catalog/media/card.webp", "detail": "/catalog/media/detail.webp"}, nil
	}

	arguments := map[string]any{"hero": "source-core-id"}
	argumentSchema := map[string]any{"type": "object", "properties": map[string]any{
		"hero": map[string]any{"type": "string", "format": "media", "x-media": profile},
	}}
	gotArguments, argumentVariants, err := projectMediaArguments(arguments, argumentSchema, register)
	if err != nil {
		t.Fatal(err)
	}
	if gotArguments["hero"] != "/catalog/media/card.webp" || !reflect.DeepEqual(argumentVariants, map[string]map[string]string{
		"/catalog/media/card.webp": {"card": "/catalog/media/card.webp", "detail": "/catalog/media/detail.webp"},
	}) {
		t.Fatalf("argument projection = %#v variants %#v", gotArguments, argumentVariants)
	}

	dataInputs := []json.RawMessage{json.RawMessage(`{"key":"hero","kind":"record","fields":[{"path":"/image","type":"media","profile":{"x-media":{"accept":"raster-image","renditions":[{"name":"card","width":640,"height":480,"fit":"cover"},{"name":"detail","width":1600,"height":1200,"fit":"contain"}]}}}]}`)}
	content := map[string]any{"hero": map[string]any{"image": "source-core-id"}}
	gotContent, contentVariants, err := projectMediaDataInputs(content, dataInputs, register)
	if err != nil {
		t.Fatal(err)
	}
	hero := gotContent["hero"].(map[string]any)
	if hero["image"] != "/catalog/media/card.webp" || !reflect.DeepEqual(contentVariants, argumentVariants) {
		t.Fatalf("content projection = %#v variants %#v", gotContent, contentVariants)
	}
}

func TestResolvePreparedMediaRequiresExactImmutableReceipt(t *testing.T) {
	ctx := context.WithValue(context.Background(), actorContextKey{}, actor{session: platform.Session{Credential: "media-build"}})
	const sourceID = "11111111-1111-4111-8111-111111111111"
	const outputID = "22222222-2222-4222-8222-222222222222"
	profile := mediaprofile.Profile{Accept: "raster-image", Renditions: []mediaprofile.Rendition{{Name: "card", Width: 640, Height: 480, Fit: "cover"}}}
	profileDigest, err := mediaprofile.Digest(profile, "processor-v1")
	if err != nil {
		t.Fatal(err)
	}
	source := platform.File{ID: sourceID, ContentType: "image/jpeg", SHA256: strings.Repeat("a", 64), Size: 128}
	output := platform.File{ID: outputID, ContentType: "image/webp", SHA256: strings.Repeat("b", 64), Size: 64}
	prepared := mediaPreparedRecord{RecordType: "media_prepared", SourceFileID: sourceID, SourceSHA256: source.SHA256,
		ProfileDigest: profileDigest, ProcessorVersion: "processor-v1", Outputs: map[string]mediaOutputRecord{
			"card": {FileID: outputID, Checksum: output.SHA256, ContentType: output.ContentType, Size: output.Size},
		}}
	payload, index, err := mediaPreparedDataValue(prepared)
	if err != nil {
		t.Fatal(err)
	}
	key, err := mediaPreparedKey(sourceID, source.SHA256, profileDigest, "processor-v1")
	if err != nil {
		t.Fatal(err)
	}
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{
		key: {Payload: payload, PayloadVersion: mediaPayloadVersion, IndexData: index, Revision: 1},
	}}
	files := buildPlanTestFiles{files: map[string]platform.File{sourceID: source, outputID: output}}
	resolver := &ModuleBuildPlanResolver{store: store, files: files, mediaProcessorVersion: "processor-v1"}
	added := map[string]prerenderAssetForTest{}
	paths, err := resolver.resolvePreparedMedia(ctx, sourceID, profile, func(file platform.File, path, contentType string) (string, error) {
		added[file.ID] = prerenderAssetForTest{path: path, coreType: file.ContentType, publicType: contentType}
		return path, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if paths["card"] == "" || strings.Contains(paths["card"], sourceID) ||
		added[outputID].publicType != "image/webp" || !strings.HasPrefix(added[outputID].path, "media/") {
		t.Fatalf("unsafe or missing prepared asset projection: paths=%#v asset=%#v", paths, added[outputID])
	}
	replayed, err := resolver.resolvePreparedMedia(ctx, sourceID, profile, func(file platform.File, path, contentType string) (string, error) {
		return path, nil
	})
	if err != nil || !reflect.DeepEqual(replayed, paths) {
		t.Fatalf("stable receipt replay = %#v, %v; want %#v", replayed, err, paths)
	}

	badResolver := &ModuleBuildPlanResolver{store: &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{}},
		files: files, mediaProcessorVersion: "processor-v1"}
	if _, err := badResolver.resolvePreparedMedia(ctx, sourceID, profile, func(platform.File, string, string) (string, error) {
		t.Fatal("used the source file as a fallback")
		return "", nil
	}); err == nil {
		t.Fatal("build succeeded without a prepared receipt")
	}
}

func TestMediaWorkflowPayloadIsStableAcrossJSONBProfileCanonicalization(t *testing.T) {
	first := queuedMediaJobForTest("33333333-3333-4333-8333-333333333333")
	first.Profile = json.RawMessage(`{"accept":"raster-image","renditions":[{"name":"card","width":640,"height":480,"fit":"cover"}]}`)
	second := first
	second.Profile = json.RawMessage(`{"renditions":[{"fit":"cover","height":480,"width":640,"name":"card"}],"accept":"raster-image"}`)
	firstPayload, err := mediaWorkflowPayloadForRecord(first)
	if err != nil {
		t.Fatal(err)
	}
	secondPayload, err := mediaWorkflowPayloadForRecord(second)
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, err := json.Marshal(firstPayload)
	if err != nil {
		t.Fatal(err)
	}
	secondJSON, err := json.Marshal(secondPayload)
	if err != nil {
		t.Fatal(err)
	}
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("equivalent persisted profiles produced different Coordinator payloads: %s vs %s", firstJSON, secondJSON)
	}
}

type prerenderAssetForTest struct{ path, coreType, publicType string }

func TestWebsiteMediaRecoveryAcceptance(t *testing.T) {
	t.Run("WEB-034", func(t *testing.T) {
		testGetMediaJobRecoversCoordinatorStartAfterLostAcknowledgement(t)
	})
	t.Run("WEB-042", func(t *testing.T) {
		testGetMediaJobUsesRootTaskResultBeforeWorkflowFinalizerCompletes(t)
	})
}

func testGetMediaJobRecoversCoordinatorStartAfterLostAcknowledgement(t *testing.T) {
	const jobID = "33333333-3333-4333-8333-333333333333"
	job := queuedMediaJobForTest(jobID)
	payload, index, err := mediaModuleDataValue(job, 1)
	if err != nil {
		t.Fatal(err)
	}
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{
		websiterepo.MediaJobKey(jobID): {Payload: payload, PayloadVersion: mediaPayloadVersion, IndexData: index, Revision: 7},
	}, nextRevision: 20}
	workflow := &recoveringMediaWorkflow{loseFirstStartAck: true}
	service := mediaWorkflowTestService(store, workflow)
	ctx := mediaReadContext()

	first, err := service.GetMediaJob(ctx, jobID)
	if err != nil || first.State != mediaStateQueued {
		t.Fatalf("first recovery poll = %#v, %v; want queued while Coordinator start reply is lost", first, err)
	}
	stored, err := service.loadMediaState(ctx, jobID)
	if err != nil || stored.record.State != mediaStateQueued || stored.record.WorkflowID != "" {
		t.Fatalf("lost start acknowledgement mutated durable job: %#v, %v", stored.record, err)
	}

	second, err := service.GetMediaJob(ctx, jobID)
	if err != nil || second.State != mediaStateRunning {
		t.Fatalf("second recovery poll = %#v, %v; want running after idempotent Start replay", second, err)
	}
	if len(workflow.startRequests) != 2 {
		t.Fatalf("Coordinator Start called %d times, want 2", len(workflow.startRequests))
	}
	firstRequest, secondRequest := workflow.startRequests[0], workflow.startRequests[1]
	if firstRequest.IdempotencyKey != "media/"+jobID || secondRequest.IdempotencyKey != firstRequest.IdempotencyKey ||
		string(firstRequest.Payload) != string(secondRequest.Payload) || firstRequest.OperationID != "derivative" || firstRequest.ContractVersion != 1 {
		t.Fatalf("Start replay changed durable request identity: first=%#v second=%#v", firstRequest, secondRequest)
	}
	var recovered mediaWorkflowPayload
	if err := json.Unmarshal(secondRequest.Payload, &recovered); err != nil {
		t.Fatal(err)
	}
	if recovered.JobID != jobID || recovered.FeatureKey != job.FeatureID || recovered.FeatureVersion != job.Version ||
		recovered.InputDigest != job.Fingerprint || recovered.SourceFileID != job.SourceFileID {
		t.Fatalf("recovered payload lost persisted job identity: %#v", recovered)
	}
	stored, err = service.loadMediaState(ctx, jobID)
	if err != nil || stored.record.State != mediaStateRunning || stored.record.WorkflowID != workflowIDForTest.String() ||
		stored.record.RootTaskID != rootTaskIDForTest.String() {
		t.Fatalf("recovered receipt was not durably recorded: %#v, %v", stored.record, err)
	}
}

func TestGetMediaJobDoesNotFailJobOnTransientCoordinatorRead(t *testing.T) {
	const jobID = "44444444-4444-4444-8444-444444444444"
	job := queuedMediaJobForTest(jobID)
	job.State = mediaStateRunning
	job.WorkflowID = workflowIDForTest.String()
	job.RootTaskID = rootTaskIDForTest.String()
	payload, index, err := mediaModuleDataValue(job, 1)
	if err != nil {
		t.Fatal(err)
	}
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{
		websiterepo.MediaJobKey(jobID): {Payload: payload, PayloadVersion: mediaPayloadVersion, IndexData: index, Revision: 7},
	}, nextRevision: 20}
	workflow := &recoveringMediaWorkflow{getError: errors.New("temporary coordinator outage")}
	service := mediaWorkflowTestService(store, workflow)

	_, err = service.GetMediaJob(mediaReadContext(), jobID)
	if !errors.Is(err, websiteapi.ErrUnavailable) {
		t.Fatalf("transient coordinator read error = %v, want unavailable", err)
	}
	stored, loadErr := service.loadMediaState(context.Background(), jobID)
	if loadErr != nil || stored.record.State != mediaStateRunning || stored.record.ErrorCode != "" || stored.record.Revision != 7 {
		t.Fatalf("transient coordinator read changed durable job: %#v, %v", stored.record, loadErr)
	}
}

func TestGetMediaJobUsesRootTaskResultBeforeWorkflowFinalizerCompletes(t *testing.T) {
	testGetMediaJobUsesRootTaskResultBeforeWorkflowFinalizerCompletes(t)
}

func testGetMediaJobUsesRootTaskResultBeforeWorkflowFinalizerCompletes(t *testing.T) {
	const jobID = "55555555-5555-4555-8555-555555555555"
	const outputID = "66666666-6666-4666-8666-666666666666"
	const outputTaskID = "77777777-7777-4777-8777-777777777777"
	job := queuedMediaJobForTest(jobID)
	job.State = mediaStateRunning
	job.WorkflowID = workflowIDForTest.String()
	job.RootTaskID = rootTaskIDForTest.String()
	job.Revision = 7
	jobPayload, jobIndex, err := mediaModuleDataValue(job, job.Revision)
	if err != nil {
		t.Fatal(err)
	}
	store := &globalRevisionBuildStore{records: map[recorddata.RecordKey]recorddata.Record{
		websiterepo.MediaJobKey(jobID): {Payload: jobPayload, PayloadVersion: mediaPayloadVersion, IndexData: jobIndex, Revision: 7},
	}, nextRevision: 20}

	rootResult, err := json.Marshal(mediaRootResult{
		Format: mediaRootFormat, JobID: job.ID, ProfileDigest: job.ProfileDigest,
		ProcessorVersion: job.ProcessorVersion, InputDigest: job.Fingerprint,
		OutputNames: []string{"card"}, EmissionKeys: map[string]string{"card": "output/card"},
	})
	if err != nil {
		t.Fatal(err)
	}
	workerResult, err := json.Marshal(mediaprofile.WorkResult{
		Version: mediaprofile.WorkContractVersion, Ready: true, OutputName: "card", FileID: outputID,
		Checksum: strings.Repeat("d", 64), ContentType: "image/webp", Size: 64,
		ProfileDigest: job.ProfileDigest, ProcessorVersion: job.ProcessorVersion, Fingerprint: job.Fingerprint,
	})
	if err != nil {
		t.Fatal(err)
	}
	workflow := &recoveringMediaWorkflow{
		getState:        "running",
		workflowResult:  json.RawMessage(`null`),
		emissionTaskIDs: map[string]uuid.UUID{"output/card": uuid.MustParse(outputTaskID)},
		taskResults: map[uuid.UUID]platform.TaskResult{
			rootTaskIDForTest: {WorkflowID: workflowIDForTest, TaskID: rootTaskIDForTest, State: "succeeded", Result: rootResult},
			uuid.MustParse(outputTaskID): {WorkflowID: workflowIDForTest, TaskID: uuid.MustParse(outputTaskID), State: "succeeded", Result: workerResult,
				Operation: &platform.OperationRef{ClassID: mediaWorkerComponent, ID: mediaWorkerOperation, Version: mediaprofile.WorkContractVersion}},
		},
	}
	source := platform.File{ID: job.SourceFileID, ContentType: "image/jpeg", SHA256: job.SourceSHA256, Size: 128}
	output := platform.File{ID: outputID, ContentType: "image/webp", SHA256: strings.Repeat("d", 64), Size: 64}
	service := mediaWorkflowTestService(store, workflow)
	service.config.MediaFiles = mediaWorkflowTestFiles{files: map[string]platform.File{source.ID: source, output.ID: output}}

	got, err := service.GetMediaJob(mediaReadContext(), jobID)
	if err != nil || got.State != mediaStateReady || got.Outputs["card"] != outputID {
		stored, _ := service.loadMediaState(context.Background(), jobID)
		t.Fatalf("media job while finalizer waits = %#v, %v; stored tasks=%#v, result reads=%#v; want ready with verified output",
			got, err, stored.record.TaskIDs, workflow.taskResultReads)
	}
	stored, err := service.loadMediaState(context.Background(), jobID)
	if err != nil || stored.record.State != mediaStateReady || stored.record.ReadyOutputs["card"].FileID != outputID {
		t.Fatalf("verified output was not durably published before workflow completion: %#v, %v", stored.record, err)
	}
}

var (
	workflowIDForTest = uuid.MustParse("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")
	rootTaskIDForTest = uuid.MustParse("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")
)

func queuedMediaJobForTest(jobID string) mediaJobRecord {
	return mediaJobRecord{
		ID: jobID, FieldPath: "/hero/image", SourceFileID: "11111111-1111-4111-8111-111111111111",
		SourceSHA256: strings.Repeat("a", 64), FeatureID: "feature.hero", Version: "1.0.0",
		ProfileDigest: strings.Repeat("b", 64), ProcessorVersion: "processor-v1",
		Profile: json.RawMessage(`{"accept":"raster-image","renditions":[{"name":"card","width":640,"height":480,"fit":"cover"}]}`),
		Outputs: []string{"card"}, Fingerprint: strings.Repeat("c", 64), State: mediaStateQueued,
		Revision: 1, CreatedAt: time.Unix(1, 0).UTC(), UpdatedAt: time.Unix(1, 0).UTC(),
	}
}

func mediaReadContext() context.Context {
	return context.WithValue(context.Background(), actorContextKey{}, actor{session: platform.Session{Credential: "media-reader"}})
}

func mediaWorkflowTestService(store RecordStore, workflow MediaWorkflowClient) *Service {
	return &Service{config: Config{AccessGroup: "features", MediaWorkflow: workflow, MediaFiles: mediaWorkflowTestFiles{},
		MediaOperationID: "derivative", MediaContractVersion: 1, MediaProcessorVersion: "processor-v1"},
		store: store, authority: mediaWorkflowTestAuthority{level: platform.AccessLevelRead}}
}

type mediaWorkflowTestAuthority struct{ level platform.AccessLevel }

func (mediaWorkflowTestAuthority) Authenticate(context.Context, string) (platform.Session, platform.Principal, error) {
	return platform.Session{}, platform.Principal{}, errors.New("unexpected authentication")
}

func (a mediaWorkflowTestAuthority) RequireGroupLevel(_ context.Context, _ platform.Session, groups []string, minimum platform.AccessLevel) error {
	if len(groups) != 1 || groups[0] != "features" {
		return errors.New("unexpected access group")
	}
	if a.level < minimum {
		return platform.ErrForbidden
	}
	return nil
}

type recoveringMediaWorkflow struct {
	startRequests     []platform.WorkflowStartRequest
	loseFirstStartAck bool
	getError          error
	committed         bool
	getState          string
	workflowResult    json.RawMessage
	emissionTaskIDs   map[string]uuid.UUID
	taskResults       map[uuid.UUID]platform.TaskResult
	taskResultReads   []uuid.UUID
}

func (f *recoveringMediaWorkflow) Start(_ context.Context, request platform.WorkflowStartRequest) (platform.WorkflowReceipt, error) {
	f.startRequests = append(f.startRequests, request)
	if !f.committed {
		f.committed = true
		if f.loseFirstStartAck {
			return platform.WorkflowReceipt{}, errors.New("start committed but acknowledgement was lost")
		}
	}
	return platform.WorkflowReceipt{WorkflowID: workflowIDForTest, RootTaskID: rootTaskIDForTest, State: "queued"}, nil
}

func (f *recoveringMediaWorkflow) Get(_ context.Context, id uuid.UUID) (platform.Workflow, error) {
	if f.getError != nil {
		return platform.Workflow{}, f.getError
	}
	state := f.getState
	if state == "" {
		state = "queued"
	}
	return platform.Workflow{ID: id, RootTaskID: rootTaskIDForTest, State: state, Result: append(json.RawMessage(nil), f.workflowResult...)}, nil
}

func (f *recoveringMediaWorkflow) GetTaskResult(_ context.Context, _ uuid.UUID, taskID uuid.UUID) (platform.TaskResult, error) {
	f.taskResultReads = append(f.taskResultReads, taskID)
	if result, ok := f.taskResults[taskID]; ok {
		return result, nil
	}
	return platform.TaskResult{}, platform.ErrTaskMissing
}

func (f *recoveringMediaWorkflow) ResolveTaskID(_ context.Context, _ uuid.UUID, emissionKey string) (uuid.UUID, error) {
	if taskID, ok := f.emissionTaskIDs[emissionKey]; ok {
		return taskID, nil
	}
	return uuid.Nil, errors.New("unexpected task ID lookup")
}

type mediaWorkflowTestFiles struct {
	files map[string]platform.File
}

func (f mediaWorkflowTestFiles) StatFile(_ context.Context, _ platform.Session, id string) (platform.File, error) {
	if file, ok := f.files[id]; ok {
		return file, nil
	}
	return platform.File{}, errors.New("unexpected file stat")
}

func (mediaWorkflowTestFiles) ReadFile(context.Context, platform.Session, string) (io.ReadCloser, platform.File, error) {
	return nil, platform.File{}, errors.New("unexpected file read")
}

func (mediaWorkflowTestFiles) CreateFileVerified(context.Context, platform.Session, string, []string, map[string]string, string, int64, string, io.Reader) (string, error) {
	return "", errors.New("unexpected file create")
}

func (mediaWorkflowTestFiles) ListManagedFileSets(context.Context, platform.Session, string, string, string, int) ([]platform.FileSet, string, error) {
	return nil, "", errors.New("unexpected FileSet listing")
}

func (mediaWorkflowTestFiles) ListFileSet(context.Context, platform.Session, string, string, int) ([]platform.File, string, error) {
	return nil, "", errors.New("unexpected FileSet listing")
}

func TestMediaWorkerResultUsesSharedContract(t *testing.T) {
	job := queuedMediaJobForTest("55555555-5555-4555-8555-555555555555")
	taskID := uuid.MustParse("77777777-7777-4777-8777-777777777777")
	valid := mediaprofile.WorkResult{
		Version: mediaprofile.WorkContractVersion, Ready: true, OutputName: "card",
		FileID: "66666666-6666-4666-8666-666666666666", Checksum: strings.Repeat("d", 64),
		ContentType: "image/webp", Size: 64, ProfileDigest: job.ProfileDigest,
		ProcessorVersion: job.ProcessorVersion, Fingerprint: job.Fingerprint,
	}
	for _, tc := range []struct {
		name   string
		mutate func(*mediaprofile.WorkResult)
		valid  bool
	}{
		{"shared version", func(*mediaprofile.WorkResult) {}, true},
		{"incompatible version", func(r *mediaprofile.WorkResult) { r.Version++ }, false},
		{"different output", func(r *mediaprofile.WorkResult) { r.OutputName = "other" }, false},
		{"different fingerprint", func(r *mediaprofile.WorkResult) { r.Fingerprint = strings.Repeat("e", 64) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := valid
			tc.mutate(&result)
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			_, err = parseMediaWorkerResult(platform.TaskResult{
				WorkflowID: workflowIDForTest, TaskID: taskID, State: "succeeded", Result: raw,
				Operation: &platform.OperationRef{ClassID: mediaWorkerComponent, ID: mediaWorkerOperation, Version: mediaprofile.WorkContractVersion},
			}, job, "card", workflowIDForTest, taskID, 1<<20)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}
