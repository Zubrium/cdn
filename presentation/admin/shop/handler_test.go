package shopapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
)

type testAPI struct {
	API
	calls int
	start shop.StartRequest
}

func (a *testAPI) Authenticate(ctx context.Context, _ string, _ bool) (context.Context, error) {
	return ctx, nil
}
func (a *testAPI) Register(_ context.Context, in shop.SourceInput, _ string) (shop.Source, error) {
	a.calls++
	return shop.Source{ID: "source", GitHub: shopmanifestSource(in)}, nil
}
func shopmanifestSource(in shop.SourceInput) shopmanifest.Source {
	return shopmanifest.Source{Owner: in.Owner, Repository: in.Repository}
}
func (a *testAPI) Start(_ context.Context, in shop.StartRequest) (shop.StartResult, error) {
	a.calls++
	a.start = in
	return shop.StartResult{WorkflowID: "workflow"}, nil
}
func TestShopHTTPTransport(t *testing.T) {
	api := &testAPI{}
	h, err := NewHandler(api, Config{MaxJSONBytes: 256, DefaultPageSize: 10, MaxPageSize: 100, AllowedOrigins: []string{"https://admin.example"}})
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	valid := `{"owner":"acme","repository":"widgets","poll_interval_seconds":60}`
	for _, tc := range []struct {
		name, body                 string
		cookie, csrf, bearer, idem bool
		status, calls              int
	}{
		{"unauthenticated", valid, false, false, false, true, 401, 0},
		{"ambiguous", valid, true, true, true, true, 401, 0},
		{"missing csrf", valid, true, false, false, true, 403, 0},
		{"cookie and csrf", valid, true, true, false, true, 201, 1},
		{"bearer", valid, false, false, true, true, 201, 1},
		{"missing idempotency", valid, false, false, true, false, 400, 0},
		{"unknown field", `{"owner":"acme","repository":"widgets","poll_interval_seconds":60,"extra":1}`, false, false, true, true, 400, 0},
		{"duplicate field", `{"owner":"acme","owner":"other","repository":"widgets","poll_interval_seconds":60}`, false, false, true, true, 400, 0},
		{"oversize", strings.Repeat("x", 257), false, false, true, true, 413, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api.calls = 0
			r := httptest.NewRequest(http.MethodPost, "/api/admin/shop/sources", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			if tc.cookie {
				r.AddCookie(&http.Cookie{Name: "zubrium_admin_session", Value: "ss_" + token})
			}
			if tc.csrf {
				r.Header.Set("Origin", "https://admin.example")
				r.AddCookie(&http.Cookie{Name: "zubrium_admin_csrf", Value: token})
				r.Header.Set("X-CSRF-Token", token)
			}
			if tc.bearer {
				r.Header.Set("Authorization", "Bearer credential")
			}
			if tc.idem {
				r.Header.Set("Idempotency-Key", "test")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || api.calls != tc.calls || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, api.calls, w.Body.String())
			}
		})
	}
}
func TestImportRequiresExplicitPreviewChoice(t *testing.T) {
	api := &testAPI{}
	h, err := NewHandler(api, Config{MaxJSONBytes: 1024, DefaultPageSize: 10, MaxPageSize: 100, AllowedOrigins: []string{"https://admin.example"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body    string
		status  int
		preview bool
	}{
		{`{"release_id":1,"key":"button","version":"1.0.0"}`, 400, false},
		{`{"release_id":1,"key":"button","version":"1.0.0","preview":false}`, 202, false},
		{`{"release_id":1,"key":"button","version":"1.0.0","preview":true}`, 202, true},
	} {
		r := httptest.NewRequest("POST", "/api/admin/shop/sources/source/imports", strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer test")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status || (tc.status == 202 && api.start.Preview != tc.preview) {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
}
