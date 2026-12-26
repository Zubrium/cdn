package contracts_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	prerender "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

func completePlan(t *testing.T) prerender.Plan {
	t.Helper()
	shell := documentshell.Standard()
	shellDigest, err := documentshell.Digest(shell)
	if err != nil {
		t.Fatal(err)
	}
	records := []contracts.PublishedContentRecord{{ID: "record-1", TranslationID: "translation-1", Locale: "en-US", EntityID: "product", SortOrder: 1, Values: map[string]any{"title": "Published item"}}}
	selections := []contracts.PublishedContentSelection{{PageID: "page-1", PlacementID: "placement-1", InputKey: "items", Mode: "ids", RecordIDs: []string{"record-1"}}}
	contentDigest, err := contracts.ContentDataDigest(records, selections)
	if err != nil {
		t.Fatal(err)
	}
	input := prerender.TrustedInput{
		Version: prerender.TrustedInputVersion, SnapshotID: "22222222-2222-4222-8222-222222222222",
		SnapshotRevision: 1, SnapshotDigest: strings.Repeat("a", 64),
		SystemModelRevision: 1, SystemModelDigest: strings.Repeat("b", 64),
		Locale: "en-US", LocaleCatalogRevision: 1, ContentPublicationRevision: 7,
		DocumentShellRevision: 0, DocumentShellDigest: shellDigest,
		LocaleSelectionDigest: strings.Repeat("c", 64), ContentDataDigest: contentDigest, FeaturePackageDigest: strings.Repeat("d", 64),
		DependencyLockDigest: strings.Repeat("e", 64), RuntimeABI: prerender.RuntimeABI,
		RuntimeAPIVersion: prerender.RuntimeAPIVersion,
		RouteID:           "11111111-1111-4111-8111-111111111111", RoutePath: "/catalog", RouteRevision: 3,
	}
	manifest := json.RawMessage(`{"formatVersion":1, "kind":"placement", "dependencies":[],"key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v1","slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	plan := prerender.Plan{
		Version: prerender.PlanVersion, Input: input,
		Page: prerender.PagePlan{Title: "Catalog", Description: "Items", DocumentShell: shell, Placements: []prerender.PlacementPlan{{
			ID: "placement-1", Slot: "main", FeatureKey: "catalog-card", Version: "1.0.0",
			Context: prerender.FeatureContextPlan{
				Arguments: map[string]any{"layout": "compact"},
				Content:   map[string]any{"title": "Published item"},
				Route:     prerender.RouteContext{Path: "/catalog", Params: map[string]string{}, Search: ""},
				Locale:    "en-US",
			},
		}}},
		Features: []prerender.FeaturePackage{{
			Key: "catalog-card", Version: "1.0.0", Digest: strings.Repeat("f", 64), Manifest: manifest,
			Files: []prerender.FeatureFile{{Path: "entry.mjs", FileID: "33333333-3333-4333-8333-333333333333", MediaType: "text/javascript", SHA256: strings.Repeat("1", 64), Size: 128}},
		}},
		Content: prerender.ContentProjection{
			Revision: 7, Digest: contentDigest, Records: records, Selections: selections,
		},
		Assets: []prerender.InputAsset{{Path: "assets/theme/site.css", FileID: "44444444-4444-4444-8444-444444444444", MediaType: "text/css; charset=utf-8", ContentType: "text/css; charset=utf-8", SHA256: strings.Repeat("2", 64), Size: 64}},
	}
	featureValues := make(map[string]string, len(plan.Features))
	lockValues := make(map[string]string, len(plan.Features))
	for _, feature := range plan.Features {
		fileIDs := make([]string, 0, len(feature.Files))
		fileMap := make(map[string]string, len(feature.Files))
		for _, file := range feature.Files {
			fileIDs = append(fileIDs, file.FileID)
			fileMap[file.Path] = file.FileID
		}
		featureValues[feature.Key], err = prerender.FeatureManifestDigest(feature.Manifest, fileIDs)
		if err != nil {
			t.Fatal(err)
		}
		lockPayload, err := json.Marshal(struct {
			FeatureID  string            `json:"feature_id"`
			Version    string            `json:"version"`
			Digest     string            `json:"digest"`
			Kind       string            `json:"kind"`
			APIVersion string            `json:"api_version,omitempty"`
			Files      map[string]string `json:"files"`
		}{feature.Key, feature.Version, feature.Digest, "placement", "", fileMap})
		if err != nil {
			t.Fatal(err)
		}
		lockValues[feature.Key] = prerender.HexDigest(lockPayload)
	}
	input.FeaturePackageDigest, _ = prerender.MergeInputDigests(featureValues)
	input.DependencyLockDigest, _ = prerender.MergeInputDigests(lockValues)
	plan.Input = input
	digest, err := prerender.InputDigest(input)
	if err != nil {
		t.Fatal(err)
	}
	plan.InputDigest = digest
	return plan
}

func completeProviderPlan(t *testing.T) prerender.Plan {
	t.Helper()
	plan := completePlan(t)
	plan.Features[0].Manifest = json.RawMessage(`{"formatVersion":1,"kind":"placement","key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v1","dependencies":[{"featureKey":"ui-kit","range":"^1.0.0","apiVersion":"1.0.0","exports":["mountButton"]}],"slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	providerEntry := []byte("export function createProvider() { return { mountButton() {} }; }\n")
	providerSum := sha256.Sum256(providerEntry)
	plan.Features = append(plan.Features, prerender.FeaturePackage{
		Key: "ui-kit", Version: "1.2.0", Digest: strings.Repeat("9", 64),
		Manifest: json.RawMessage(`{"formatVersion":1,"kind":"provider","key":"ui-kit","name":"UI kit","version":"1.2.0","engineApi":"website-runtime-api/v1","apiVersion":"1.0.0","exports":["mountButton"],"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"provider.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`),
		Files:    []prerender.FeatureFile{{Path: "provider.mjs", FileID: "55555555-5555-4555-8555-555555555555", MediaType: "text/javascript", SHA256: hex.EncodeToString(providerSum[:]), Size: int64(len(providerEntry))}},
	})
	refreshPlanDigests(t, &plan)
	return plan
}

func refreshPlanDigests(t *testing.T, plan *prerender.Plan) {
	t.Helper()
	featureValues := make(map[string]string, len(plan.Features))
	lockValues := make(map[string]string, len(plan.Features))
	for _, feature := range plan.Features {
		fileIDs := make([]string, 0, len(feature.Files))
		fileMap := make(map[string]string, len(feature.Files))
		for _, file := range feature.Files {
			fileIDs = append(fileIDs, file.FileID)
			fileMap[file.Path] = file.FileID
		}
		packageDigest, err := prerender.FeatureManifestDigest(feature.Manifest, fileIDs)
		if err != nil {
			t.Fatal(err)
		}
		featureValues[feature.Key] = packageDigest
		var metadata struct {
			FormatVersion int    `json:"formatVersion"`
			Kind          string `json:"kind"`
			APIVersion    string `json:"apiVersion"`
		}
		if err := json.Unmarshal(feature.Manifest, &metadata); err != nil {
			t.Fatal(err)
		}
		if metadata.FormatVersion == 2 {
			metadata.Kind = "placement"
		}
		lockPayload, err := json.Marshal(struct {
			FeatureID  string            `json:"feature_id"`
			Version    string            `json:"version"`
			Digest     string            `json:"digest"`
			Kind       string            `json:"kind"`
			APIVersion string            `json:"api_version,omitempty"`
			Files      map[string]string `json:"files"`
		}{feature.Key, feature.Version, feature.Digest, metadata.Kind, metadata.APIVersion, fileMap})
		if err != nil {
			t.Fatal(err)
		}
		lockValues[feature.Key] = prerender.HexDigest(lockPayload)
	}
	var err error
	plan.Input.FeaturePackageDigest, err = prerender.MergeInputDigests(featureValues)
	if err != nil {
		t.Fatal(err)
	}
	plan.Input.DependencyLockDigest, err = prerender.MergeInputDigests(lockValues)
	if err != nil {
		t.Fatal(err)
	}
	plan.InputDigest, err = prerender.InputDigest(plan.Input)
	if err != nil {
		t.Fatal(err)
	}
}
func TestVerifyManifestRequiresRouterCompatibleDocumentAndAssets(t *testing.T) {
	valid := prerender.Manifest{
		Format: prerender.ArtifactFormat, InputDigest: strings.Repeat("a", 64), Locale: "en-US",
		Render: prerender.RenderProof{Backend: "docker-linux", Image: "image@sha256:test", SeccompMode: 2,
			CapEff: "0000000000000000", NoNewPrivs: true, ReadOnlyRootFS: true, NetworkDenied: true,
			CPUQuota: "100000 100000", MemoryLimitBytes: 1024, PIDsLimit: 64, BrowserVersion: "Chromium",
			Locale: "en-US", DOMMarker: "ready"},
		Artifacts: []prerender.Artifact{
			{Path: "index.html", MediaType: prerender.HTMLMediaType, SHA256: strings.Repeat("b", 64), Size: 10, FileID: "11111111-1111-4111-8111-111111111111"},
			{Path: "assets/site.css", MediaType: "text/css", SHA256: strings.Repeat("c", 64), Size: 10, FileID: "22222222-2222-4222-8222-222222222222"},
		},
	}
	verify := func(m prerender.Manifest) error {
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		_, err = prerender.VerifyManifest(data, valid.InputDigest)
		return err
	}
	if err := verify(valid); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	validJSON, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	ambiguous := strings.Replace(string(validJSON), `"format":`, `"format":"forged","format":`, 1)
	if _, err := prerender.VerifyManifest([]byte(ambiguous), valid.InputDigest); !errors.Is(err, prerender.ErrInvalidManifest) {
		t.Fatalf("duplicate JSON key accepted: %v", err)
	}
	for name, mutate := range map[string]func(*prerender.Manifest){
		"wrong document path": func(m *prerender.Manifest) { m.Artifacts[0].Path = "page.html" },
		"unsafe asset path":   func(m *prerender.Manifest) { m.Artifacts[1].Path = "assets/../private.css" },
		"unsupported type":    func(m *prerender.Manifest) { m.Artifacts[1].MediaType = "application/pdf" },
		"missing file id":     func(m *prerender.Manifest) { m.Artifacts[1].FileID = "" },
		"duplicate file id":   func(m *prerender.Manifest) { m.Artifacts[1].FileID = m.Artifacts[0].FileID },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := valid
			candidate.Artifacts = append([]prerender.Artifact(nil), valid.Artifacts...)
			mutate(&candidate)
			if err := verify(candidate); !errors.Is(err, prerender.ErrInvalidManifest) {
				t.Fatalf("accepted invalid manifest: %v", err)
			}
		})
	}
}

