package coordinatoradmin

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/presentation/httpauth"
)

type shardingFake struct {
	calls   int
	action  contracts.ShardingAction
	request contracts.ShardingRequest
	err     error
}

func (f *shardingFake) Execute(_ context.Context, a contracts.ShardingAction, r contracts.ShardingRequest) (contracts.ShardingResponse, error) {
	f.calls++
	f.action = a
	f.request = r
	return contracts.ShardingResponse{}, f.err
}

func TestShardingHTTPBoundary(t *testing.T) {
	fake := &shardingFake{}
	h, err := NewShardingHandler(fake, []string{"https://admin.example"}, 1024)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, body string
		action             contracts.ShardingAction
		status             int
	}{
		{"GET", "/permissions", "", contracts.ShardingPermissions, 200},
		{"GET", "/shards", "", contracts.ShardingShards, 200},
		{"GET", "/placement?module=engine.website&namespace=records", "", contracts.ShardingPlacement, 200},
		{"POST", "/shards/shard_a/register", "", contracts.ShardingRegister, 204},
		{"POST", "/shards/shard_a/drain", "", contracts.ShardingDrain, 204},
		{"POST", "/shards/shard_a/detach", "", contracts.ShardingDetach, 204},
		{"POST", "/migrations", `{"module":"engine.website","namespace":"records","partition":0,"generation":1,"source":"a","target":"b"}`, contracts.ShardingMigrate, 202},
		{"GET", "/migrations/" + strings.Repeat("a", 64), "", contracts.ShardingMigration, 200},
		{"GET", "/balancing", "", contracts.ShardingBalancing, 200},
		{"POST", "/balancing", `{"enabled":false}`, contracts.ShardingSetBalancing, 200},
		{"GET", "/resources", "", contracts.ShardingResources, 200},
		{"GET", "/coordinator-pools", "", contracts.ShardingPools, 200},
		{"GET", "/audit?limit=50", "", contracts.ShardingAudit, 200},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/api/coordinator/sharding"+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer credential")
			req.Header.Set("Content-Type", "application/json")
			if tc.action == contracts.ShardingMigrate {
				req.Header.Set("Idempotency-Key", "move-1")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.status || fake.action != tc.action || fake.request.Subject.Credential != "credential" {
				t.Fatalf("status %d action %s", w.Code, fake.action)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing no-store")
			}
		})
	}
}

func TestShardingHTTPRejectsUnsafeRequestsBeforeDispatch(t *testing.T) {
	fake := &shardingFake{}
	h, err := NewShardingHandler(fake, []string{"https://admin.example"}, 128)
	if err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		name, body                   string
		cookie, bearer, origin, csrf bool
		status                       int
	}{
		{"missing auth", `{"enabled":true}`, false, false, false, false, 401},
		{"ambiguous auth", `{"enabled":true}`, true, true, true, true, 400},
		{"wrong origin", `{"enabled":true}`, true, false, false, true, 403},
		{"missing csrf", `{"enabled":true}`, true, false, true, false, 403},
		{"duplicate key", `{"enabled":true,"enabled":false}`, false, true, false, false, 400},
		{"unknown field", `{"enabled":true,"url":"https://example.test"}`, false, true, false, false, 400},
		{"missing value", `{}`, false, true, false, false, 400},
		{"oversize", strings.Repeat("x", 129), false, true, false, false, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/api/coordinator/sharding/balancing", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if tc.cookie {
				req.AddCookie(&http.Cookie{Name: httpauth.SessionCookieName, Value: "ss_" + token})
				req.AddCookie(&http.Cookie{Name: httpauth.CSRFCookieName, Value: token})
			}
			if tc.bearer {
				req.Header.Set("Authorization", "Bearer credential")
			}
			if tc.origin {
				req.Header.Set("Origin", "https://admin.example")
			}
			if tc.csrf {
				req.Header.Set("X-CSRF-Token", token)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("got %d want %d", w.Code, tc.status)
			}
		})
	}
	if fake.calls != 0 {
		t.Fatal("invalid request reached Core")
	}
	fake.err = errors.Join(contracts.ErrAccessForbidden, errors.New("private diagnostic"))
	req := httptest.NewRequest("GET", "/api/coordinator/sharding/shards", nil)
	req.Header.Set("Authorization", "Bearer credential")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 403 || strings.Contains(w.Body.String(), "private") {
		t.Fatal("unsafe authorization error")
	}
}
