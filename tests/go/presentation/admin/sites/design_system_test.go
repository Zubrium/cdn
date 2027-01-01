package sitesapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
)

const designParentID = "a53fd73d-8c93-4926-9f27-2f73fcfe2047"
const designChildID = "b63fd73d-8c93-4926-9f27-2f73fcfe2047"
const designPageID = "c73fd73d-8c93-4926-9f27-2f73fcfe2047"

type designHTTPFixture struct {
	contracts.AdminWebsiteAPI
	readOnly bool
	request  contracts.AdminWebsiteCreateSnapshotRequest
	workflow contracts.WorkflowStartInput
}

func (f *designHTTPFixture) Authenticate(ctx context.Context, credential string) (context.Context, error) {
	if credential != "design-test" {
		return nil, contracts.ErrAdminWebsiteUnauthorized
	}
	return ctx, nil
}

func (f *designHTTPFixture) GetSnapshotDesignSystem(_ context.Context, id string) (contracts.AdminWebsiteSnapshotDesignSystem, error) {
	if f.readOnly {
		return contracts.AdminWebsiteSnapshotDesignSystem{}, contracts.ErrAdminWebsiteForbidden
	}
	return contracts.AdminWebsiteSnapshotDesignSystem{
		Snapshot: contracts.AdminWebsiteSnapshot{
			ID: id, PageID: designPageID, Name: "Parent", Revision: 3, Sequence: 1, State: "ready",
			Payload: &contracts.AdminWebsiteSnapshotPayload{Config: json.RawMessage(`{"page":{}}`), Metadata: json.RawMessage(`{"formatVersion":1}`)},
		},
		DesignSystem: designtokens.EmptyTheme(), FeatureTokens: []designtokens.FeatureToken{},
	}, nil
}

func (f *designHTTPFixture) CreateSnapshot(_ context.Context, request contracts.AdminWebsiteCreateSnapshotRequest) (contracts.AdminWebsiteSnapshot, error) {
	f.request = request
	return contracts.AdminWebsiteSnapshot{
		ID: designChildID, ParentID: request.ParentID, PageID: request.PageID, Name: request.Name,
		Sequence: 2, Revision: 5, State: "provisioning", Payload: &request.Payload,
	}, nil
}

func (f *designHTTPFixture) Start(_ context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	f.workflow = input
	return contracts.WorkflowStartReceipt{}, nil
}

func TestSnapshotDesignHTTPContract(t *testing.T) {
	fixture := &designHTTPFixture{}
	handler, err := NewHandler(fixture, Config{
		MaxJSONBytes: 4096, DefaultPageSize: 20, MaxPageSize: 100,
		AllowedOrigins: []string{"https://admin.example.test"}, SnapshotForkWorkflow: fixture,
	})
	if err != nil {
		t.Fatal(err)
	}
	const body = `{"name":"Child","designSystem":{"formatVersion":2,"groups":[],"baseTokens":[],"featureValues":{},"breakpoints":[],"fonts":[]}}`
	const legacy = `{"name":"Child","designSystem":{"formatVersion":2,"groups":[],"baseTokens":[],"featureValues":{},"breakpoints":[],"fonts":[],"legacyFeatureValues":[]}}`
	for _, tc := range []struct {
		name, method, body, revision string
		readOnly                     bool
		status                       int
	}{
		{name: "read", method: http.MethodGet, status: http.StatusOK},
		{name: "read-only denied", method: http.MethodGet, readOnly: true, status: http.StatusForbidden},
		{name: "legacy rejected", method: http.MethodPost, body: legacy, revision: `"3"`, status: http.StatusBadRequest},
		{name: "missing revision", method: http.MethodPost, body: body, status: http.StatusPreconditionRequired},
		{name: "write denied", method: http.MethodPost, body: body, revision: `"3"`, readOnly: true, status: http.StatusForbidden},
		{name: "immutable child starts fork", method: http.MethodPost, body: body, revision: `"3"`, status: http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture.request = contracts.AdminWebsiteCreateSnapshotRequest{}
			fixture.workflow = contracts.WorkflowStartInput{}
			fixture.readOnly = tc.readOnly
			request := httptest.NewRequest(tc.method, "/api/admin/snapshots/"+designParentID+"/design-system", strings.NewReader(tc.body))
			request.Header.Set("Authorization", "Bearer design-test")
			if tc.method == http.MethodPost {
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set("Idempotency-Key", "design-http-idempotency")
			}
			if tc.revision != "" {
				request.Header.Set("If-Match", tc.revision)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
			switch tc.status {
			case http.StatusOK:
				var workspace contracts.AdminWebsiteSnapshotDesignSystem
				if err := json.Unmarshal(response.Body.Bytes(), &workspace); err != nil ||
					workspace.Snapshot.ID != designParentID || workspace.FeatureTokens == nil ||
					response.Header().Get("ETag") != `"3"` {
					t.Fatalf("workspace = %+v, error = %v", workspace, err)
				}
			case http.StatusAccepted:
				if fixture.request.ExpectedRevision != 3 || fixture.request.ParentID != designParentID ||
					fixture.request.Payload.DesignSystem == nil || fixture.request.IdempotencyKey != "design-http-idempotency" ||
					string(fixture.request.Payload.Config) != `{"page":{}}` ||
					response.Header().Get("Location") != "/api/admin/snapshots/"+designChildID {
					t.Fatalf("snapshot create = %+v", fixture.request)
				}
				var fork contracts.AdminWebsiteSnapshotForkWorkflowPayload
				if err := json.Unmarshal(fixture.workflow.Payload, &fork); err != nil ||
					fixture.workflow.OperationID != "snapshot.fork.start" || fork.SourceSnapshotID != designParentID ||
					fork.TargetSnapshotID != designChildID || fork.TargetSnapshotRevision != 5 {
					t.Fatalf("snapshot fork = %+v, %v", fork, err)
				}
			default:
				if fixture.request.ParentID != "" || fixture.workflow.OperationID != "" {
					t.Fatal("invalid or unauthorized request caused a write")
				}
			}
		})
	}
}
