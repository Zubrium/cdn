package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/Zubrium/cdn/core/infrastructure/localstorage"
	"github.com/google/uuid"
)

// Backup creates a consistent standalone SQLite backup while holding the same
// exclusive local-storage lock as a running Core instance. The destination
// must not exist and must be inside an existing private directory.
func Backup(ctx context.Context, source Config, destination string) error {
	if ctx == nil {
		return errors.New("SQLite backup requires a context")
	}
	sourcePath, err := canonicalDatabasePath(source.Path)
	if err != nil {
		return err
	}
	destinationPath, err := canonicalNewDatabasePath(destination)
	if err != nil {
		return err
	}
	if sourcePath == destinationPath {
		return errors.New("SQLite backup source and destination must differ")
	}
	if _, err := os.Lstat(destinationPath); err == nil {
		return errors.New("SQLite backup destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	database, err := OpenExisting(ctx, source)
	if err != nil {
		return fmt.Errorf("open offline SQLite backup source: %w", err)
	}
	backupErr := vacuumPublish(ctx, database.SQL, destinationPath)
	return errors.Join(backupErr, database.Close())
}

// Restore installs a verified offline SQLite backup at destination.Path. It
// never overwrites an existing database or runs schema migrations.
func Restore(ctx context.Context, backupPath string, destination Config) error {
	if ctx == nil {
		return errors.New("SQLite restore requires a context")
	}
	sourcePath, err := canonicalDatabasePath(backupPath)
	if err != nil {
		return err
	}
	destinationPath, err := canonicalNewDatabasePath(destination.Path)
	if err != nil {
		return err
	}
	if sourcePath == destinationPath {
		return errors.New("SQLite restore source and destination must differ")
	}
	if destination.MaxConnections < 1 || destination.BusyTimeout < time.Millisecond {
		return errors.New("SQLite restore requires explicit connection and busy-timeout limits")
	}
	if _, err := os.Lstat(destinationPath); err == nil {
		return errors.New("SQLite restore destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	backupInfo, err := os.Lstat(sourcePath)
	if err != nil || !backupInfo.Mode().IsRegular() || backupInfo.Mode().Perm()&0077 != 0 {
		return errors.New("SQLite restore source must be a private regular backup file")
	}
	destinationLock, err := localstorage.Acquire(destinationPath + ".website-engine.lock")
	if err != nil {
		return fmt.Errorf("lock SQLite restore destination: %w", err)
	}
	defer destinationLock.Close()
	sourceLock, err := localstorage.Acquire(sourcePath + ".website-engine.lock")
	if err != nil {
		return fmt.Errorf("lock SQLite restore source: %w", err)
	}
	defer sourceLock.Close()
	if err := validateSQLiteImage(ctx, sourcePath); err != nil {
		return fmt.Errorf("validate SQLite restore source: %w", err)
	}
	readOnly, err := openReadOnly(ctx, sourcePath)
	if err != nil {
		return err
	}
	defer readOnly.Close()
	return vacuumPublish(ctx, readOnly, destinationPath)
}

func vacuumPublish(ctx context.Context, source *sql.DB, destination string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tempName, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	tempPath := filepath.Join(filepath.Dir(destination), ".website-engine-offline-"+tempName.String()+".db")
	defer func() { _ = os.Remove(tempPath) }()
	if _, err := source.ExecContext(ctx, `VACUUM INTO ?`, tempPath); err != nil {
		return fmt.Errorf("write SQLite offline image: %w", err)
	}
	if err := os.Chmod(tempPath, 0600); err != nil {
		return fmt.Errorf("secure SQLite offline image: %w", err)
	}
	file, err := os.OpenFile(tempPath, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	syncErr := file.Sync()
	closeErr := file.Close()
	if syncErr != nil || closeErr != nil {
		return errors.Join(syncErr, closeErr)
	}
	if err := validateSQLiteImage(ctx, tempPath); err != nil {
		return fmt.Errorf("verify SQLite offline image: %w", err)
	}
	if err := os.Link(tempPath, destination); err != nil {
		return fmt.Errorf("publish SQLite offline image without replacement: %w", err)
	}
	if err := os.Remove(tempPath); err != nil {
		return fmt.Errorf("remove SQLite offline temporary link: %w", err)
	}
	if err := syncDirectory(filepath.Dir(destination)); err != nil {
		return fmt.Errorf("sync SQLite offline destination directory: %w", err)
	}
	return nil
}

func validateSQLiteImage(ctx context.Context, path string) error {
	database, err := openReadOnly(ctx, path)
	if err != nil {
		return err
	}
	defer database.Close()
	var integrity string
	if err := database.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("SQLite integrity_check failed")
	}
	foreignKeys, err := database.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	if foreignKeys.Next() {
		_ = foreignKeys.Close()
		return errors.New("SQLite foreign_key_check found violations")
	}
	if err := foreignKeys.Err(); err != nil {
		_ = foreignKeys.Close()
		return err
	}
	if err := foreignKeys.Close(); err != nil {
		return err
	}
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	var checksum, fingerprint string
	if err := tx.QueryRowContext(ctx, `SELECT version,checksum,schema_fingerprint FROM core_schema_migrations ORDER BY version DESC LIMIT 1`).Scan(&version, &checksum, &fingerprint); err != nil {
		return errors.New("SQLite backup has no supported migration record")
	}
	if version != schemaVersion || checksum != schemaChecksum {
		return errors.New("SQLite backup schema version or checksum is unsupported")
	}
	actualFingerprint, err := physicalSchemaFingerprint(ctx, tx)
	if err != nil {
		return err
	}
	if actualFingerprint != fingerprint {
		return errors.New("SQLite backup physical schema differs from its migration record")
	}
	if err := verifyTables(ctx, tx); err != nil {
		return err
	}
	var sequenceValue, highestRevision int64
	if err := tx.QueryRowContext(ctx, `SELECT sequence.value,COALESCE(max(records.revision),0)
		FROM engine_data_revision_seq sequence LEFT JOIN engine_data_records records ON true
		WHERE sequence.singleton=1 GROUP BY sequence.value`).Scan(&sequenceValue, &highestRevision); err != nil || sequenceValue < highestRevision {
		return errors.New("SQLite backup revision sequence is missing or behind stored records")
	}
	return tx.Commit()
}

func openReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	query := url.Values{}
	query.Set("mode", "ro")
	query.Add("_pragma", "foreign_keys(1)")
	u.RawQuery = query.Encode()
	database, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	database.SetMaxOpenConns(1)
	if err := database.PingContext(ctx); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("open read-only SQLite image: %w", err)
	}
	return database, nil
}

func canonicalDatabasePath(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || path == string(filepath.Separator) {
		return "", errors.New("SQLite path must be a clean absolute non-root path")
	}
	parent := filepath.Dir(path)
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("SQLite path parent must be an existing private non-symlink directory")
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	canonical := filepath.Join(resolved, filepath.Base(path))
	info, err = os.Lstat(canonical)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("SQLite path must be an existing private regular file")
	}
	return canonical, nil
}

func canonicalNewDatabasePath(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || path == string(filepath.Separator) {
		return "", errors.New("SQLite destination must be a clean absolute non-root path")
	}
	parent := filepath.Dir(path)
	info, err := os.Lstat(parent)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 || info.Mode().Perm()&0700 != 0700 {
		return "", errors.New("SQLite destination parent must be an existing private usable non-symlink directory")
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(path)), nil
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