func TestValidatePlanRequiresCompletePinnedFeatureAndContentInputs(t *testing.T) {
	plan := completePlan(t)
	if err := prerender.ValidatePlan(plan); err != nil {
		t.Fatalf("complete plan rejected: %v", err)
	}
	for name, mutate := range map[string]func(*prerender.Plan){
		"feature package missing":              func(value *prerender.Plan) { value.Features = nil },
		"feature file missing":                 func(value *prerender.Plan) { value.Features[0].Files = nil },
		"content data changed without new pin": func(value *prerender.Plan) { value.Content.Records[0].Values["title"] = "Changed after publication" },
		"shell changed without new pin": func(value *prerender.Plan) {
			value.Page.DocumentShell.Head = append(value.Page.DocumentShell.Head, documentshell.HeadNode{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#123456"})
		},
		"placement context missing": func(value *prerender.Plan) { value.Page.Placements[0].Context.Content = nil },
		"old render plan version":   func(value *prerender.Plan) { value.Version = "render-plan/v3" },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := completePlan(t)
			mutate(&candidate)
			if !errors.Is(prerender.ValidatePlan(candidate), prerender.ErrInvalidPlan) {
				t.Fatal("incomplete or old plan was accepted")
			}
		})
	}
}

func TestPlanWirePinsDocumentShellRevisionDigestAndTree(t *testing.T) {
	encoded, err := json.Marshal(completePlan(t))
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Input map[string]json.RawMessage `json:"input"`
		Page  map[string]json.RawMessage `json:"page"`
	}
	if err := json.Unmarshal(encoded, &envelope); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"document_shell_revision", "document_shell_digest"} {
		if _, ok := envelope.Input[key]; !ok {
			t.Errorf("trusted input does not pin %s", key)
		}
	}
	if _, ok := envelope.Page["document_shell"]; !ok {
		t.Fatal("render plan does not contain the exact document shell tree")
	}
}

