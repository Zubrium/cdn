package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestOfflineBackupAndRestorePreserveCoreRowsWithoutOverwrite(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	sourceConfig := Config{Path: filepath.Join(root, "source", "core.db"), MaxConnections: 2, BusyTimeout: time.Second}
	for _, directory := range []string{filepath.Dir(sourceConfig.Path), filepath.Join(root, "backup"), filepath.Join(root, "restore")} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	source, err := Open(context.Background(), sourceConfig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.SQL.Exec(`INSERT INTO access_users(id,name,active,can_manage_administrators) VALUES(?,?,1,0)`, uuid.NewString(), "Backup operator"); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(root, "backup", "core-backup.db")
	if err := Backup(context.Background(), sourceConfig, backupPath); err == nil {
		t.Fatal("backup proceeded while the Core database lock was held")
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Backup(context.Background(), sourceConfig, backupPath); err != nil {
		t.Fatalf("offline backup: %v", err)
	}
	backupInfo, err := os.Stat(backupPath)
	if err != nil || backupInfo.Mode().Perm() != 0600 || backupInfo.Size() == 0 {
		t.Fatalf("backup info=%v err=%v", backupInfo, err)
	}

	restoredConfig := Config{Path: filepath.Join(root, "restore", "core.db"), MaxConnections: 3, BusyTimeout: 2 * time.Second}
	if err := Restore(context.Background(), backupPath, restoredConfig); err != nil {
		t.Fatalf("offline restore: %v", err)
	}
	if err := Restore(context.Background(), backupPath, restoredConfig); err == nil {
		t.Fatal("restore overwrote an existing database")
	}
	restored, err := OpenExisting(context.Background(), restoredConfig)
	if err != nil {
		t.Fatalf("open restored database: %v", err)
	}
	var count int
	if err := restored.SQL.QueryRow(`SELECT count(*) FROM access_users WHERE name=?`, "Backup operator").Scan(&count); err != nil || count != 1 {
		t.Fatalf("restored row count=%d err=%v", count, err)
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenExistingDoesNotInitializeAnEmptyDatabase(t *testing.T) {
	directory := t.TempDir()
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "empty.db")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenExisting(context.Background(), Config{Path: path, MaxConnections: 1, BusyTimeout: time.Second}); err == nil {
		t.Fatal("OpenExisting initialized a database without schema history")
	}
}
