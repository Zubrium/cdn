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

	"github.com/Zubrium/cdn/pkg/contracts"
	adminhttp "github.com/Zubrium/cdn/presentation/httpauth"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestPersistentSessionsAndTransportProofAcrossRestartAndRevocation(t *testing.T) {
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
	admin, _, err := runtime.Identity().Authenticate(ctx, bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	id, credential, err := runtime.IdentityAdmin().CreatePrincipalWithAccess(ctx, admin, "Participant", nil, false, map[string]platform.AccessLevel{"content": platform.AccessLevelRead})
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := runtime.IdentityAdmin().ListCredentials(ctx, admin, id)
	if err != nil || len(credentials) != 1 {
		t.Fatalf("list credentials: %v", err)
	}

	// Preserve the cookie transport's origin and CSRF checks independently of the retired HTTP API.
	transport, err := adminhttp.New([]string{"https://admin.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "https://admin.example.test/", nil)
	req.Header.Set("Origin", "https://untrusted.example.test")
	if transport.ValidateSessionRequest(req) == nil {
		t.Fatal("untrusted origin accepted")
	}
	req.Header.Set("Origin", "https://admin.example.test")
	if transport.ValidateSessionRequest(req) == nil {
		t.Fatal("missing CSRF proof accepted")
	}
	proof := strings.Repeat("A", 43)
	req.AddCookie(&http.Cookie{Name: adminhttp.CSRFCookieName, Value: proof})
	req.Header.Set("X-CSRF-Token", proof)
	if err := transport.ValidateSessionRequest(req); err != nil {
		t.Fatal(err)
	}

	created, err := runtime.Sessions().CreateSession(ctx, credential, platform.SessionPersistent)
	if err != nil || !strings.HasPrefix(created.Token, "ss_") {
		t.Fatalf("persistent login: %v", err)
	}
	access := coreRuntimeAccess{runtime: runtime}
	subject := contracts.AuthorizationSubject{SessionToken: created.Token}
	if err := access.RequireGroupLevel(ctx, subject, []string{"content"}, contracts.AccessLevelRead); err != nil {
		t.Fatal(err)
	}
	loggedOut, err := runtime.Sessions().CreateSession(ctx, credential, platform.SessionPersistent)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Sessions().RevokeSession(ctx, loggedOut.Token); err != nil {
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
	access = coreRuntimeAccess{runtime: runtime}
	if err := access.RequireGroupLevel(ctx, subject, []string{"content"}, contracts.AccessLevelRead); err != nil {
		t.Fatalf("after restart: %v", err)
	}
	admin, _, err = runtime.Identity().Authenticate(ctx, bootstrap)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.IdentityAdmin().RevokeCredential(ctx, admin, credentials[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := access.RequireGroupLevel(ctx, subject, []string{"content"}, contracts.AccessLevelRead); !errors.Is(err, contracts.ErrAccessUnauthorized) {
		t.Fatalf("revoked credential: %v", err)
	}
}
