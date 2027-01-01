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
	staging := t.TempDir()
	if err := os.Chmod(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	feature := []byte(`
export function render(root, context) {
  const title = document.createElement('h1');
  title.textContent = context.content.title + ' — ' + context.route.path;
  root.append(title);
}

export function hydrate(root) { root.dataset.hydrated = 'true'; }
export function update() {}
export function dispose() {}
`)
	logo := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, feature, logo)
	plan.Features[0].Files[0].MediaType = "application/octet-stream"
	plan.Page.Placements[0].Context.Content["title"] = "Published <page>"
	plan.Page.Placements[0].Context.SystemAssets.LogoURL = strings.TrimSuffix(plan.Input.RoutePath, "/") + "/" + plan.Assets[0].Path
	plan.Page.DesignCSS = ":root{--feature-hero-color:red}"
	request := planRequest(mustMarshalPlan(t, plan), plan.InputDigest)
	artifacts := artifactMemory{}
	worker, err := NewDockerWorker(t.Context(), Config{
		Sandbox: DockerSandboxConfig{Image: image, Platform: "linux/" + runtime.GOARCH, Executor: executor,
			StagingRoot: staging, CPUs: "1", MemoryLimitBytes: 512 << 20, PIDsLimit: 128,
			MaxDocumentBytes: 1 << 20, Timeout: 30 * time.Second},
		Limits: Limits{MaxPlanBytes: 1 << 20, MaxArtifacts: 16, MaxArtifactBytes: 1 << 20, MaxTotalBytes: 4 << 20},
		Inputs: inputFileReaderForPlan(plan, feature, logo), Files: artifacts,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := worker.Render(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := wire.VerifyManifest(artifacts[result.Manifest.FileID], plan.InputDigest)
	if err != nil || len(manifest.Artifacts) != 6 {
		t.Fatalf("artifact index: %v, %d files", err, len(manifest.Artifacts))
	}
	var document string
	for _, entry := range manifest.Artifacts {
		if entry.Path == "index.html" {
			document = string(artifacts[entry.FileID])
		}
	}
	for _, expected := range []string{
		"<h1>Published &lt;page&gt; — " + plan.Input.RoutePath + "</h1>",
		`data-lifecycle="hydrate"`, `lang="` + plan.Input.Locale + `"`,
		`href="` + strings.TrimSuffix(plan.Input.RoutePath, "/") + `/theme.`,
		`id="website-bootstrap"`, `/assets/hydrate.`,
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
		hanging := []byte(`
export function render() { return new Promise(() => {}); }
export function hydrate() {}
export function update() {}
export function dispose() {}
`)
		hangingPlan := planWithInputFiles(t, hanging, logo)
		worker.inputs = inputFileReaderForPlan(hangingPlan, hanging, logo)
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
