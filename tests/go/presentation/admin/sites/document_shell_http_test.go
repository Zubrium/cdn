package sitesapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

const (
	documentShellCredential = "fixture-document-shell-credential"
	documentShellRunID      = "a53fd73d-8c93-4926-9f27-2f73fcfe2047"
	documentShellRouteID    = "b63fd73d-8c93-4926-9f27-2f73fcfe2047"
)

type documentShellHTTPAPI struct {
	contracts.AdminWebsiteAPI
	shell      contracts.AdminWebsiteDocumentShell
	saves      []contracts.AdminWebsiteSaveDocumentShellRequest
	publishes  []contracts.AdminWebsitePublishDocumentShellRequest
	retryReads [][2]int64
}

func newDocumentShellHTTPAPI(t *testing.T) *documentShellHTTPAPI {
	t.Helper()
	digest, err := documentshell.Digest(documentshell.Standard())
	if err != nil {
		t.Fatal(err)
	}
	return &documentShellHTTPAPI{shell: contracts.AdminWebsiteDocumentShell{
		DraftDigest: digest, PublishedDigest: digest, Configuration: documentshell.Standard(),
	}}
}

func (api *documentShellHTTPAPI) Authenticate(ctx context.Context, credential string) (context.Context, error) {
	if credential != documentShellCredential {
		return nil, contracts.ErrAdminWebsiteUnauthorized
	}
	return ctx, nil
}

func (api *documentShellHTTPAPI) GetDocumentShell(context.Context) (contracts.AdminWebsiteDocumentShell, error) {
	return api.shell, nil
}

func (api *documentShellHTTPAPI) SaveDocumentShell(_ context.Context, request contracts.AdminWebsiteSaveDocumentShellRequest) (contracts.AdminWebsiteDocumentShell, error) {
	api.saves = append(api.saves, request)
	digest, err := documentshell.Digest(request.Configuration)
	if err != nil {
		return contracts.AdminWebsiteDocumentShell{}, err
	}
	api.shell.DraftRevision++
	api.shell.DraftDigest = digest
	api.shell.Configuration = request.Configuration
	api.shell.UpdatedAt = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	return api.shell, nil
}

func (api *documentShellHTTPAPI) PublishDocumentShell(_ context.Context, request contracts.AdminWebsitePublishDocumentShellRequest) (contracts.AdminWebsiteDocumentShell, error) {
	api.publishes = append(api.publishes, request)
	api.shell.PublishedRevision = request.ExpectedDraftRevision
	api.shell.PublishedDigest = api.shell.DraftDigest
	return api.shell, nil
}

func (api *documentShellHTTPAPI) AuthorizeDocumentShellRetry(_ context.Context, revision, expectedDraftRevision int64) (contracts.AdminWebsiteDocumentShell, error) {
	api.retryReads = append(api.retryReads, [2]int64{revision, expectedDraftRevision})
	return api.shell, nil
}

type documentShellPublicationHTTPAPI struct {
	responses contracts.DocumentShellPublicationResponse
	published []contracts.DocumentShellPublicationRequest
	statuses  []contracts.DocumentShellPublicationStatusRequest
	retries   []contracts.DocumentShellPublicationRetryRequest
	result    contracts.DocumentShellPublicationRun
}

func (api *documentShellPublicationHTTPAPI) Publish(_ context.Context, request contracts.DocumentShellPublicationRequest) (contracts.DocumentShellPublicationResponse, error) {
	api.published = append(api.published, request)
	return api.responses, nil
}

func (api *documentShellPublicationHTTPAPI) Status(_ context.Context, request contracts.DocumentShellPublicationStatusRequest) (contracts.DocumentShellPublicationResponse, error) {
	api.statuses = append(api.statuses, request)
	return api.responses, nil
}

func (api *documentShellPublicationHTTPAPI) Retry(_ context.Context, request contracts.DocumentShellPublicationRetryRequest) (contracts.DocumentShellPublicationRun, error) {
	api.retries = append(api.retries, request)
	return api.result, nil
}

