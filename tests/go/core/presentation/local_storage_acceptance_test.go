package presentation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/core/domain/access"
	"github.com/Zubrium/cdn/core/testsupport/s3mock"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSQLiteFilesystemRuntimeAcceptanceSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	databaseDir := filepath.Join(root, "database")
	objectsDir := filepath.Join(root, "objects")
	for _, path := range []string{databaseDir, objectsDir} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := localStorageRuntimeConfig(filepath.Join(databaseDir, "core.db"), ObjectStoreConfig{Type: "fs", Directory: objectsDir})
	ctx := context.Background()
	runtime, bootstrapSecret, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("start SQLite+FS Core runtime: %v", err)
	}
	if bootstrapSecret == "" {
		t.Fatal("fresh SQLite runtime did not issue bootstrap credential")
	}
	bootstrap, err := runtime.Authenticate(ctx, bootstrapSecret)
	if err != nil {
		_ = runtime.Close()
		t.Fatal(err)
	}
	if _, _, err := Start(ctx, config); err == nil {
		_ = runtime.Close()
		t.Fatal("second SQLite+FS runtime acquired an already open local store")
	}
	content := []byte("local object bytes")
	checksum := sha256.Sum256(content)
	requestKey := uuid.NewString()
	fileID, err := runtime.CreateFileVerified(ctx, bootstrap, requestKey, []string{"content"}, map[string]string{"purpose": "acceptance"},
		"application/octet-stream", int64(len(content)), hex.EncodeToString(checksum[:]), strings.NewReader(string(content)))
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("create file: %v", err)
	}
	replayedID, err := runtime.CreateFileVerified(ctx, bootstrap, requestKey, []string{"content"}, map[string]string{"purpose": "acceptance"},
		"application/octet-stream", int64(len(content)), hex.EncodeToString(checksum[:]), strings.NewReader(string(content)))
	if err != nil || replayedID != fileID {
		_ = runtime.Close()
		t.Fatalf("idempotent file replay returned id=%q err=%v", replayedID, err)
	}
	metadata, err := runtime.StatFile(ctx, bootstrap, fileID)
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("stat file: %v", err)
	}
	if err := runtime.UpdateFile(ctx, bootstrap, fileID, metadata.Revision, map[string]string{"purpose": "updated"}); err != nil {
		_ = runtime.Close()
		t.Fatalf("update file metadata: %v", err)
	}
	if err := runtime.UpdateFile(ctx, bootstrap, fileID, metadata.Revision, map[string]string{"purpose": "stale"}); err == nil {
		_ = runtime.Close()
		t.Fatal("stale file revision was accepted")
	}
	fileSet, err := runtime.CreateManagedFileSet(ctx, bootstrap, "acceptance", "sqlite-fs", "content")
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("create file set: %v", err)
	}
	fileSet, err = runtime.AddFileToManagedSet(ctx, bootstrap, fileSet.ID, fileID, fileSet.Revision)
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("add file to set: %v", err)
	}
	setFiles, _, err := runtime.ListFileSet(ctx, bootstrap, fileSet.ID, "", 10)
	if err != nil || len(setFiles) != 1 || setFiles[0].ID != fileID {
		_ = runtime.Close()
		t.Fatalf("list file set returned files=%+v err=%v", setFiles, err)
	}
	stagedID := uuid.NewString()
	stagedContent := []byte("temporary upload bytes")
	stagedChecksum := sha256.Sum256(stagedContent)
	if err := runtime.PutStagedObject(ctx, bootstrap, stagedID, []string{"content"}, int64(len(stagedContent)), hex.EncodeToString(stagedChecksum[:]), strings.NewReader(string(stagedContent))); err != nil {
		_ = runtime.Close()
		t.Fatalf("put staged object: %v", err)
	}
	createdSession, err := runtime.CreateSession(ctx, bootstrapSecret)
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("create credential-bound session: %v", err)
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}

	config.BootstrapSecret = bootstrapSecret
	restarted, _, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("restart SQLite+FS Core runtime: %v", err)
	}
	defer func() {
		if err := restarted.Close(); err != nil {
			t.Error(err)
		}
	}()
	persistedSession, _, err := restarted.AuthenticateSession(ctx, createdSession.Token)
	if err != nil {
		t.Fatalf("authenticate persisted session after restart: %v", err)
	}
	body, file, err := restarted.ReadFile(ctx, persistedSession, fileID)
	if err != nil {
		t.Fatalf("read persisted file after restart: %v", err)
	}
	content, err = io.ReadAll(body)
	closeErr := body.Close()
	if err != nil || closeErr != nil || string(content) != "local object bytes" || file.Size != int64(len(content)) ||
		file.ContentType != "application/octet-stream" || file.Metadata["purpose"] != "updated" {
		t.Fatalf("recovered file metadata=%+v content=%q readErr=%v closeErr=%v", file, content, err, closeErr)
	}
	rangeBody, rangedFile, err := restarted.ReadFileRange(ctx, persistedSession, fileID, 6, 11)
	if err != nil {
		t.Fatalf("read file range after restart: %v", err)
	}
	rangeContent, readErr := io.ReadAll(rangeBody)
	closeErr = rangeBody.Close()
	if readErr != nil || closeErr != nil || string(rangeContent) != "object" || rangedFile.ID != fileID {
		t.Fatalf("recovered range file=%+v content=%q readErr=%v closeErr=%v", rangedFile, rangeContent, readErr, closeErr)
	}
	setFiles, _, err = restarted.ListFileSet(ctx, persistedSession, fileSet.ID, "", 10)
	if err != nil || len(setFiles) != 1 || setFiles[0].ID != fileID {
		t.Fatalf("recovered file set returned files=%+v err=%v", setFiles, err)
	}
	stagedBody, stagedSize, stagedDigest, err := restarted.ReadStagedObject(ctx, persistedSession, stagedID)
	if err != nil {
		t.Fatalf("read staged object after restart: %v", err)
	}
	stagedBytes, readErr := io.ReadAll(stagedBody)
	closeErr = stagedBody.Close()
	if readErr != nil || closeErr != nil || string(stagedBytes) != string(stagedContent) || stagedSize != int64(len(stagedContent)) || stagedDigest != hex.EncodeToString(stagedChecksum[:]) {
		t.Fatalf("recovered staged bytes=%q size=%d digest=%q readErr=%v closeErr=%v", stagedBytes, stagedSize, stagedDigest, readErr, closeErr)
	}
	if err := restarted.DeleteStagedObject(ctx, persistedSession, stagedID); err != nil {
		t.Fatalf("delete recovered staged object: %v", err)
	}
}

