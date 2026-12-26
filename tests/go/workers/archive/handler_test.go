package archive

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

type fakeCoreFiles struct {
	archive        []byte
	sourceID       string
	reads          int
	creates        int
	outputs        map[string]string
	files          map[string]contracts.File
	sourceDeleted  bool
	deleteTargets  []string
	deleteFailures int
	progress       *fakeProgress
	index          *fakeCoreIndex
}

func (f *fakeCoreFiles) ReadFile(_ context.Context, id string) (io.ReadCloser, contracts.File, error) {
	f.reads++
	f.sourceID = id
	digest := sha256.Sum256(f.archive)
	return io.NopCloser(bytes.NewReader(f.archive)), contracts.File{ID: id, Groups: []string{"assets"}, Revision: 1, Size: int64(len(f.archive)), SHA256: hex.EncodeToString(digest[:])}, nil
}

func (f *fakeCoreFiles) StatFile(_ context.Context, id string) (contracts.File, error) {
	if file, ok := f.files[id]; ok {
		return file, nil
	}
	return contracts.File{}, contracts.ErrFileNotFound
}

func (f *fakeCoreFiles) DeleteFile(_ context.Context, id string, expected int64) error {
	f.deleteTargets = append(f.deleteTargets, id)
	if id == "" || id != f.sourceID || expected != 1 {
		return fmt.Errorf("unexpected file deletion target")
	}
	if f.progress == nil || !f.progress.exists || f.index == nil {
		return fmt.Errorf("source deletion lacks durable archive progress")
	}
	var state importProgress
	if err := json.Unmarshal(f.progress.record.Payload, &state); err != nil || !state.OutputsVerified || state.Ready ||
		state.SourceRevision != expected || state.SourceSHA256 == "" || len(state.EntryIDs) == 0 || len(state.EntryFiles) != len(state.EntryIDs) {
		return fmt.Errorf("source deletion precedes durable output verification")
	}
	for entryPath, outputID := range state.EntryIDs {
		if _, ok := state.EntryFiles[entryPath]; !ok || f.files[outputID].ID != outputID || !f.index.members[outputID] {
			return fmt.Errorf("source deletion precedes output membership reconciliation")
		}
	}
	if f.deleteFailures > 0 {
		f.deleteFailures--
		return fmt.Errorf("temporary delete failure")
	}
	if f.sourceDeleted {
		return contracts.ErrFileNotFound
	}
	f.sourceDeleted = true
	return nil
}

