package command

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/core/infrastructure/localstorage"
	"github.com/Zubrium/cdn/core/infrastructure/sqlite"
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
	database, err := sqlite.Open(context.Background(), sqlite.Config{Path: source, MaxConnections: 2, BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.SQL.Exec(`INSERT INTO access_users(id,name,active,can_manage_administrators) VALUES(?,?,1,0)`,
		"cdd46241-c07e-45fd-b8e9-dffac98dd908", "CLI backup operator"); err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "config.yaml")
	objectDirectory := filepath.Join(root, "objects")
	writeSQLiteMaintenanceConfig(t, configPath, source, objectDirectory)
	objectLock, err := localstorage.Acquire(filepath.Join(objectDirectory, ".website-engine.lock"))
	if err != nil {
		t.Fatal(err)
	}
	var busyStdout, busyStderr strings.Builder
	if code := Run([]string{"--sqlite-backup", configPath, filepath.Join(root, "backup", "busy.db")}, &busyStdout, &busyStderr); code == 0 {
		_ = objectLock.Close()
		t.Fatal("offline database backup proceeded while the configured FS object store was open")
	}
	if err := objectLock.Close(); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(root, "backup", "core.db")
	var stdout, stderr strings.Builder
	if code := Run([]string{"--sqlite-backup", configPath, backup}, &stdout, &stderr); code != 0 {
		t.Fatalf("backup command code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("backup command did not publish its output: %v", err)
	}

	restored := filepath.Join(root, "restore", "core.db")
	writeSQLiteMaintenanceConfig(t, configPath, restored, objectDirectory)
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"--sqlite-restore", configPath, backup}, &stdout, &stderr); code != 0 {
		t.Fatalf("restore command code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	opened, err := sqlite.OpenExisting(context.Background(), sqlite.Config{Path: restored, MaxConnections: 2, BusyTimeout: time.Second})
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	defer opened.Close()
	var count int
	if err := opened.SQL.QueryRow(`SELECT count(*) FROM access_users WHERE id=? AND name=?`,
		"cdd46241-c07e-45fd-b8e9-dffac98dd908", "CLI backup operator").Scan(&count); err != nil || count != 1 {
		t.Fatalf("restored row count=%d err=%v", count, err)
	}
}

func TestSQLiteOfflineCommandsRejectInvalidShapeBeforeOpeningPaths(t *testing.T) {
	var stdout, stderr strings.Builder
	if code := Run([]string{"--sqlite-backup", "only-config.yaml"}, &stdout, &stderr); code == 0 {
		t.Fatal("backup command accepted a missing destination")
	}
	if !strings.Contains(stderr.String(), "usage") {
		t.Fatalf("invalid command did not explain required arguments: %q", stderr.String())
	}
}

func writeSQLiteMaintenanceConfig(t *testing.T, path, databasePath, objectDirectory string) {
	t.Helper()
	content := fmt.Sprintf("core:\n  database_type: sqlite\n  sqlite_path: %q\n  sqlite_busy_timeout: 1s\n  max_connections: 2\n  object_store_type: fs\n  fs_directory: %q\n", databasePath, objectDirectory)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
