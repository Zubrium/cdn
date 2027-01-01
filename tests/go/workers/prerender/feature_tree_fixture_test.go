package prerender

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	tree "github.com/Zubrium/cdn/pkg/contracts/featuretree"
	wire "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/google/uuid"
)

func fixtureTreePlan(t *testing.T, path string, client bool) (wire.Plan, memoryCoreFileReader) {
	t.Helper()
	input := trustedInput()
	input.Version, input.DocumentShellRevision, input.DocumentShellDigest = wire.TreeTrustedInputVersion, 0, ""
	input.RoutePath = path
	records := []contracts.PublishedContentRecord{}
	selections := []contracts.PublishedContentSelection{}
	var err error
	input.ContentDataDigest, err = contracts.ContentDataDigest(records, selections)
	if err != nil {
		t.Fatal(err)
	}
	input.LocaleSelectionDigest, err = contracts.ContentSelectionDigest(selections)
	if err != nil {
		t.Fatal(err)
	}
	plan := wire.Plan{Version: wire.PlanVersion, Input: input, Page: wire.PagePlan{Title: "Fixture page", TreeVersion: 1},
		Content: wire.ContentProjection{Revision: input.ContentPublicationRevision, Digest: input.ContentDataDigest, Records: records, Selections: selections}}
	reader := memoryCoreFileReader{files: map[string]memoryCoreFile{}}
	packages, locks := map[string]string{}, map[string]string{}
	names := []string{"article", "button", "client-panel", "document", "layout"}
	for _, name := range names {
		dir := filepath.Join("..", "..", "tests", "fixtures", "feature-trees", name)
		manifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		key := "sample-" + name
		feature := wire.FeaturePackage{Key: key, Version: "1.0.0", Digest: wire.HexDigest(manifest), Manifest: manifest}
		fileMap := map[string]string{}
		var ids []string
		for _, file := range []struct{ path, media string }{{"entry.mjs", "text/javascript"}, {"style.css", "text/css"}} {
			body, err := os.ReadFile(filepath.Join(dir, file.path))
			if err != nil {
				t.Fatal(err)
			}
			id := uuid.NewSHA1(uuid.NameSpaceURL, []byte(key+"/"+file.path)).String()
			sum := wire.HexDigest(body)
			feature.Files = append(feature.Files, wire.FeatureFile{Path: file.path, FileID: id, MediaType: file.media, SHA256: sum, Size: int64(len(body))})
			reader.files[id] = memoryCoreFile{metadata: contracts.File{ID: id, ContentType: file.media, SHA256: sum, Size: int64(len(body))}, content: body}
			fileMap[file.path] = id
			ids = append(ids, id)
		}
		plan.Features = append(plan.Features, feature)
		packages[key], err = wire.FeatureManifestDigest(manifest, ids)
		if err != nil {
			t.Fatal(err)
		}
		lock, err := json.Marshal(struct {
			FeatureID string            `json:"feature_id"`
			Version   string            `json:"version"`
			Digest    string            `json:"digest"`
			Files     map[string]string `json:"files"`
		}{key, feature.Version, feature.Digest, fileMap})
		if err != nil {
			t.Fatal(err)
		}
		locks[key] = wire.HexDigest(lock)
	}
	// Only include packages reachable from this page's placements.
	if !client {
		plan.Features = append(plan.Features[:2], plan.Features[3:]...)
		delete(packages, "sample-client-panel")
		delete(locks, "sample-client-panel")
	}
	plan.Input.FeaturePackageDigest, err = wire.MergeInputDigests(packages)
	if err != nil {
		t.Fatal(err)
	}
	plan.Input.DependencyLockDigest, err = wire.MergeInputDigests(locks)
	if err != nil {
		t.Fatal(err)
	}
	context := func(args map[string]any) wire.FeatureContextPlan {
		return wire.FeatureContextPlan{Arguments: args, Content: map[string]any{}, Locale: input.Locale, SDK: []string{},
			Route: wire.RouteContext{Path: path, Params: map[string]string{}}}
	}
	root := context(map[string]any{})
	root.Document = &wire.DocumentContext{Title: plan.Page.Title}
	plan.Page.Placements = []wire.PlacementPlan{
		{ID: "root", FeatureKey: "sample-document", Version: "1.0.0", Mode: tree.Prerender, Slots: []string{"content"}, Context: root},
		{ID: "layout", ParentID: "root", Slot: "content", FeatureKey: "sample-layout", Version: "1.0.0", Mode: tree.Prerender, Slots: []string{"items"}, Context: context(map[string]any{})},
		{ID: "article", ParentID: "layout", Slot: "items", FeatureKey: "sample-article", Version: "1.0.0", Mode: tree.Prerender, Context: context(map[string]any{"title": "Fixture article", "body": "Example"})},
	}
	if client {
		plan.Page.Placements = append(plan.Page.Placements, wire.PlacementPlan{ID: "panel", ParentID: "layout", Slot: "items", FeatureKey: "sample-client-panel", Version: "1.0.0", Mode: tree.Client, Context: context(map[string]any{})})
	} else {
		plan.Page.Placements = append(plan.Page.Placements, wire.PlacementPlan{ID: "button", ParentID: "layout", Slot: "items", FeatureKey: "sample-button", Version: "1.0.0", Mode: tree.Prerender, Context: context(map[string]any{"label": "Continue", "href": "/page/two"})})
	}
	// The button is reachable through the article, even on the client-panel page.
	if !client {
		// It is also a declared UI placement.
	}
	sort.Slice(plan.Features, func(i, j int) bool { return plan.Features[i].Key < plan.Features[j].Key })
	plan.InputDigest, err = wire.InputDigest(plan.Input)
	if err != nil {
		t.Fatal(err)
	}
	if err := wire.ValidatePlan(plan); err != nil {
		t.Fatalf("fixture plan: %v", err)
	}
	return plan, reader
}