func (f *fakeCoreFiles) CreateFileVerified(_ context.Context, requestKey string, groups []string, metadata map[string]string, contentType string, size int64, checksum string, body io.Reader) (string, error) {
	if f.outputs == nil {
		f.outputs = make(map[string]string)
	}
	if id := f.outputs[requestKey]; id != "" {
		return id, nil
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	if int64(len(data)) != size || hex.EncodeToString(digest[:]) != checksum {
		return "", fmt.Errorf("verified file mismatch")
	}
	f.creates++
	id := fmt.Sprintf("file-%d", f.creates)
	f.outputs[requestKey] = id
	if f.files == nil {
		f.files = make(map[string]contracts.File)
	}
	f.files[id] = contracts.File{ID: id, Groups: append([]string(nil), groups...), Metadata: metadata, ContentType: contentType, SHA256: hex.EncodeToString(digest[:]), Size: size, Revision: 1}
	return id, nil
}

func (*fakeCoreFiles) GetManagedFileSet(context.Context, string) (contracts.FileSet, error) {
	return contracts.FileSet{}, nil
}
func (*fakeCoreFiles) ListManagedFileSets(context.Context, string, string, string, int) ([]contracts.FileSet, string, error) {
	return nil, "", nil
}
func (*fakeCoreFiles) ListFileSet(context.Context, string, string, int) ([]contracts.File, string, error) {
	return nil, "", nil
}
func (*fakeCoreFiles) AddFileToManagedSet(context.Context, string, string, int64) (contracts.FileSet, error) {
	return contracts.FileSet{}, nil
}
func (*fakeCoreFiles) RemoveFileFromManagedSet(context.Context, string, string, int64) (contracts.FileSet, error) {
	return contracts.FileSet{}, nil
}

type fakeProgress struct {
	record recorddata.Record
	exists bool
}

func (f *fakeProgress) Get(context.Context, recorddata.RecordKey) (recorddata.Record, error) {
	if !f.exists {
		return recorddata.Record{}, recorddata.ErrRecordNotFound
	}
	return f.record, nil
}
func (f *fakeProgress) Put(_ context.Context, _ recorddata.RecordKey, value recorddata.RecordValue, expected int64) (recorddata.Record, error) {
	if (f.exists && expected != f.record.Revision) || (!f.exists && expected != 0) {
		return recorddata.Record{}, recorddata.ErrRecordConflict
	}
	f.record = recorddata.Record{Payload: append([]byte(nil), value.Payload...), PayloadVersion: value.PayloadVersion, Revision: expected + 1}
	f.exists = true
	return f.record, nil
}

type fakeCoreIndex struct {
	members  map[string]bool
	revision int64
}

func (f *fakeCoreIndex) GetManagedFileSet(context.Context, string) (contracts.FileSet, error) {
	if f.members == nil {
		f.members = make(map[string]bool)
	}
	return contracts.FileSet{Revision: f.revision}, nil
}
func (f *fakeCoreIndex) ListFileSet(_ context.Context, _ string, cursor string, _ int) ([]contracts.File, string, error) {
	result := make([]contracts.File, 0, len(f.members))
	for id := range f.members {
		result = append(result, contracts.File{ID: id})
	}
	return result, "", nil
}
func (f *fakeCoreIndex) AddFileToManagedSet(_ context.Context, _, id string, expected int64) (contracts.FileSet, error) {
	if f.members == nil {
		f.members = make(map[string]bool)
	}
	if expected != f.revision {
		return contracts.FileSet{}, contracts.ErrFileRevisionConflict
	}
	if !f.members[id] {
		f.members[id] = true
		f.revision++
	}
	return contracts.FileSet{Revision: f.revision}, nil
}
func (f *fakeCoreIndex) RemoveFileFromManagedSet(_ context.Context, _, id string, expected int64) (contracts.FileSet, error) {
	if expected != f.revision {
		return contracts.FileSet{}, contracts.ErrFileRevisionConflict
	}
	if f.members[id] {
		delete(f.members, id)
		f.revision++
	}
	return contracts.FileSet{Revision: f.revision}, nil
}

func testHandler(t *testing.T, files CoreFiles, archiveBytes []byte) *Handler {
	t.Helper()
	staging := filepath.Join(t.TempDir(), "archive-staging")
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	files.(*fakeCoreFiles).archive = archiveBytes
	fake := files.(*fakeCoreFiles)
	fake.progress = &fakeProgress{}
	fake.index = &fakeCoreIndex{}
	handler, err := NewHandler(files, Config{
		Limits:     Limits{MaxArchiveBytes: 4096, MaxEntries: 10, MaxEntryBytes: 1024, MaxExpandedBytes: 2048, MaxCompressionRatio: 1000},
		StagingDir: staging, TargetFileSetID: "trusted-set-1", OutputGroups: []string{"assets"}, Progress: fake.progress, Index: fake.index,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func manifestZIPFixture(t *testing.T, manifest string) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	for name, content := range map[string]string{"manifest.json": manifest, "assets/app.js": "export function render() {}"} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestHandlerValidatesThenStoresAndReconcilesIdempotently(t *testing.T) {
	manifest := `{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"origins":[]}}`
	archiveBytes := manifestZIPFixture(t, manifest)
	files := &fakeCoreFiles{}
	handler := testHandler(t, files, archiveBytes)
	request := Request{TaskID: "task-1", SourceFileID: "source-1"}
	result, err := handler.Import(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Ready || len(result.FileIDs) != 2 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if files.reads != 1 || files.creates != 2 || len(files.index.members) != 2 {
		t.Fatalf("reads=%d creates=%d memberships=%d", files.reads, files.creates, len(files.index.members))
	}
	again, err := handler.Import(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Ready || len(again.FileIDs) != 2 || files.creates != 2 {
		t.Fatalf("retry was not reconciled idempotently: result=%+v creates=%d", again, files.creates)
	}
	entries, err := os.ReadDir(handler.stagingDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging leftovers=%v err=%v", entries, err)
	}
}

func TestHandlerImportsFormatV3ProviderAndPlacementPackages(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
	}{
		{
			name:     "provider",
			manifest: `{"formatVersion":1,"kind":"provider","key":"qa-ui-kit","name":"QA UI Kit","version":"1.0.0","engineApi":"website-runtime-api/v1","apiVersion":"1.0.0","exports":["mountButton","hydrateButton"],"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`,
		},
		{
			name:     "placement with provider dependency",
			manifest: `{"formatVersion":1,"kind":"placement","key":"qa-primary-button","name":"QA Primary Button","version":"1.0.0","engineApi":"website-runtime-api/v1","dependencies":[{"featureKey":"qa-ui-kit","range":"^1.0.0","apiVersion":"1.0.0","exports":["mountButton","hydrateButton"]}],"slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := &fakeCoreFiles{}
			result, err := testHandler(t, files, manifestZIPFixture(t, tc.manifest)).Import(context.Background(), Request{
				TaskID: "task-v3-" + tc.name, SourceFileID: "source-v3",
			})
			if err != nil {
				t.Fatalf("valid format-v3 %s package failed archive import: %v", tc.name, err)
			}
			if !result.Ready || len(result.FileIDs) != 2 || files.creates != 2 {
				t.Fatalf("format-v3 %s package was not fully imported: result=%+v created=%d", tc.name, result, files.creates)
			}
		})
	}
}

func TestHandlerResumesSourceCleanupWithoutRereadingArchive(t *testing.T) {
	manifest := `{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"origins":[]}}`
	files := &fakeCoreFiles{deleteFailures: 1}
	handler := testHandler(t, files, manifestZIPFixture(t, manifest))
	request := Request{TaskID: "task-cleanup", SourceFileID: "source-cleanup"}
	first, err := handler.Import(context.Background(), request)
	if err == nil || first.Ready || len(first.FileIDs) != 0 {
		t.Fatalf("source cleanup failure was reported as completed: result=%+v err=%v", first, err)
	}
	state, _, err := handler.loadProgress(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !state.OutputsVerified || state.Ready || len(state.EntryIDs) != 2 || len(state.EntryFiles) != 2 {
		t.Fatalf("cleanup checkpoint is not durable and retryable: %+v", state)
	}
	for _, outputID := range state.EntryIDs {
		if !files.index.members[outputID] {
			t.Fatalf("verified output %q is missing its FileSet membership", outputID)
		}
	}
	if files.sourceDeleted || len(files.deleteTargets) != 1 || files.deleteTargets[0] != request.SourceFileID {
		t.Fatalf("unexpected source cleanup side effect: deleted=%v targets=%v", files.sourceDeleted, files.deleteTargets)
	}
	reads := files.reads
	result, err := handler.Import(context.Background(), request)
	if err != nil || !result.Ready || len(result.FileIDs) != 2 || files.reads != reads {
		t.Fatalf("cleanup retry result=%+v reads=%d (was %d) err=%v", result, files.reads, reads, err)
	}
	if !files.sourceDeleted || files.index.members[request.SourceFileID] {
		t.Fatal("source file or its FileSet membership remains after successful cleanup")
	}
	for _, outputID := range result.FileIDs {
		if !files.index.members[outputID] {
			t.Fatalf("output %q lost its FileSet membership after cleanup retry", outputID)
		}
	}
	if len(files.deleteTargets) != 2 || files.deleteTargets[1] != request.SourceFileID {
		t.Fatalf("retry attempted to delete an output or unrelated file: %v", files.deleteTargets)
	}
}

func TestWorkerHandlerDispatchesOnlyRegisteredArchiveOperation(t *testing.T) {
	manifest := `{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"origins":[]}}`
	files := &fakeCoreFiles{}
	handler := testHandler(t, files, manifestZIPFixture(t, manifest))
	task := contracts.OperationTask{TaskID: uuid.New().String(), Payload: json.RawMessage(`{"source_file_id":"source-1","correlation_id":"job-1"}`)}
	outcome, err := handler.WorkerHandler(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	var result Result
	if err := json.Unmarshal(outcome.Result, &result); err != nil || !result.Ready || len(result.FileIDs) != 2 {
		t.Fatalf("result=%+v decode error=%v", result, err)
	}

	task.Payload = json.RawMessage(`{"job_id":"another-task","source_file_id":"source-1"}`)
	if _, err := handler.WorkerHandler(context.Background(), task); err == nil {
		t.Fatal("accepted a payload bound to another task")
	}
}

func TestWorkerHandlerAcceptsOpaqueCorrelationID(t *testing.T) {
	manifest := `{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"origins":[]}}`
	files := &fakeCoreFiles{}
	handler := testHandler(t, files, manifestZIPFixture(t, manifest))
	task := contracts.OperationTask{
		TaskID:  uuid.New().String(),
		Payload: json.RawMessage(`{"source_file_id":"source-v2","correlation_id":"opaque-website-job"}`),
	}
	outcome, err := handler.WorkerHandler(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	var result Result
	if err := json.Unmarshal(outcome.Result, &result); err != nil || !result.Ready || len(result.FileIDs) != 2 {
		t.Fatalf("result=%+v decode error=%v", result, err)
	}
	if files.sourceID != "source-v2" {
		t.Fatalf("archive source = %q, want source-v2", files.sourceID)
	}
	invalid := contracts.OperationTask{TaskID: uuid.New().String(), Payload: json.RawMessage(`{"source_file_id":"source-v2"}`)}
	if _, err := handler.WorkerHandler(context.Background(), invalid); err == nil {
		t.Fatal("accepted v2 archive request without an explicit correlation ID")
	}
}

func TestHandlerRejectsInvalidArchiveBeforeAnyWrite(t *testing.T) {
	files := &fakeCoreFiles{}
	_, err := testHandler(t, files, []byte("not a ZIP")).Import(context.Background(), Request{TaskID: "task-1", SourceFileID: "source-1"})
	if err == nil {
		t.Fatalf("err=%v, want ZIP validation failure", err)
	}
	if files.creates != 0 {
		t.Fatalf("created %d files for invalid ZIP", files.creates)
	}
}

func TestHandlerRejectsUnsupportedManifestBeforeAnyWrite(t *testing.T) {
	manifest := `{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-module-v1","entry":"assets/app.js"}}`
	files := &fakeCoreFiles{}
	_, err := testHandler(t, files, manifestZIPFixture(t, manifest)).Import(context.Background(), Request{TaskID: "task-1", SourceFileID: "source-1"})
	if err == nil {
		t.Fatalf("err=%v, want manifest validation failure", err)
	}
	if files.creates != 0 {
		t.Fatalf("created %d files for invalid manifest", files.creates)
	}
}

func TestHandlerRejectsRetiredVersionedABIBeforeAnyWrite(t *testing.T) {
	manifest := `{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle-v2","entry":"assets/app.js"}}`
	files := &fakeCoreFiles{}
	_, err := testHandler(t, files, manifestZIPFixture(t, manifest)).Import(context.Background(), Request{TaskID: "task-retired-abi", SourceFileID: "source-1"})
	if err == nil || files.creates != 0 {
		t.Fatalf("retired versioned ABI accepted or wrote outputs: err=%v creates=%d", err, files.creates)
	}
}

func TestHandlerRejectsUnknownManifestFieldsBeforeAnyWrite(t *testing.T) {
	cases := []string{
		`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":null,"origins":[]}}`,
		`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","sharedStyles":null,"origins":[]}}`,
		`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","sdk":null,"origins":[]}}`,
		`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","origins":[]},"unexpected":true}`,
		`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[{"key":"x","kind":"record","unknown":true}],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","origins":[]}}`,
		`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"form":{"submissionSchema":{"type":"object"},"unknown":true},"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","origins":[]}}`,
		`{"formatVersion":1,"kind":"provider","key":"qa-ui-kit","name":"QA UI Kit","version":"1.0.0","engineApi":"website-runtime-api/v1","apiVersion":"1.0.0","exports":["mountButton"],"unexpected":true,"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","origins":[]}}`,
	}
	for _, manifest := range cases {
		files := &fakeCoreFiles{}
		_, err := testHandler(t, files, manifestZIPFixture(t, manifest)).Import(context.Background(), Request{TaskID: "task-1", SourceFileID: "source-1"})
		if err == nil || files.creates != 0 {
			t.Fatalf("manifest accepted or wrote outputs: err=%v creates=%d", err, files.creates)
		}
	}
}

func TestHandlerRejectsMalformedFormatV3PackageContractsBeforeAnyWrite(t *testing.T) {
	validProvider := `{"formatVersion":1,"kind":"provider","key":"qa-ui-kit","name":"QA UI Kit","version":"1.0.0","engineApi":"website-runtime-api/v1","apiVersion":"1.0.0","exports":["mountButton"],"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`
	validPlacement := `{"formatVersion":1,"kind":"placement","key":"qa-primary-button","name":"QA Primary Button","version":"1.0.0","engineApi":"website-runtime-api/v1","dependencies":[{"featureKey":"qa-ui-kit","range":"^1.0.0","apiVersion":"1.0.0","exports":["mountButton"]}],"slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`
	cases := []struct {
		name     string
		manifest string
	}{
		{"missing dependencies", strings.Replace(validProvider, `,"dependencies":[]`, "", 1)},
		{"provider declares placement slot", strings.Replace(validProvider, `"slots":[]`, `"slots":["main"]`, 1)},
		{"missing runtime origins array", strings.Replace(validProvider, `,"origins":[]`, "", 1)},
		{"placement declares provider exports", strings.Replace(validPlacement, `,"dependencies":[`, `,"exports":["mountButton"],"dependencies":[`, 1)},
		{"invalid dependency range", strings.Replace(validPlacement, `"range":"^1.0.0"`, `"range":"latest"`, 1)},
		{"dependency has no exports", strings.Replace(validPlacement, `"exports":["mountButton"]`, `"exports":[]`, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := &fakeCoreFiles{}
			_, err := testHandler(t, files, manifestZIPFixture(t, tc.manifest)).Import(context.Background(), Request{
				TaskID: "task-invalid-v3-" + strings.ReplaceAll(tc.name, " ", "-"), SourceFileID: "source-invalid-v3",
			})
			if err == nil || files.creates != 0 {
				t.Fatalf("invalid format-v3 manifest was accepted or wrote outputs: err=%v creates=%d", err, files.creates)
			}
		})
	}
}

func TestHandlerRequiresPrivateAbsoluteStagingDirectory(t *testing.T) {
	staging := t.TempDir()
	if err := os.Chmod(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := NewHandler(&fakeCoreFiles{}, Config{
		Limits:     Limits{MaxArchiveBytes: 4096, MaxEntries: 10, MaxEntryBytes: 1024, MaxExpandedBytes: 2048, MaxCompressionRatio: 100},
		StagingDir: staging, TargetFileSetID: "trusted-set-1", OutputGroups: []string{"assets"}, Progress: &fakeProgress{}, Index: &fakeCoreIndex{},
	})
	if err == nil {
		t.Fatal("accepted staging directory with mode 0755")
	}
}

func TestFileRequestKeyIsStableAndEntrySpecific(t *testing.T) {
	first, err := FileRequestKey("task-1", "source-1", "assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := FileRequestKey("task-1", "source-1", "assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	other, err := FileRequestKey("task-1", "source-1", "assets/other.js")
	if err != nil {
		t.Fatal(err)
	}
	if first != repeated || first == other || len(first) != 36 {
		t.Fatalf("keys first=%q repeated=%q other=%q", first, repeated, other)
	}
}

func TestHandlerValidatesDesignTokensBeforeWritingArchive(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		ok    bool
	}{
		{"valid", `{"number":2,"unit":"rem"}`, true},
		{"invalid CSS", `{"number":2,"unit":"url(example)"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"hero","name":"Hero","version":"1.2.3","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","origins":[]},"designTokens":[{"key":"gap","label":"Gap","group":"Layout","kind":"length","default":` + tc.value + `}]}`
			files := &fakeCoreFiles{}
			_, err := testHandler(t, files, manifestZIPFixture(t, manifest)).Import(context.Background(), Request{TaskID: "task-design-tokens", SourceFileID: "source-1"})
			if (err == nil) != tc.ok || (files.creates > 0) != tc.ok {
				t.Fatalf("ZIP processing: error=%v, creates=%d, want accepted=%t", err, files.creates, tc.ok)
			}
		})
	}
}
