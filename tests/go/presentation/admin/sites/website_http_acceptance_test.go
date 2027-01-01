package sitesapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type mediaContractAPI struct {
	contracts.AdminWebsiteAPI
	requests []contracts.AdminWebsiteCreateDerivativeRequest
	builds   []contracts.AdminWebsiteBuildSnapshotRequest
}

func (api *mediaContractAPI) Authenticate(ctx context.Context, credential string) (context.Context, error) {
	if credential != "fixture-website-credential" {
		return nil, contracts.ErrAdminWebsiteUnauthorized
	}
	return ctx, nil
}

func (api *mediaContractAPI) CreateMediaDerivative(_ context.Context, request contracts.AdminWebsiteCreateDerivativeRequest) (contracts.AdminWebsiteMediaJob, error) {
	api.requests = append(api.requests, request)
	return contracts.AdminWebsiteMediaJob{ID: "media-job", SourceFileID: request.SourceFileID, State: "queued"}, nil
}

func (api *mediaContractAPI) BuildSnapshot(_ context.Context, request contracts.AdminWebsiteBuildSnapshotRequest) (contracts.AdminWebsiteBuildJob, error) {
	api.builds = append(api.builds, request)
	return contracts.AdminWebsiteBuildJob{ID: "c73fd73d-8c93-4926-9f27-2f73fcfe2047", SnapshotID: request.SnapshotID, RouteID: request.RouteID, RouteRevision: 7}, nil
}

func TestWebsiteBuildHTTPUsesRegisteredRouteAndRejectsCallerPath(t *testing.T) {
	api := &mediaContractAPI{}
	handler, err := NewHandler(api, Config{
		MaxJSONBytes: 4096, DefaultPageSize: 20, MaxPageSize: 100,
		AllowedOrigins: []string{"https://admin.example.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const body = `{"snapshot_id":"a53fd73d-8c93-4926-9f27-2f73fcfe2047","expected_snapshot_revision":3,"route_id":"b63fd73d-8c93-4926-9f27-2f73fcfe2047","locale":"en-US"}`
	request := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/builds", strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer fixture-website-credential")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "fixture-build-idempotency-key")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	valid := request(body)
	if valid.Code != http.StatusAccepted || len(api.builds) != 1 || api.builds[0].RouteID != "b63fd73d-8c93-4926-9f27-2f73fcfe2047" {
		t.Fatalf("registered route request: status=%d builds=%+v body=%s", valid.Code, api.builds, valid.Body.String())
	}

	spoofed := strings.TrimSuffix(body, "}") + `,"route_path":"/caller-selected"}`
	invalid := request(spoofed)
	if invalid.Code != http.StatusBadRequest || len(api.builds) != 1 {
		t.Fatalf("caller-selected path was accepted: status=%d builds=%+v body=%s", invalid.Code, api.builds, invalid.Body.String())
	}
}

func TestWebsiteAdminHTTPAcceptanceWEB017(t *testing.T) {
	const snapshotID = "a53fd73d-8c93-4926-9f27-2f73fcfe2047"
	const sourceID = "f0cb48a1-295d-44b0-8da0-89b92e5aead0"
	const idempotencyKey = "fixture-media-idempotency-key"

	for _, tc := range []struct {
		name  string
		kind  string
		scope string
		want  int
	}{
		{"saved placement arguments", "arguments", "saved", http.StatusAccepted},
		{"saved placement data inputs", "dataInputs", "saved", http.StatusAccepted},
		{"unsaved catalog arguments", "arguments", "catalog", http.StatusAccepted},
		{"missing schema kind", "", "saved", http.StatusBadRequest},
		{"unknown schema kind", "content", "saved", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &mediaContractAPI{}
			handler, err := NewHandler(api, Config{
				MaxJSONBytes: 4096, DefaultPageSize: 20, MaxPageSize: 100,
				AllowedOrigins: []string{"https://admin.example.test"},
			})
			if err != nil {
				t.Fatal(err)
			}
			body := map[string]string{"field_path": "/image", "source_file_id": sourceID}
			if tc.scope == "saved" {
				body["snapshot_id"], body["placement_id"] = snapshotID, "hero"
			} else {
				body["feature_key"], body["feature_version"] = "hero", "1.2.3"
			}
			if tc.kind != "" {
				body["schema_kind"] = tc.kind
			}
			payload, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/admin/media/derivatives", strings.NewReader(string(payload)))
			req.Header.Set("Authorization", "Bearer fixture-website-credential")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", idempotencyKey)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", res.Code, tc.want, res.Body.String())
			}
			if tc.want != http.StatusAccepted {
				if len(api.requests) != 0 || res.Header().Get("Location") != "" {
					t.Fatalf("invalid request reached the application or advertised a job: %v", api.requests)
				}
				return
			}
			want := contracts.AdminWebsiteCreateDerivativeRequest{
				SchemaKind: tc.kind,
				FieldPath:  "/image", SourceFileID: sourceID, IdempotencyKey: idempotencyKey,
			}
			if tc.scope == "saved" {
				want.SnapshotID, want.PlacementID = snapshotID, "hero"
			} else {
				want.FeatureKey, want.FeatureVersion = "hero", "1.2.3"
			}
			if len(api.requests) != 1 || api.requests[0] != want {
				t.Fatalf("requests = %+v, want [%+v]", api.requests, want)
			}
			if res.Header().Get("Location") != "/api/admin/media/jobs/media-job" || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected response headers: %v", res.Header())
			}
		})
	}
}

func TestRetiredWebsiteEndpointsAreNotRegistered(t *testing.T) {
	t.Run("TEMPLATE-SHELL-005", testRetiredWebsiteEndpointsAreNotRegistered)
}

func testRetiredWebsiteEndpointsAreNotRegistered(t *testing.T) {
	handler, err := NewHandler(&mediaContractAPI{}, Config{
		MaxJSONBytes: 4096, DefaultPageSize: 20, MaxPageSize: 100,
		AllowedOrigins: []string{"https://admin.example.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/api/admin/site/document-shell",
		"/api/admin/site/document-shell/publications",
		"/api/admin/templates",
		"/api/admin/pages/22222222-2222-4222-8222-222222222222/template-applications",
	} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, nil))
			if response.Code != http.StatusNotFound && response.Code != http.StatusMethodNotAllowed {
				t.Fatalf("retired endpoint returned %d", response.Code)
			}
		})
	}
}