func TestSQLiteS3RuntimeAcceptanceSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	databaseDir := filepath.Join(root, "database")
	if err := os.Mkdir(databaseDir, 0700); err != nil {
		t.Fatal(err)
	}
	server := s3mock.New()
	t.Cleanup(server.Close)
	config := localStorageRuntimeConfig(filepath.Join(databaseDir, "core.db"), ObjectStoreConfig{
		Type: "s3",
		S3:   S3Config{Endpoint: server.URL(), Region: "us-east-1", Bucket: "zubrium-core-qa-sqlite-s3", AccessKey: "test-access", SecretKey: "test-secret", PathStyle: true, AllowInsecureHTTP: true},
	})
	ctx := context.Background()
	runtime, bootstrapSecret, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("start SQLite+S3 Core runtime: %v", err)
	}
	bootstrap, err := runtime.Authenticate(ctx, bootstrapSecret)
	if err != nil {
		_ = runtime.Close()
		t.Fatal(err)
	}
	if _, _, err := Start(ctx, config); err == nil {
		_ = runtime.Close()
		t.Fatal("second SQLite+S3 runtime acquired an already open SQLite database")
	}
	content := []byte("sqlite database with S3 object")
	checksum := sha256.Sum256(content)
	fileID, err := runtime.CreateFileVerified(ctx, bootstrap, uuid.NewString(), []string{"content"}, map[string]string{"backend": "s3"},
		"application/octet-stream", int64(len(content)), hex.EncodeToString(checksum[:]), strings.NewReader(string(content)))
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("create S3-backed file: %v", err)
	}
	createdSession, err := runtime.CreateSession(ctx, bootstrapSecret)
	if err != nil {
		_ = runtime.Close()
		t.Fatal(err)
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}

	config.BootstrapSecret = bootstrapSecret
	restarted, _, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("restart SQLite+S3 Core runtime: %v", err)
	}
	defer func() {
		if err := restarted.Close(); err != nil {
			t.Error(err)
		}
	}()
	persistedSession, _, err := restarted.AuthenticateSession(ctx, createdSession.Token)
	if err != nil {
		t.Fatal(err)
	}
	body, file, err := restarted.ReadFile(ctx, persistedSession, fileID)
	if err != nil {
		t.Fatalf("read S3-backed file after restart: %v", err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)
	if err != nil || string(got) != string(content) || file.Metadata["backend"] != "s3" {
		t.Fatalf("recovered S3 file=%+v content=%q err=%v", file, got, err)
	}
}

