package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestOpenMigratesPrivateDatabaseAndAllowsSingleProcess(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "core.db")
	cfg := Config{Path: path, MaxConnections: 4, BusyTimeout: 250 * time.Millisecond}
	first, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), cfg); err == nil {
		t.Fatal("second process acquired the same local database")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("reopen after close: %v", err)
	}
	defer second.Close()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("database mode = %o, want 600", info.Mode().Perm())
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() != 0 {
		t.Fatalf("WAL contains %d bytes after offline checkpoint", info.Size())
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var tables int
	if err := second.SQL.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if want := len(expectedTables) + 1; tables != want {
		t.Fatalf("migrated table count = %d, want %d", tables, want)
	}
}

func TestOpenRejectsUnmanagedDatabaseAndInvalidConfiguration(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "unmanaged.db")
	seed, err := Open(context.Background(), Config{Path: path, MaxConnections: 1, BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.SQL.Exec(`CREATE TABLE operator_data(value TEXT)`); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), Config{Path: path, MaxConnections: 1, BusyTimeout: time.Second}); err == nil {
		t.Fatal("database with unmanaged tables was accepted")
	}
	if _, err := Open(context.Background(), Config{Path: "relative.db", MaxConnections: 1, BusyTimeout: time.Second}); err == nil {
		t.Fatal("relative path was accepted")
	}
	if _, err := Open(context.Background(), Config{Path: filepath.Join(dir, "no-limit"), MaxConnections: 0, BusyTimeout: time.Second}); err == nil {
		t.Fatal("unspecified connection limit was accepted")
	}
	if _, err := Open(context.Background(), Config{Path: filepath.Join(dir, "no-timeout"), MaxConnections: 1}); err == nil {
		t.Fatal("unspecified SQLite busy timeout was accepted")
	}
}

func TestSQLiteWriteTransactionsSerializeConcurrentCallers(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(dir, "concurrent.db"), MaxConnections: 8, BusyTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TABLE write_counter(value INTEGER NOT NULL); INSERT INTO write_counter(value) VALUES(0)`); err != nil {
		t.Fatal(err)
	}
	const workers, operations = 8, 20
	var wg sync.WaitGroup
	errCh := make(chan error, workers*operations)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < operations; i++ {
				tx, err := db.SQL.BeginTx(context.Background(), nil)
				if err != nil {
					errCh <- err
					return
				}
				if _, err := tx.Exec(`UPDATE write_counter SET value=value+1`); err != nil {
					_ = tx.Rollback()
					errCh <- err
					return
				}
				if err := tx.Commit(); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	var got int
	if err := db.SQL.QueryRow(`SELECT value FROM write_counter`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := workers * operations; got != want {
		t.Fatalf("counter=%d, want %d", got, want)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRejectsPhysicalSchemaDrift(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "drift.db")
	db, err := Open(context.Background(), Config{Path: path, MaxConnections: 1, BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE INDEX unexpected_index ON access_users(name)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), Config{Path: path, MaxConnections: 1, BusyTimeout: time.Second}); err == nil {
		t.Fatal("database with schema drift was accepted")
	}
}

func TestOpenRejectsUnsupportedMigrationVersionAndChecksum(t *testing.T) {
	for _, test := range []struct {
		name  string
		query string
	}{
		{name: "future version", query: `UPDATE core_schema_migrations SET version=version+1`},
		{name: "changed checksum", query: `UPDATE core_schema_migrations SET checksum='unsupported'`},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "history.db")
			database, err := Open(context.Background(), Config{Path: path, MaxConnections: 1, BusyTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := database.SQL.Exec(test.query); err != nil {
				_ = database.Close()
				t.Fatal(err)
			}
			if err := database.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(context.Background(), Config{Path: path, MaxConnections: 1, BusyTimeout: time.Second}); err == nil {
				t.Fatal("unsupported migration history was accepted")
			}
		})
	}
}

func TestOpenRejectsSymlinkDatabasePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target.db")
	db, err := Open(context.Background(), Config{Path: target, MaxConnections: 1, BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), Config{Path: link, MaxConnections: 1, BusyTimeout: time.Second}); err == nil {
		t.Fatal("symlink database path was accepted")
	}
}
