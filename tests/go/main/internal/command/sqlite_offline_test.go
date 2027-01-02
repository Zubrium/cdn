package command

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestSQLiteOfflineBackupAndRestoreCommands(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"source", "backup", "restore", "objects"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(root, "source", "core.db")
	objects := filepath.Join(root, "objects")
	cfg := platform.RuntimeConfig{
		ExecutionProfile: platform.Full, ResilienceProfile: platform.Standalone, FileReadPolicies: map[platform.FileClass]platform.FileReadPolicy{platform.FileCritical: {Mode: platform.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}, platform.FileRebuildable: {Mode: platform.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}, platform.FileEphemeral: {Mode: platform.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}},
		Resources:        platform.ResourceConfig{Total: 3, PinnedConnections: 1, Critical: platform.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 16, Wait: time.Second}, Interactive: platform.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 16, Wait: time.Second}, Background: platform.ResourceLane{MaxConcurrent: 2, Queue: 16, Wait: time.Second}},
		Database:         platform.DatabaseConfig{PrimaryMode: platform.LocalPrimary, Type: platform.DatabaseTypeSQLite, SQLitePath: source, SQLiteBusyTimeout: time.Second, MaxConnections: 4},
		ObjectStore:      platform.ObjectStoreConfig{Type: "fs", Directory: objects},
		AccessGroups:     map[string]platform.AccessLevel{"content": platform.AccessLevelWrite},
		MaxMetadataBytes: 1 << 16, MaxObjectBytes: 1 << 20, MaxCachedObjectBytes: 512,
		MaintenanceInterval: time.Hour, MaintenanceTimeout: time.Second, PendingTTL: time.Hour, MaintenanceBatchSize: 10,
		SessionRenewInterval: time.Minute, EphemeralSessionCapacity: 1024, SessionIdleTTL: time.Hour, SessionAbsoluteTTL: 24 * time.Hour,
		ModuleData: platform.ModuleDataLimits{MaxEphemeralRecords: 1024, MaxEphemeralBytes: 64 << 20, MaxPayloadBytes: 1 << 20, MaxIndexBytes: 1 << 16, MaxBatchBytes: 8 << 20, MaxPageBytes: 2 << 20,
			MaxSelectors: 16, MaxSelectorValues: 64, MaxPageSize: 100, MaxBatchOperations: 64},
	}
	ctx := context.Background()
	runtime, secret, err := platform.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "config.yaml")
	writeSQLiteMaintenanceConfig(t, configPath, source, objects)
	var stdout, stderr strings.Builder
	if code := Run([]string{"--sqlite-backup", configPath, filepath.Join(root, "backup", "busy.db")}, &stdout, &stderr); code == 0 {
		_ = runtime.Close()
		t.Fatal("offline backup proceeded while Core was running")
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "backup", "core.db")
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"--sqlite-backup", configPath, backup}, &stdout, &stderr); code != 0 {
		t.Fatalf("backup code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(root, "restore", "core.db")
	writeSQLiteMaintenanceConfig(t, configPath, restored, objects)
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"--sqlite-restore", configPath, backup}, &stdout, &stderr); code != 0 {
		t.Fatalf("restore code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	cfg.Database.SQLitePath = restored
	runtime, _, err = platform.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if _, _, err := runtime.Identity().Authenticate(ctx, secret); err != nil {
		t.Fatalf("restored credential: %v", err)
	}
}

func TestSQLiteOfflineCommandsRejectInvalidShapeBeforeOpeningPaths(t *testing.T) {
	var stdout, stderr strings.Builder
	if code := Run([]string{"--sqlite-backup", "only-config.yaml"}, &stdout, &stderr); code == 0 {
		t.Fatal("backup command accepted a missing destination")
	}
	if !strings.Contains(stderr.String(), "usage") {
		t.Fatalf("invalid command: %q", stderr.String())
	}
}

func writeSQLiteMaintenanceConfig(t *testing.T, path, databasePath, objectDirectory string) {
	t.Helper()
	content := fmt.Sprintf("core:\n  database_type: sqlite\n  sqlite_path: %q\n  sqlite_busy_timeout: 1s\n  max_connections: 4\n  object_store_type: fs\n  fs_directory: %q\n", databasePath, objectDirectory)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
