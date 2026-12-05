package sqlite

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/core/domain/access"
	"github.com/Zubrium/cdn/core/domain/engine_data"
	"github.com/Zubrium/cdn/core/infrastructure/identity"
	"github.com/Zubrium/cdn/core/infrastructure/postgres"
)

func TestSQLiteIdentityAndSessionRepositoryAcceptance(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(dir, "identity.db"), MaxConnections: 4, BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	repository := postgres.IdentityRepository{Pool: db.RelationalPool()}
	ctx := context.Background()
	secret, created, err := repository.Bootstrap(ctx, "", map[string]access.Level{"administrator": access.LevelWrite, "upload": access.LevelWrite})
	if err != nil {
		t.Fatal(err)
	}
	if !created || secret == "" {
		t.Fatalf("bootstrap created=%v secret-empty=%v", created, secret == "")
	}
	principal, err := repository.Authenticate(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	if !principal.Active || !principal.CanManageAdministrators {
		t.Fatalf("unexpected principal: %+v", principal)
	}
	assignments, err := repository.Assignments(ctx, principal.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(assignments) != 2 {
		t.Fatalf("assignments=%+v", assignments)
	}
	createdID, credential, err := repository.CreatePrincipalWithAccess(ctx, principal, "Second operator", nil, true, map[string]access.Level{"administrator": access.LevelRead})
	if err != nil {
		t.Fatal(err)
	}
	if createdID == "" || credential == "" {
		t.Fatal("principal credential was not issued")
	}
	second, err := repository.Authenticate(ctx, credential)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != createdID {
		t.Fatalf("authenticated principal=%s want=%s", second.ID, createdID)
	}
	if err := repository.SetGroupAccess(ctx, principal, createdID, "upload", access.LevelRead); err != nil {
		t.Fatal(err)
	}
	level, err := repository.GroupAccess(ctx, principal, createdID, "upload")
	if err != nil || level != access.LevelRead {
		t.Fatalf("group access=%v err=%v", level, err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	idle := now.Add(30 * time.Minute)
	absolute := now.Add(2 * time.Hour)
	token := strings.Repeat("s", 48)
	credentialHash := identity.HashSecret(credential)
	tokenHash := identity.HashSecret(token)
	createdSession, err := repository.CreateSession(ctx, credentialHash, tokenHash, now, idle, absolute)
	if err != nil {
		t.Fatal(err)
	}
	if createdSession.Principal.ID != createdID {
		t.Fatalf("session principal=%s want=%s", createdSession.Principal.ID, createdID)
	}
	usedAt := now.Add(time.Minute)
	authenticated, err := repository.AuthenticateSession(ctx, tokenHash, usedAt, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if authenticated.ID != createdSession.ID || !authenticated.LastSeenAt.Equal(usedAt) {
		t.Fatalf("session after use: %+v", authenticated)
	}
	if err := repository.RevokeSession(ctx, tokenHash, usedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.AuthenticateSession(ctx, tokenHash, usedAt.Add(2*time.Minute), 10*time.Minute); err == nil {
		t.Fatal("revoked session authenticated")
	}
}

func TestSQLiteEngineDataRepositoryAcceptance(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(dir, "engine-data.db"), MaxConnections: 4, BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	coreRepository := postgres.EngineDataRepository{Pool: db.RelationalPool()}
	ctx := context.Background()
	key := engine_data.Key{Namespace: "content/entry", ScopeType: "locale", ScopeID: "ru", RecordKey: "welcome"}
	value := engine_data.Value{Payload: []byte(`{"title":"Hello"}`), PayloadVersion: 1, IndexData: []byte(`{"kind":"article","locale":"ru"}`)}
	first, err := coreRepository.Put(ctx, "website", key, value, 0, 4096, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != 1 {
		t.Fatalf("first revision=%d", first.Revision)
	}
	secondValue := engine_data.Value{Payload: []byte(`{"title":"Updated"}`), PayloadVersion: 1, IndexData: []byte(`{"kind":"article","locale":"ru"}`)}
	second, err := coreRepository.Put(ctx, "website", key, secondValue, first.Revision, 4096, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if second.Revision <= first.Revision {
		t.Fatalf("revision did not increase: %d -> %d", first.Revision, second.Revision)
	}
	got, err := coreRepository.Get(ctx, "website", key)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Payload) != string(secondValue.Payload) {
		t.Fatalf("payload=%s", got.Payload)
	}
	keys, records, _, err := coreRepository.List(ctx, "website", key.Namespace, key.ScopeType, key.ScopeID, "", []engine_data.ContainmentSelector{{Alternatives: []json.RawMessage{json.RawMessage(`{"kind":"article"}`)}}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || len(records) != 1 || keys[0].RecordKey != "welcome" {
		t.Fatalf("listed keys=%+v records=%+v", keys, records)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenExisting(ctx, Config{Path: filepath.Join(dir, "engine-data.db"), MaxConnections: 4, BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("reopen after revision allocation: %v", err)
	}
	third, err := (postgres.EngineDataRepository{Pool: db.RelationalPool()}).Put(ctx, "website", key,
		engine_data.Value{Payload: []byte(`{"title":"reopened"}`), PayloadVersion: 1, IndexData: []byte(`{"kind":"article"}`)}, second.Revision, 4096, 4096)
	if err != nil || third.Revision <= second.Revision {
		t.Fatalf("revision after reopen=%d previous=%d err=%v", third.Revision, second.Revision, err)
	}
}
