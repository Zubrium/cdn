package prerender

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/dockerexecutor"
	wire "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/google/uuid"
)

type artifactMemory map[string][]byte

func (m artifactMemory) WriteArtifact(_ context.Context, key, _ string, sizeType string, size int64, checksum string, body io.Reader) (string, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return "", err
	}
	if sizeType == "" || int64(len(data)) != size || wire.HexDigest(data) != checksum {
		return "", fmt.Errorf("invalid artifact write")
	}
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte(key)).String()
	m[id] = data
	return id, nil
}

func testExecutorFromEnvironment(t *testing.T) dockerexecutor.Config {
	t.Helper()
	config := dockerexecutor.Config{
		Binary:         os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_BINARY"),
		Host:           os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_HOST"),
		CACertFile:     os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE"),
		ClientCertFile: os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE"),
		ClientKeyFile:  os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE"),
	}
	if err := config.ValidateMaterial(); err != nil {
		t.Fatal("set run-scoped Docker executor endpoint and private mTLS material")
	}
	return config
}

func TestDockerWorkerPublishesPinnedLifecycleArtifact(t *testing.T) {
	image := os.Getenv("WEBSITE_QA_PRERENDER_IMAGE")
	if image == "" {
		t.Skip("set WEBSITE_QA_PRERENDER_IMAGE to the built, digest-pinned disposable image")
	}
	executor := testExecutorFromEnvironment(t)
	// The executor resolves bind mounts on its own host. Go's temporary
	// directories can live outside the shared staging mount.
	root := os.Getenv("TMPDIR")
	if root != "/var/lib/zubrium/prerender" {
		t.Fatal("set TMPDIR to the run-scoped shared Prerender staging directory")
	}
	staging, err := os.MkdirTemp(root, "qa-prerender-worker-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(staging); err != nil {
			t.Errorf("remove run-owned staging: %v", err)
		}
	})

	plan, reader := fixtureTreePlan(t, "/catalog/item", false)
	request := planRequest(mustMarshalPlan(t, plan), plan.InputDigest)
	artifacts := artifactMemory{}
	worker, err := NewDockerWorker(t.Context(), Config{
		Sandbox: DockerSandboxConfig{Image: image, Platform: "linux/" + runtime.GOARCH, Executor: executor,
			StagingRoot: staging, CPUs: "1", MemoryLimitBytes: 512 << 20, PIDsLimit: 128,
			MaxDocumentBytes: 1 << 20, Timeout: 60 * time.Second},
		Limits: Limits{MaxPlanBytes: 1 << 20, MaxArtifacts: 64, MaxArtifactBytes: 1 << 20, MaxTotalBytes: 8 << 20},
		Inputs: reader, Files: artifacts,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := worker.Render(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := wire.VerifyManifest(artifacts[result.Manifest.FileID], plan.InputDigest)
	if err != nil || len(manifest.Artifacts) < 2 {
		t.Fatalf("artifact index: %v, %d files", err, len(manifest.Artifacts))
	}
	var document string
	for _, entry := range manifest.Artifacts {
		if entry.Path == "index.html" {
			document = string(artifacts[entry.FileID])
		}
	}
	for _, expected := range []string{
		"<!doctype html>", "Fixture article", `id="website-bootstrap"`, `data-feature-placement="article"`,
	} {
		if !strings.Contains(document, expected) {
			t.Errorf("missing %q in document", expected)
		}
	}
	replay, err := worker.Render(t.Context(), request)
	if err != nil || !reflect.DeepEqual(replay, result) {
		t.Fatalf("replay changed artifact identity: %v", err)
	}
	t.Run("deadline cancels running browser without producing a manifest", func(t *testing.T) {
		hangingPlan, hangingReader := fixtureTreePlan(t, "/catalog/item", false)
		hanging := []byte(`export function render() { return new Promise(() => {}); }
export function hydrate() {} export function update() {} export function dispose() {}`)
		found := false
		for i := range hangingPlan.Features {
			if hangingPlan.Features[i].Key != "sample-article" {
				continue
			}
			for j := range hangingPlan.Features[i].Files {
				file := &hangingPlan.Features[i].Files[j]
				if file.Path != "entry.mjs" {
					continue
				}
				file.SHA256, file.Size = wire.HexDigest(hanging), int64(len(hanging))
				hangingReader.files[file.FileID] = memoryCoreFile{metadata: contracts.File{
					ID: file.FileID, ContentType: file.MediaType, SHA256: file.SHA256, Size: file.Size,
				}, content: hanging}
				found = true
			}
		}
		if !found {
			t.Fatal("missing article entry")
		}
		worker.inputs = hangingReader
		writesBefore := len(artifacts)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		result, err := worker.Render(ctx, planRequest(mustMarshalPlan(t, hangingPlan), hangingPlan.InputDigest))
		if !errors.Is(err, context.DeadlineExceeded) || result.Manifest.FileID != "" || len(artifacts) != writesBefore {
			t.Fatalf("deadline returned a render result or wrote files: %v", err)
		}
	})
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging was not cleaned: %v, %v", entries, err)
	}
}

func TestValidateSandboxConfigRejectsImplicitLocalDockerEngine(t *testing.T) {
	staging := t.TempDir()
	if err := os.Chmod(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	config := DockerSandboxConfig{
		Image:    "website-engine-prerender@sha256:" + strings.Repeat("a", 64),
		Platform: "linux/arm64", StagingRoot: staging,
		CPUs: "1", MemoryLimitBytes: 512 << 20, PIDsLimit: 128,
		MaxDocumentBytes: 1 << 20, Timeout: time.Minute,
	}
	if err := validateSandboxConfig(config); err == nil {
		t.Fatal("sandbox config without a dedicated mTLS executor was accepted")
	}
}

func TestValidateSandboxConfigAcceptsImmutableLocalImageID(t *testing.T) {
	staging := t.TempDir()
	if err := os.Chmod(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	material := t.TempDir()
	config := DockerSandboxConfig{
		Image: "sha256:" + strings.Repeat("a", 64), Platform: "linux/arm64", StagingRoot: staging,
		Executor: dockerexecutor.Config{
			Binary: "/usr/bin/docker", Host: "tcp://executor.example.invalid:2376",
			CACertFile: filepath.Join(material, "ca.pem"), ClientCertFile: filepath.Join(material, "client.pem"),
			ClientKeyFile: filepath.Join(material, "client-key.pem"),
		},
		CPUs: "1", MemoryLimitBytes: 512 << 20, PIDsLimit: 128,
		MaxDocumentBytes: 1 << 20, Timeout: time.Minute,
	}
	for index, path := range []string{config.Executor.CACertFile, config.Executor.ClientCertFile, config.Executor.ClientKeyFile} {
		mode := os.FileMode(0o644)
		if index == 2 {
			mode = 0o600
		}
		if err := os.WriteFile(path, []byte("test material"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateSandboxConfig(config); err != nil {
		t.Fatalf("immutable local image ID was rejected: %v", err)
	}
}