func TestSQLiteFilesystemRuntimeCoordinatorAcceptance(t *testing.T) {
	root := t.TempDir()
	databaseDir := filepath.Join(root, "database")
	objectsDir := filepath.Join(root, "objects")
	for _, path := range []string{databaseDir, objectsDir} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	runtime, _, err := Start(ctx, localStorageRuntimeConfig(filepath.Join(databaseDir, "core.db"), ObjectStoreConfig{Type: "fs", Directory: objectsDir}))
	if err != nil {
		t.Fatalf("start SQLite+FS Core runtime: %v", err)
	}
	defer func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	}()
	for _, component := range []string{"coordinator", "engine.local"} {
		if err := runtime.Registry.Register(component); err != nil {
			t.Fatal(err)
		}
	}
	if err := runtime.StartCoordinator(ctx, CoordinatorRuntimeConfig{
		Fingerprint: strings.Repeat("d", 64), InstanceLease: 6 * time.Second, HeartbeatInterval: time.Second,
		RetryBase: time.Second, RetryMaximum: 5 * time.Second, MaxAttempts: 2, MaxWorkflowTasks: 10,
		MaxChildrenPerTask: 2, WorkflowRetention: time.Hour, ShutdownTimeout: 5 * time.Second,
		TaskClasses: []string{"engine.local"},
		Pools: []TaskPoolConfig{{ClassID: "engine.local", Enabled: true, Concurrency: 1, LeaseDuration: 4 * time.Second,
			TaskTimeout: 2 * time.Second, PollInterval: 10 * time.Millisecond,
			Executor: OperationExecutorFunc(func(context.Context, Task) (TaskOutcome, error) {
				return TaskOutcome{Result: json.RawMessage(`{"stored":true}`)}, nil
			})}},
	}); err != nil {
		t.Fatalf("start SQLite-backed Coordinator: %v", err)
	}
	if err := runtime.CoordinatorStartupReady(ctx); err != nil {
		t.Fatalf("SQLite Coordinator lease did not recover: %v", err)
	}
	if err := runtime.ActivateCoordinator(ctx); err != nil {
		t.Fatalf("activate SQLite Coordinator: %v", err)
	}
	client, err := runtime.NewWorkflowClient("engine.local")
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := client.Start(ctx, WorkflowStartRequest{
		OperationID: "persist", ContractVersion: 1, IdempotencyKey: "sqlite-runtime-coordinator",
		Payload: json.RawMessage(`{"request":"acceptance"}`),
	})
	if err != nil || !receipt.Created {
		t.Fatalf("SQLite Coordinator start receipt=%+v err=%v", receipt, err)
	}
	for {
		workflow, err := client.Get(ctx, receipt.WorkflowID)
		if err != nil {
			t.Fatalf("read SQLite Coordinator workflow: %v", err)
		}
		if workflow.State == "succeeded" {
			if string(workflow.Result) != `{"stored":true}` {
				t.Fatalf("SQLite Coordinator result=%s", workflow.Result)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("SQLite Coordinator did not persist its result: %v", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestPostgresFilesystemRuntimeAcceptanceSurvivesRestart(t *testing.T) {
	dsn := os.Getenv("TEST_CORE_LOCAL_STORAGE_POSTGRES_DATABASE_URL")
	migrationDSN := os.Getenv("TEST_CORE_LOCAL_STORAGE_POSTGRES_MIGRATION_DATABASE_URL")
	atlas := os.Getenv("TEST_ATLAS_BINARY")
	if dsn == "" || migrationDSN == "" || atlas == "" {
		t.Skip("dedicated disposable PostgreSQL users and pinned Atlas binary are not configured")
	}
	if err := ValidateDatabaseURLs(dsn, migrationDSN); err != nil {
		t.Fatalf("invalid disposable PostgreSQL user pair: %v", err)
	}
	parsed, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(parsed.ConnConfig.Database, "zubrium_core_qa_local_storage_") {
		t.Fatal("refusing PostgreSQL database outside the local-storage disposable namespace")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	probe, err := pgxpool.NewWithConfig(ctx, parsed)
	if err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := probe.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()`).Scan(&sessions); err != nil || sessions != 0 {
		probe.Close()
		t.Fatalf("refusing disposable PostgreSQL database with other sessions: count=%d err=%v", sessions, err)
	}
	var initialized bool
	if err := probe.QueryRow(ctx, `SELECT to_regclass('public.atlas_schema_revisions') IS NOT NULL OR to_regclass('access.users') IS NOT NULL OR EXISTS(SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname IN ('access','files','uploads','file_index','engine_data','coordination'))`).Scan(&initialized); err != nil {
		probe.Close()
		t.Fatal(err)
	}
	probe.Close()
	if initialized {
		t.Fatal("refusing PostgreSQL database that already contains Core schemas")
	}

	root := t.TempDir()
	objectsDir := filepath.Join(root, "objects")
	if err := os.Mkdir(objectsDir, 0700); err != nil {
		t.Fatal(err)
	}
	config := newCoreV2TestConfig(t, dsn, migrationDSN, "", "", "", "")
	config.Database.URL = withApplicationName(t, config.Database.URL, "local-storage-postgres-fs")
	config.ObjectStore = ObjectStoreConfig{Type: "fs", Directory: objectsDir}
	runtime, bootstrapSecret, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("start PostgreSQL+FS Core runtime: %v", err)
	}
	bootstrap, err := runtime.Authenticate(ctx, bootstrapSecret)
	if err != nil {
		_ = runtime.Close()
		t.Fatal(err)
	}
	content := []byte("PostgreSQL database with local objects")
	fileID, err := runtime.CreateFile(ctx, bootstrap, uuid.NewString(), []string{"content"}, map[string]string{"backend": "fs"},
		"application/octet-stream", int64(len(content)), strings.NewReader(string(content)))
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("create FS-backed file: %v", err)
	}
	createdSession, err := runtime.CreateSession(ctx, bootstrapSecret)
	if err != nil {
		_ = runtime.Close()
		t.Fatal(err)
	}
	if _, _, err := Start(ctx, config); err == nil {
		_ = runtime.Close()
		t.Fatal("second PostgreSQL+FS runtime acquired an already open filesystem store")
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}

	config.BootstrapSecret = bootstrapSecret
	restarted, _, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("restart PostgreSQL+FS Core runtime: %v", err)
	}
	defer func() {
		if err := restarted.Close(); err != nil {
			t.Error(err)
		}
	}()
	persistedSession, _, err := restarted.AuthenticateSession(ctx, createdSession.Token)
	if err != nil {
		t.Fatal(err)
	}
	body, file, err := restarted.ReadFile(ctx, persistedSession, fileID)
	if err != nil {
		t.Fatalf("read FS-backed file after restart: %v", err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)
	if err != nil || string(got) != string(content) || file.Metadata["backend"] != "fs" {
		t.Fatalf("recovered FS file=%+v content=%q err=%v", file, got, err)
	}
}

func localStorageRuntimeConfig(databasePath string, objectStore ObjectStoreConfig) RuntimeConfig {
	return RuntimeConfig{
		Database:      DatabaseConfig{Type: DatabaseTypeSQLite, SQLitePath: databasePath, SQLiteBusyTimeout: 2 * time.Second, MaxConnections: 8},
		ObjectStore:   objectStore,
		AccessGroups:  map[string]access.Level{"content": access.LevelWrite},
		CacheMaxBytes: 1 << 20, CacheTTL: time.Minute,
		MaxMetadataBytes: 1 << 16, MaxObjectBytes: 1 << 20, MaxCachedObjectBytes: 512,
		MaintenanceInterval: time.Hour, MaintenanceTimeout: time.Second, PendingTTL: time.Hour, MaintenanceBatchSize: 10,
		SessionIdleTTL: time.Hour, SessionAbsoluteTTL: 24 * time.Hour,
		ModuleData: ModuleDataLimits{MaxPayloadBytes: 1 << 20, MaxIndexBytes: 1 << 16, MaxBatchBytes: 8 << 20, MaxPageBytes: 2 << 20,
			MaxSelectors: 16, MaxSelectorValues: 64, MaxPageSize: 100, MaxBatchOperations: 64},
	}
}
