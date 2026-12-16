//go:build website_acceptance
// +build website_acceptance

package workflow_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/google/uuid"
)

func buildTask() contracts.OperationTask {
	return contracts.OperationTask{TaskID: "99999999-9999-4999-8999-999999999999"}
}

func buildPayload(t *testing.T) json.RawMessage {
	t.Helper()
	shellDigest, err := documentshell.Digest(documentshell.Standard())
	if err != nil {
		t.Fatal(err)
	}
	records := []contracts.PublishedContentRecord{{ID: "record-1", TranslationID: "translation-1", Locale: "en-US", EntityID: "product", SortOrder: 1, Values: map[string]any{"title": "Published item"}}}
	selections := []contracts.PublishedContentSelection{{PageID: "page-1", PlacementID: "placement-1", InputKey: "items", Mode: "ids", RecordIDs: []string{"record-1"}}}
	contentDigest, err := contracts.ContentDataDigest(records, selections)
	if err != nil {
		t.Fatal(err)
	}
	input := prerendercontract.TrustedInput{
		Version: prerendercontract.TrustedInputVersion, SnapshotID: "22222222-2222-4222-8222-222222222222",
		SnapshotRevision: 3, SnapshotDigest: strings.Repeat("a", 64), SystemModelRevision: 1,
		SystemModelDigest: strings.Repeat("c", 64), Locale: "en-US", LocaleCatalogRevision: 7,
		ContentPublicationRevision: 2, DocumentShellRevision: 0, DocumentShellDigest: shellDigest,
		LocaleSelectionDigest: strings.Repeat("d", 64), ContentDataDigest: contentDigest,
		FeaturePackageDigest: strings.Repeat("e", 64), DependencyLockDigest: strings.Repeat("f", 64),
		RuntimeABI: prerendercontract.RuntimeABI, RuntimeAPIVersion: prerendercontract.RuntimeAPIVersion,
		RouteID: "11111111-1111-4111-8111-111111111111", RoutePath: "/catalog/item", RouteRevision: 4,
	}
	manifest := json.RawMessage(`{"formatVersion":3,"key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v1","slots":["main"],"composition":{"ui":true,"document":false,"modes":["prerender","client"],"slots":[],"exports":[]},"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	feature := prerendercontract.FeaturePackage{Key: "catalog-card", Version: "1.0.0", Digest: strings.Repeat("1", 64), Manifest: manifest,
		Files: []prerendercontract.FeatureFile{{Path: "entry.mjs", FileID: "33333333-3333-4333-8333-333333333333", MediaType: "text/javascript", SHA256: strings.Repeat("2", 64), Size: 128}}}
	fileIDs := []string{feature.Files[0].FileID}
	packageDigest, err := prerendercontract.FeatureManifestDigest(feature.Manifest, fileIDs)
	if err != nil {
		t.Fatal(err)
	}
	fileMap := map[string]string{feature.Files[0].Path: feature.Files[0].FileID}
	lockPayload, err := json.Marshal(struct {
		FeatureID string            `json:"feature_id"`
		Version   string            `json:"version"`
		Digest    string            `json:"digest"`
		Files     map[string]string `json:"files"`
	}{feature.Key, feature.Version, feature.Digest, fileMap})
	if err != nil {
		t.Fatal(err)
	}
	input.FeaturePackageDigest, err = prerendercontract.MergeInputDigests(map[string]string{feature.Key: packageDigest})
	if err != nil {
		t.Fatal(err)
	}
	input.DependencyLockDigest, err = prerendercontract.MergeInputDigests(map[string]string{feature.Key: prerendercontract.HexDigest(lockPayload)})
	if err != nil {
		t.Fatal(err)
	}
	digest, err := prerendercontract.InputDigest(input)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(websiteworkflow.Request{
		Version: prerendercontract.BuildPayloadVersion,
		BuildID: uuid.MustParse("11111111-1111-4111-8111-111111111111"),
		Input:   input,
		Page: prerendercontract.PagePlan{Title: "Catalog", DocumentShell: documentshell.Standard(), Placements: []prerendercontract.PlacementPlan{{
			ID: "placement-1", Slot: "main", FeatureKey: feature.Key, Version: feature.Version,
			Context: prerendercontract.FeatureContextPlan{
				Arguments: map[string]any{}, Content: map[string]any{"title": "Published item"},
				Route: prerendercontract.RouteContext{Path: input.RoutePath, Params: map[string]string{}},
				SDK:   []string{}, Locale: input.Locale,
			},
		}}},
		Features: []prerendercontract.FeaturePackage{feature},
		Content: prerendercontract.ContentProjection{Revision: input.ContentPublicationRevision, Digest: contentDigest,
			Records: records, Selections: selections},
		InputDigest: digest,
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestWebsiteBuildPageHandlerEmitsPinnedPrerenderChild(t *testing.T) {
	handler, err := websiteworkflow.NewHandler(websiteworkflow.Config{MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	task := buildTask()
	task.Payload = buildPayload(t)
	// Coordinator persistence can reorder the nested manifest's object keys.
	var persisted map[string]any
	if err := json.Unmarshal(task.Payload, &persisted); err != nil {
		t.Fatal(err)
	}
	task.Payload, err = json.Marshal(persisted)
	if err != nil {
		t.Fatal(err)
	}

	outcome, err := handler.WorkerHandler(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Children) != 1 {
		t.Fatalf("children = %d, want 1", len(outcome.Children))
	}
	child := outcome.Children[0]
	if child.OperationID != "render-page" || child.Version != prerendercontract.WorkerContractVersion {
		t.Fatalf("child operation = %#v", child)
	}
	if child.MaxAttempts != 3 || child.EmissionKey == "" || len(child.Payload) == 0 {
		t.Fatalf("child scheduling = %#v", child)
	}
	if len(child.DependsOn)+len(child.DependsOnEmissions) != 0 {
		t.Fatalf("child must use the implicit parent dependency: %#v", child)
	}
	var childRequest struct {
		JobID          *string `json:"job_id"`
		IdempotencyKey string  `json:"idempotency_key"`
		Plan           []byte  `json:"plan"`
		PlanDigest     string  `json:"plan_digest"`
		InputDigest    string  `json:"input_digest"`
	}
	decoder := json.NewDecoder(bytes.NewReader(child.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&childRequest); err != nil {
		t.Fatal(err)
	}
	if childRequest.JobID != nil || childRequest.IdempotencyKey == "" || len(childRequest.Plan) == 0 ||
		len(childRequest.PlanDigest) != 64 || childRequest.InputDigest == "" {
		t.Fatalf("child payload = %#v", childRequest)
	}
	if websiteworkflow.PlanDigest(childRequest.Plan) != childRequest.PlanDigest {
		t.Fatal("child plan digest does not match its plan bytes")
	}
	var plan map[string]json.RawMessage
	if err := json.Unmarshal(childRequest.Plan, &plan); err != nil {
		t.Fatal(err)
	}
	var planVersion string
	if len(plan) != 7 || json.Unmarshal(plan["version"], &planVersion) != nil || planVersion != prerendercontract.PlanVersion ||
		string(plan["input_digest"]) != `"`+childRequest.InputDigest+`"` {
		t.Fatalf("render plan = %s", childRequest.Plan)
	}

	var root websiteworkflow.RootResult
	if err := json.Unmarshal(outcome.Result, &root); err != nil {
		t.Fatal(err)
	}
	if root.Format != websiteworkflow.RootFormat || root.BuildID == uuid.Nil || root.InputDigest != childRequest.InputDigest ||
		root.PrerenderEmissionKey != child.EmissionKey {
		t.Fatalf("root result = %#v", root)
	}
}

func TestWebsiteBuildPageHandlerRejectsInvalidTaskAndPayload(t *testing.T) {
	handler, err := websiteworkflow.NewHandler(websiteworkflow.Config{MaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	valid := buildTask()
	valid.Payload = buildPayload(t)

	missingIdentity := valid
	missingIdentity.TaskID = ""
	if _, err := handler.WorkerHandler(ctx, missingIdentity); err == nil {
		t.Fatal("task without a trusted identity was accepted")
	}

	validPayload := string(buildPayload(t))
	for name, payload := range map[string]json.RawMessage{
		"unknown field":    json.RawMessage(validPayload[:len(validPayload)-1] + `,"route":"/"}`),
		"malformed digest": json.RawMessage(strings.ReplaceAll(validPayload, `"input_digest":"`, `"input_digest":"short`)),
		"empty build id":   json.RawMessage(strings.ReplaceAll(validPayload, "11111111-1111-4111-8111-111111111111", uuid.Nil.String())),
		"invalid locale":   json.RawMessage(strings.ReplaceAll(validPayload, `"locale":"en-US"`, `"locale":"/"`)),
		"non-object":       json.RawMessage(`[]`),
	} {
		task := valid
		task.Payload = payload
		if _, err := handler.WorkerHandler(ctx, task); err == nil {
			t.Fatalf("%s payload was accepted", name)
		}
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := handler.WorkerHandler(canceled, valid); err == nil {
		t.Fatal("canceled context was accepted")
	}
}

func TestWebsiteBuildPageHandlerRequiresExplicitAttemptLimit(t *testing.T) {
	if _, err := websiteworkflow.NewHandler(websiteworkflow.Config{}); err == nil {
		t.Fatal("missing max attempts was accepted")
	}
}
