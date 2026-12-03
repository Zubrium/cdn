package prerender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

type memoryCoreFileReader struct {
	files map[string]memoryCoreFile
}

type memoryCoreFile struct {
	metadata contracts.File
	content  []byte
}

func (reader memoryCoreFileReader) ReadFile(_ context.Context, id string) (io.ReadCloser, contracts.File, error) {
	file, exists := reader.files[id]
	if !exists {
		return nil, contracts.File{}, contracts.ErrFileNotFound
	}
	return io.NopCloser(bytes.NewReader(file.content)), file.metadata, nil
}

type blockingInputFileReader struct {
	metadata contracts.File
	started  chan struct{}
	release  chan struct{}
}

func (reader blockingInputFileReader) ReadFile(context.Context, string) (io.ReadCloser, contracts.File, error) {
	return &blockingInputBody{started: reader.started, release: reader.release}, reader.metadata, nil
}

type blockingInputBody struct {
	started chan struct{}
	release chan struct{}
}

func (body *blockingInputBody) Read([]byte) (int, error) {
	select {
	case <-body.started:
	default:
		close(body.started)
	}
	<-body.release
	return 0, io.EOF
}

func (body *blockingInputBody) Close() error {
	select {
	case <-body.release:
	default:
		close(body.release)
	}
	return nil
}

func TestLoadPlanInputsVerifiesAndReturnsPinnedFeatureAndAssetBytes(t *testing.T) {
	featureBytes := bytes.Repeat([]byte("feature"), 16)
	assetBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, featureBytes, assetBytes)
	request := planRequest(mustMarshalPlan(t, plan), plan.InputDigest)
	reader := memoryCoreFileReader{files: map[string]memoryCoreFile{
		plan.Features[0].Files[0].FileID: {metadata: contracts.File{ID: plan.Features[0].Files[0].FileID,
			ContentType: plan.Features[0].Files[0].MediaType, SHA256: plan.Features[0].Files[0].SHA256, Size: plan.Features[0].Files[0].Size}, content: featureBytes},
		plan.Assets[0].FileID: {metadata: contracts.File{ID: plan.Assets[0].FileID,
			ContentType: plan.Assets[0].MediaType, SHA256: plan.Assets[0].SHA256, Size: plan.Assets[0].Size}, content: assetBytes},
	}}

	resolved, err := LoadPlanInputs(context.Background(), request, testLimits(), reader)
	if err != nil {
		t.Fatalf("LoadPlanInputs(): %v", err)
	}
	if !bytes.Equal(resolved.Files[plan.Features[0].Files[0].FileID], featureBytes) ||
		!bytes.Equal(resolved.Files[plan.Assets[0].FileID], assetBytes) || len(resolved.Files) != 2 {
		t.Fatalf("resolved pinned bytes mismatch: %#v", resolved.Files)
	}
}

func TestLoadPlanInputsRejectsCoreMetadataAndBodyMismatch(t *testing.T) {
	featureBytes := bytes.Repeat([]byte("feature"), 16)
	assetBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, featureBytes, assetBytes)
	request := planRequest(mustMarshalPlan(t, plan), plan.InputDigest)
	feature := plan.Features[0].Files[0]
	asset := plan.Assets[0]
	for name, mutate := range map[string]func(map[string]memoryCoreFile){
		"metadata checksum": func(files map[string]memoryCoreFile) {
			entry := files[feature.FileID]
			entry.metadata.SHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			files[feature.FileID] = entry
		},
		"metadata size": func(files map[string]memoryCoreFile) {
			entry := files[feature.FileID]
			entry.metadata.Size++
			files[feature.FileID] = entry
		},
		"metadata content type": func(files map[string]memoryCoreFile) {
			entry := files[asset.FileID]
			entry.metadata.ContentType = "image/jpeg"
			files[asset.FileID] = entry
		},
		"body checksum": func(files map[string]memoryCoreFile) {
			entry := files[feature.FileID]
			entry.content = bytes.Repeat([]byte("altered"), 16)
			files[feature.FileID] = entry
		},
		"body exceeds pinned size": func(files map[string]memoryCoreFile) {
			entry := files[asset.FileID]
			entry.content = append(entry.content, 0)
			files[asset.FileID] = entry
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader := inputFileReaderForPlan(plan, featureBytes, assetBytes)
			mutate(reader.files)
			if _, err := LoadPlanInputs(context.Background(), request, testLimits(), reader); !errors.Is(err, ErrInputMismatch) {
				t.Fatalf("mismatched pinned file accepted: %v", err)
			}
		})
	}
}