func TestFeatureTreeFixturePlansValidate(t *testing.T) {
	for _, client := range []bool{false, true} {
		fixtureTreePlan(t, "/page/one", client)
	}
}

func TestDockerFeatureTreePublishesTwoPages(t *testing.T) {
	image := os.Getenv("WEBSITE_QA_PRERENDER_IMAGE")
	if image == "" {
		t.Skip("requires a run-scoped mTLS Docker executor")
	}
	executor := testExecutorFromEnvironment(t)
	staging := os.Getenv("WEBSITE_QA_TREE_STAGING")
	if staging == "" {
		t.Fatal("missing explicit run-scoped staging directory")
	}
	files := artifactMemory{}
	for _, page := range []struct {
		path   string
		client bool
	}{{"/page/one", false}, {"/page/two", true}} {
		plan, reader := fixtureTreePlan(t, page.path, page.client)
		worker, err := NewDockerWorker(t.Context(), Config{Sandbox: DockerSandboxConfig{Image: image, Platform: "linux/" + runtime.GOARCH, Executor: executor,
			StagingRoot: staging, CPUs: "1", MemoryLimitBytes: 512 << 20, PIDsLimit: 128, MaxDocumentBytes: 1 << 20, Timeout: 60 * time.Second},
			Limits: Limits{MaxPlanBytes: 1 << 20, MaxArtifacts: 64, MaxArtifactBytes: 1 << 20, MaxTotalBytes: 8 << 20}, Inputs: reader, Files: files})
		if err != nil {
			t.Fatal(err)
		}
		request := planRequest(mustMarshalPlan(t, plan), plan.InputDigest)
		result, err := worker.Render(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		manifest, err := wire.VerifyManifest(files[result.Manifest.FileID], plan.InputDigest)
		if err != nil {
			t.Fatal(err)
		}
		var document string
		for _, item := range manifest.Artifacts {
			body, ok := files[item.FileID]
			if !ok || int64(len(body)) != item.Size || wire.HexDigest(body) != item.SHA256 {
				t.Fatalf("%s: artifact %s failed integrity verification", page.path, item.Path)
			}
			// The CI runner mounts only its newly created disposable export directory.
			if export := os.Getenv("WEBSITE_QA_TREE_EXPORT"); export != "" {
				if !filepath.IsLocal(item.Path) {
					t.Fatalf("invalid artifact path %q", item.Path)
				}
				relative := strings.TrimPrefix(page.path, "/")
				destination := filepath.Join(export, relative, item.Path)
				if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
					t.Fatal(err)
				}
				file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
				if err != nil {
					t.Fatal(err)
				}
				_, writeErr := file.Write(body)
				closeErr := file.Close()
				if writeErr != nil || closeErr != nil {
					t.Fatalf("export %s: write=%v close=%v", item.Path, writeErr, closeErr)
				}
			}
			if item.Path == "index.html" {
				document = string(files[item.FileID])
			}
		}
		for _, want := range []string{"<!doctype html>", "Fixture article", "website-bootstrap", `data-feature-placement="article"`} {
			if !strings.Contains(document, want) {
				t.Errorf("%s missing %q", page.path, want)
			}
		}
		if page.client && strings.Contains(document, "На главную") {
			t.Fatal("client-only feature rendered on server")
		}
		t.Logf("route=%s input=%s artifacts=%d sandbox=%s", page.path, plan.InputDigest, len(manifest.Artifacts), manifest.Render.Backend)
	}
}
