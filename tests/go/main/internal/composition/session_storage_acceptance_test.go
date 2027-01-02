package composition

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	adminapi "github.com/Zubrium/cdn/presentation/admin/base/admin/main"
	adminhttp "github.com/Zubrium/cdn/presentation/httpauth"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestAdminPersistentSessionsAcrossRestartAndRevocation(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	objects := filepath.Join(root, "objects")
	if err := os.Mkdir(objects, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := platform.RuntimeConfig{
		ExecutionProfile: platform.Full, ResilienceProfile: platform.Standalone, FileReadPolicies: map[platform.FileClass]platform.FileReadPolicy{platform.FileCritical: {Mode: platform.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}, platform.FileRebuildable: {Mode: platform.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}, platform.FileEphemeral: {Mode: platform.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}},
		Resources:        platform.ResourceConfig{Total: 3, PinnedConnections: 1, Critical: platform.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 16, Wait: time.Second}, Interactive: platform.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 16, Wait: time.Second}, Background: platform.ResourceLane{MaxConcurrent: 2, Queue: 16, Wait: time.Second}},
		Database:         platform.DatabaseConfig{PrimaryMode: platform.LocalPrimary, Type: platform.DatabaseTypeSQLite, SQLitePath: filepath.Join(root, "core.db"), SQLiteBusyTimeout: 2 * time.Second, MaxConnections: 4},
		ObjectStore:      platform.ObjectStoreConfig{Type: "fs", Directory: objects},
		AccessGroups:     map[string]platform.AccessLevel{"content": platform.AccessLevelWrite},
		MaxMetadataBytes: 1 << 16, MaxObjectBytes: 1 << 20, MaxCachedObjectBytes: 512,
		MaintenanceInterval: time.Hour, MaintenanceTimeout: time.Second, PendingTTL: time.Hour, MaintenanceBatchSize: 10,
		SessionRenewInterval: time.Minute, EphemeralSessionCapacity: 32, SessionIdleTTL: time.Hour, SessionAbsoluteTTL: 24 * time.Hour,
		ModuleData: platform.ModuleDataLimits{MaxEphemeralRecords: 1024, MaxEphemeralBytes: 64 << 20, MaxPayloadBytes: 1 << 20, MaxIndexBytes: 1 << 16, MaxBatchBytes: 8 << 20, MaxPageBytes: 2 << 20,
			MaxSelectors: 16, MaxSelectorValues: 64, MaxPageSize: 100, MaxBatchOperations: 64},
	}
	ctx := context.Background()
	runtime, bootstrap, err := platform.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if runtime != nil {
			_ = runtime.Close()
		}
	}()
	ops := coreAdminIdentityOperations{core: &coreComponent{runtime: runtime}}
	admin := contracts.AuthorizationSubject{Credential: bootstrap}
	user, err := ops.CreatePrincipal(ctx, admin, contracts.CreatePrincipalInput{Name: "Participant", GroupAccess: map[string]contracts.AccessLevel{"content": contracts.AccessLevelRead}})
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := ops.ListCredentials(ctx, admin, user.ID)
	if err != nil || len(credentials) != 1 {
		t.Fatalf("list credentials: %v", err)
	}
	handler := newSessionAcceptanceHandler(t, runtime)
	untrusted := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/admin/session", strings.NewReader("{}"))
	untrusted.Header.Set("Origin", "https://untrusted.example.test")
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, untrusted)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("untrusted origin status = %d", denied.Code)
	}
	sessionRequest(t, handler, http.MethodPost, `{"credential":"invalid","mode":"ephemeral"}`, nil, "", http.StatusBadRequest)
	login := sessionRequest(t, handler, http.MethodPost, `{"credential":"`+user.Credential+`"}`, nil, "", http.StatusCreated)
	cookies := login.Result().Cookies()
	if len(cookies) != 2 || cookies[0].Name != adminhttp.SessionCookieName || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode ||
		cookies[1].Name != adminhttp.CSRFCookieName || cookies[1].HttpOnly {
		t.Fatal("login did not set the expected session and CSRF cookies")
	}
	sessionRequest(t, handler, http.MethodGet, "", cookies, "", http.StatusOK)
	sessionRequest(t, handler, http.MethodDelete, "", cookies, "", http.StatusForbidden)
	created, err := ops.CreateSession(ctx, user.Credential)
	if err != nil || !strings.HasPrefix(created.Token, "ss_") {
		t.Fatalf("persistent login: %v", err)
	}
	access := coreRuntimeAccess{runtime: runtime}
	subject := contracts.AuthorizationSubject{SessionToken: created.Token}
	if err := access.RequireGroupLevel(ctx, subject, []string{"content"}, contracts.AccessLevelRead); err != nil {
		t.Fatal(err)
	}
	loggedOut, err := ops.CreateSession(ctx, user.Credential)
	if err != nil {
		t.Fatal(err)
	}
	if err := ops.RevokeSession(ctx, loggedOut.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := access.AuthenticateSession(ctx, loggedOut.Token); !errors.Is(err, contracts.ErrAccessUnauthorized) {
		t.Fatalf("logout: %v", err)
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	runtime = nil
	runtime, _, err = platform.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	ops = coreAdminIdentityOperations{core: &coreComponent{runtime: runtime}}
	handler = newSessionAcceptanceHandler(t, runtime)
	sessionRequest(t, handler, http.MethodGet, "", cookies, "", http.StatusOK)
	sessionRequest(t, handler, http.MethodDelete, "", cookies, cookies[1].Value, http.StatusNoContent)
	sessionRequest(t, handler, http.MethodGet, "", cookies, "", http.StatusUnauthorized)

	access = coreRuntimeAccess{runtime: runtime}
	if err := access.RequireGroupLevel(ctx, subject, []string{"content"}, contracts.AccessLevelRead); err != nil {
		t.Fatalf("after restart: %v", err)
	}
	if err := ops.RevokeCredential(ctx, admin, credentials[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := access.RequireGroupLevel(ctx, subject, []string{"content"}, contracts.AccessLevelRead); !errors.Is(err, contracts.ErrAccessUnauthorized) {
		t.Fatalf("revoked credential: %v", err)
	}
}

func newSessionAcceptanceHandler(t *testing.T, runtime *platform.Runtime) http.Handler {
	t.Helper()
	keys := append(bus.AdminIdentityOperationKeys(), contracts.AccessAuthenticateOperation().Key,
		contracts.AccessAuthenticateSessionOperation().Key, contracts.AccessRequireGroupOperation().Key)
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 16}, keys...)
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.RegisterAdminIdentity(dispatcher, coreAdminIdentityOperations{core: &coreComponent{runtime: runtime}}); err != nil {
		t.Fatal(err)
	}
	if err := bus.RegisterCoreAccess(dispatcher, coreRuntimeAccess{runtime: runtime}, map[string][]string{"admin.identity": {"content"}}); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	scoped := bus.NewModuleDispatcher(dispatcher, "admin.identity")
	access, err := contracts.NewCoreAccessClient(scoped)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := contracts.NewAdminIdentityClient(scoped)
	if err != nil {
		t.Fatal(err)
	}
	adapter := adminIdentityAdapter{access: access, identity: identity}
	handler, err := adminapi.NewHandlerWithSessions(adapter, adapter, adminapi.Config{
		MaxJSONBytes: 4096, SessionCookieSecure: true, AllowedOrigins: []string{"https://admin.example.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func sessionRequest(t *testing.T, handler http.Handler, method, body string, cookies []*http.Cookie, csrf string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "https://admin.example.test/api/admin/session", strings.NewReader(body))
	req.Header.Set("Origin", "https://admin.example.test")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != status {
		t.Fatalf("%s session status = %d, want %d", method, response.Code, status)
	}
	return response
}
