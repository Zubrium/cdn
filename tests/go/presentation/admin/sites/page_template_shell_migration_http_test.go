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

const templateMigrationHTTPID = "9a1fdfb8-4a1b-4786-a3e8-1a71ed48a601"

type templateMigrationHTTPAPI struct {
	contracts.AdminWebsiteAPI
	requests []contracts.AdminWebsiteMigratePageTemplateShellRequest
	result   contracts.AdminWebsitePageTemplate
}

func (api *templateMigrationHTTPAPI) Authenticate(ctx context.Context, credential string) (context.Context, error) {
	if credential != documentShellCredential {
		return nil, contracts.ErrAdminWebsiteUnauthorized
	}
	return ctx, nil
}

func (api *templateMigrationHTTPAPI) MigratePageTemplateShell(_ context.Context, request contracts.AdminWebsiteMigratePageTemplateShellRequest) (contracts.AdminWebsitePageTemplate, error) {
	api.requests = append(api.requests, request)
	return api.result, nil
}

func TestPageTemplateShellMigrationHTTPAcceptance(t *testing.T) {
	t.Run("TEMPLATE-SHELL-005", testPageTemplateShellMigrationRequiresExplicitZeroDraftPin)
}

func testPageTemplateShellMigrationRequiresExplicitZeroDraftPin(t *testing.T) {
	shell := documentshell.Standard()
	digest, err := documentshell.Digest(shell)
	if err != nil {
		t.Fatal(err)
	}
	api := &templateMigrationHTTPAPI{result: contracts.AdminWebsitePageTemplate{
		ID: templateMigrationHTTPID, Name: "Legacy", Description: "", Revision: 2,
		Digest: strings.Repeat("a", 64), UpdatedAt: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
		Configuration: contracts.AdminWebsitePageTemplateConfiguration{
			SchemaVersion: 3,
			Payload: contracts.AdminWebsiteSnapshotPayload{
				Config:   json.RawMessage(`{"format_version":3,"page":{"id":"template-page","name":"Landing","placements":[]}}`),
				Metadata: json.RawMessage(`{"formatVersion":1,"siteName":"Landing","pages":{}}`),
			},
			FeaturePins:   map[string]string{},
			CustomFields:  &contracts.AdminWebsitePageCustomFields{Schema: []contracts.AdminWebsiteCustomField{}, Values: map[string]json.RawMessage{}},
			DocumentShell: &shell,
		},
	}}
	handler, err := NewHandler(api, Config{MaxJSONBytes: 4096, DefaultPageSize: 20, MaxPageSize: 100,
		AllowedOrigins: []string{"https://admin.example.test"}})
	if err != nil {
		t.Fatal(err)
	}
	request := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/templates/"+templateMigrationHTTPID+"/shell-migrations", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+documentShellCredential)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("If-Match", `"1"`)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	omittedZero := request(`{"expected_shell_draft_digest":"` + digest + `"}`)
	if omittedZero.Code != http.StatusBadRequest || len(api.requests) != 0 {
		t.Fatalf("omitted zero shell revision: status=%d calls=%d body=%s, want 400 with no call", omittedZero.Code, len(api.requests), omittedZero.Body.String())
	}

	explicitZero := request(`{"expected_shell_draft_revision":0,"expected_shell_draft_digest":"` + digest + `"}`)
	if explicitZero.Code != http.StatusOK || len(api.requests) != 1 || api.requests[0].ExpectedRevision != 1 ||
		api.requests[0].ExpectedShellDraftRevision != 0 || api.requests[0].ExpectedShellDraftDigest != digest ||
		explicitZero.Header().Get("ETag") != `"2"` {
		t.Fatalf("explicit zero shell revision: status=%d calls=%+v headers=%v body=%s", explicitZero.Code, api.requests, explicitZero.Header(), explicitZero.Body.String())
	}
}