func TestDocumentShellHTTPContractCoversReadSavePublishStatusAndRetry(t *testing.T) {
	website := newDocumentShellHTTPAPI(t)
	digest := website.shell.DraftDigest
	publication := &documentShellPublicationHTTPAPI{
		responses: contracts.DocumentShellPublicationResponse{
			Revision: 1, Digest: strings.Repeat("a", 64),
			Runs: []contracts.DocumentShellPublicationRun{{
				Revision: 1, Digest: strings.Repeat("a", 64), Locale: "en-US", RunID: documentShellRunID,
				WorkflowStarted: true, State: "failed",
				Targets: []contracts.PublicationTargetResult{{RouteID: documentShellRouteID, Locale: "en-US", State: "failed", ErrorCode: "worker_failed"}},
			}},
		},
		result: contracts.DocumentShellPublicationRun{
			Revision: 1, Digest: strings.Repeat("a", 64), Locale: "en-US", RunID: documentShellRunID,
			WorkflowStarted: true, State: "running",
			Targets: []contracts.PublicationTargetResult{{RouteID: documentShellRouteID, Locale: "en-US", State: "pending"}},
		},
	}
	handler, err := NewHandler(website, Config{
		MaxJSONBytes: 4096, DefaultPageSize: 20, MaxPageSize: 100,
		AllowedOrigins: []string{"https://admin.example.test"}, DocumentShellPublication: publication,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, ifMatch, idempotencyKey string, authenticated bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+documentShellCredential)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		if idempotencyKey != "" {
			req.Header.Set("Idempotency-Key", idempotencyKey)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	unauthorized := request(http.MethodGet, "/api/admin/site/document-shell", "", "", "", false)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated shell read status = %d, want 401", unauthorized.Code)
	}
	read := request(http.MethodGet, "/api/admin/site/document-shell", "", "", "", true)
	if read.Code != http.StatusOK || read.Header().Get("ETag") != `"0"` || !strings.Contains(read.Body.String(), `"draft_digest":"`+digest+`"`) {
		t.Fatalf("baseline shell read: status=%d headers=%v body=%s", read.Code, read.Header(), read.Body.String())
	}

	invalidConfig := documentshell.Standard()
	invalidConfig.Body = []documentshell.BodyNode{{Kind: documentshell.BodyElement, Tag: "main", Children: []documentshell.BodyNode{{Kind: documentshell.BodyOutsidePlacements}}}}
	invalidPayload, _ := json.Marshal(map[string]any{"configuration": invalidConfig})
	invalidSave := request(http.MethodPut, "/api/admin/site/document-shell", string(invalidPayload), `"0"`, "shell-save-invalid-0001", true)
	if invalidSave.Code != http.StatusBadRequest || len(website.saves) != 0 {
		t.Fatalf("invalid shell save reached Website: status=%d saves=%d body=%s", invalidSave.Code, len(website.saves), invalidSave.Body.String())
	}

	configuration := documentshell.Standard()
	configuration.Head = append(configuration.Head, documentshell.HeadNode{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#ffffff"})
	payload, err := json.Marshal(map[string]any{"configuration": configuration})
	if err != nil {
		t.Fatal(err)
	}
	saved := request(http.MethodPut, "/api/admin/site/document-shell", string(payload), `"0"`, "shell-save-valid-0001", true)
	if saved.Code != http.StatusOK || saved.Header().Get("ETag") != `"1"` || len(website.saves) != 1 || website.saves[0].ExpectedRevision != 0 || website.saves[0].IdempotencyKey != "shell-save-valid-0001" {
		t.Fatalf("shell save: status=%d headers=%v saves=%+v body=%s", saved.Code, saved.Header(), website.saves, saved.Body.String())
	}

	publication.responses.Digest = website.shell.DraftDigest
	publication.responses.Runs[0].Digest = website.shell.DraftDigest
	for i := range publication.responses.Runs[0].Targets {
		publication.responses.Runs[0].Targets[i].Locale = "en-US"
	}
	publication.result.Digest = website.shell.DraftDigest
	published := request(http.MethodPost, "/api/admin/site/document-shell/publications", `{"expected_published_revision":0}`, `"1"`, "shell-publish-valid-0001", true)
	if published.Code != http.StatusAccepted || len(website.publishes) != 1 || len(publication.published) != 1 ||
		publication.published[0].Revision != 1 || publication.published[0].Digest != website.shell.PublishedDigest || publication.published[0].IdempotencyKey != "shell-publish-valid-0001" {
		t.Fatalf("shell publish: status=%d website=%+v publication=%+v body=%s", published.Code, website.publishes, publication.published, published.Body.String())
	}
	status := request(http.MethodGet, "/api/admin/site/document-shell/publications/1", "", "", "", true)
	if status.Code != http.StatusOK || len(publication.statuses) != 1 || publication.statuses[0].Revision != 1 || publication.statuses[0].Digest != website.shell.PublishedDigest {
		t.Fatalf("shell publication status: code=%d requests=%+v body=%s", status.Code, publication.statuses, status.Body.String())
	}
	retried := request(http.MethodPost, "/api/admin/site/document-shell/publications/1/runs/"+documentShellRunID+"/retry", "", `"1"`, "shell-retry-valid-0001", true)
	if retried.Code != http.StatusOK || len(website.retryReads) != 1 || website.retryReads[0] != [2]int64{1, 1} || len(publication.retries) != 1 ||
		publication.retries[0].RunID != documentShellRunID || publication.retries[0].Digest != website.shell.PublishedDigest || publication.retries[0].IdempotencyKey != "shell-retry-valid-0001" {
		t.Fatalf("shell publication retry: status=%d auth=%+v retries=%+v body=%s", retried.Code, website.retryReads, publication.retries, retried.Body.String())
	}
}