func TestValidatePlanAcceptsPinnedProviderClosureAndRejectsInvalidGraph(t *testing.T) {
	valid := completeProviderPlan(t)
	if err := prerender.ValidatePlan(valid); err != nil {
		t.Fatalf("complete provider graph rejected: %v", err)
	}
	for name, mutate := range map[string]func(*prerender.Plan){
		"missing provider": func(value *prerender.Plan) { value.Features = value.Features[:1]; refreshPlanDigests(t, value) },
		"provider used as placement": func(value *prerender.Plan) {
			value.Page.Placements[0].FeatureKey = "ui-kit"
			value.Page.Placements[0].Version = "1.2.0"
			refreshPlanDigests(t, value)
		},
		"undeclared export": func(value *prerender.Plan) {
			value.Features[0].Manifest = json.RawMessage(strings.Replace(string(value.Features[0].Manifest), "mountButton", "missingMethod", 1))
			refreshPlanDigests(t, value)
		},
		"api version mismatch": func(value *prerender.Plan) {
			value.Features[0].Manifest = json.RawMessage(strings.Replace(string(value.Features[0].Manifest), `"apiVersion":"1.0.0"`, `"apiVersion":"2.0.0"`, 1))
			refreshPlanDigests(t, value)
		},
		"invalid provider origin": func(value *prerender.Plan) {
			value.Features[1].Manifest = json.RawMessage(strings.Replace(string(value.Features[1].Manifest), `"origins":[]`, `"origins":["https://*"]`, 1))
			refreshPlanDigests(t, value)
		},
		"version outside declared range": func(value *prerender.Plan) {
			value.Features[1].Version = "2.0.0"
			value.Features[1].Manifest = json.RawMessage(strings.Replace(string(value.Features[1].Manifest), `"version":"1.2.0"`, `"version":"2.0.0"`, 1))
			refreshPlanDigests(t, value)
		},
		"extra provider package": func(value *prerender.Plan) {
			extra := value.Features[1]
			extra.Key = "unused-kit"
			extra.Manifest = json.RawMessage(strings.Replace(string(extra.Manifest), "ui-kit", "unused-kit", 1))
			extra.Files = append([]prerender.FeatureFile(nil), extra.Files...)
			extra.Files[0].FileID = "66666666-6666-4666-8666-666666666666"
			value.Features = append(value.Features, extra)
			refreshPlanDigests(t, value)
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate := completeProviderPlan(t)
			mutate(&candidate)
			if !errors.Is(prerender.ValidatePlan(candidate), prerender.ErrInvalidPlan) {
				t.Fatal("invalid provider graph was accepted")
			}
		})
	}
}
func TestPlanKeepsFeaturePinAcrossJSONEncoding(t *testing.T) {
	plan := completePlan(t)
	plan.Features[0].Manifest = append([]byte("\n  "), plan.Features[0].Manifest...)
	plan.Features[0].Manifest = append(plan.Features[0].Manifest, '\n')
	data, err := prerender.MarshalPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	var decoded prerender.Plan
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := prerender.ValidatePlan(decoded); err != nil {
		t.Fatalf("stored plan rejected after JSON round trip: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(decoded.Features[0].Manifest, &fields); err != nil {
		t.Fatal(err)
	}
	decoded.Features[0].Manifest, err = json.MarshalIndent(fields, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := prerender.ValidatePlan(decoded); err != nil {
		t.Fatalf("manifest pin was lost after key reordering: %v", err)
	}
}

func TestValidatePlanRejectsUnsafeReferencesAndPublicSecrets(t *testing.T) {
	for name, mutate := range map[string]func(*prerender.Plan){
		"feature file traversal": func(value *prerender.Plan) { value.Features[0].Files[0].Path = "../secret.mjs" },
		"asset traversal":        func(value *prerender.Plan) { value.Assets[0].Path = "assets/../private.css" },
		"undeclared feature entry": func(value *prerender.Plan) {
			value.Features[0].Manifest = json.RawMessage(strings.Replace(string(value.Features[0].Manifest), "entry.mjs", "missing.mjs", 1))
		},
		"secret in feature context":  func(value *prerender.Plan) { value.Page.Placements[0].Context.Arguments["apiToken"] = "secret" },
		"secret in published record": func(value *prerender.Plan) { value.Content.Records[0].Values["password"] = "secret" },
		"unsupported media type":     func(value *prerender.Plan) { value.Assets[0].MediaType = "image/svg+xml" },
		"invalid checksum":           func(value *prerender.Plan) { value.Assets[0].SHA256 = "bad" },
		"duplicate placement": func(value *prerender.Plan) {
			value.Page.Placements = append(value.Page.Placements, value.Page.Placements[0])
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate := completePlan(t)
			mutate(&candidate)
			if !errors.Is(prerender.ValidatePlan(candidate), prerender.ErrInvalidPlan) {
				t.Fatal("unsafe plan was accepted")
			}
		})
	}
}