func TestLoadPlanInputsPropagatesCancellationAndMissingFile(t *testing.T) {
	featureBytes := bytes.Repeat([]byte("feature"), 16)
	assetBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, featureBytes, assetBytes)
	request := planRequest(mustMarshalPlan(t, plan), plan.InputDigest)
	reader := inputFileReaderForPlan(plan, featureBytes, assetBytes)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LoadPlanInputs(cancelled, request, testLimits(), reader); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled input read = %v, want context.Canceled", err)
	}
	delete(reader.files, plan.Assets[0].FileID)
	if _, err := LoadPlanInputs(context.Background(), request, testLimits(), reader); !errors.Is(err, ErrInputUnavailable) {
		t.Fatalf("missing pinned file = %v, want ErrInputUnavailable", err)
	}
}

func TestLoadPlanInputsClosesCoreStreamWhenContextIsCancelled(t *testing.T) {
	featureBytes := bytes.Repeat([]byte("feature"), 16)
	assetBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, featureBytes, assetBytes)
	request := planRequest(mustMarshalPlan(t, plan), plan.InputDigest)
	feature := plan.Features[0].Files[0]
	started := make(chan struct{})
	release := make(chan struct{})
	reader := blockingInputFileReader{metadata: contracts.File{ID: feature.FileID, ContentType: feature.MediaType,
		SHA256: feature.SHA256, Size: feature.Size}, started: started, release: release}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := LoadPlanInputs(ctx, request, testLimits(), reader)
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("Core body read did not start")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled body read = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Core body read did not stop after cancellation")
	}
}

func planWithInputFiles(t *testing.T, featureBytes, assetBytes []byte) prerendercontract.Plan {
	t.Helper()
	var plan prerendercontract.Plan
	if err := json.Unmarshal(validPlanBytes(t), &plan); err != nil {
		t.Fatal(err)
	}
	featureSum := sha256.Sum256(featureBytes)
	plan.Features[0].Files[0].SHA256 = hex.EncodeToString(featureSum[:])
	plan.Features[0].Files[0].Size = int64(len(featureBytes))
	assetSum := sha256.Sum256(assetBytes)
	plan.Assets = []prerendercontract.InputAsset{{Path: "assets/logo.png", FileID: "44444444-4444-4444-8444-444444444444",
		MediaType: "image/png", ContentType: "image/png", SHA256: hex.EncodeToString(assetSum[:]), Size: int64(len(assetBytes))}}
	return plan
}

func mustMarshalPlan(t *testing.T, plan prerendercontract.Plan) []byte {
	t.Helper()
	data, err := prerendercontract.MarshalPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func inputFileReaderForPlan(plan prerendercontract.Plan, featureBytes, assetBytes []byte) memoryCoreFileReader {
	feature, asset := plan.Features[0].Files[0], plan.Assets[0]
	return memoryCoreFileReader{files: map[string]memoryCoreFile{
		feature.FileID: {metadata: contracts.File{ID: feature.FileID, ContentType: feature.MediaType, SHA256: feature.SHA256, Size: feature.Size}, content: append([]byte(nil), featureBytes...)},
		asset.FileID:   {metadata: contracts.File{ID: asset.FileID, ContentType: asset.MediaType, SHA256: asset.SHA256, Size: asset.Size}, content: append([]byte(nil), assetBytes...)},
	}}
}
