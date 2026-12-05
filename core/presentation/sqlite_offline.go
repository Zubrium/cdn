package presentation

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/Zubrium/cdn/core/infrastructure/localstorage"
	"github.com/Zubrium/cdn/core/infrastructure/objectstore"
	coreSQLite "github.com/Zubrium/cdn/core/infrastructure/sqlite"
)

// BackupSQLiteDatabase creates an offline image through Core's public
// persistence capability. SQLite and the local object directory must not be
// in use by another Core process.
func BackupSQLiteDatabase(ctx context.Context, cfg DatabaseConfig, objects ObjectStoreConfig, destination string) error {
	return withSQLiteOfflineConfig(cfg, objects, func(sqliteConfig coreSQLite.Config) error {
		return coreSQLite.Backup(ctx, sqliteConfig, destination)
	})
}

// RestoreSQLiteDatabase installs a verified offline SQLite image without
// replacing an existing database or applying migrations.
func RestoreSQLiteDatabase(ctx context.Context, backup string, cfg DatabaseConfig, objects ObjectStoreConfig) error {
	return withSQLiteOfflineConfig(cfg, objects, func(sqliteConfig coreSQLite.Config) error {
		return coreSQLite.Restore(ctx, backup, sqliteConfig)
	})
}

func withSQLiteOfflineConfig(cfg DatabaseConfig, objects ObjectStoreConfig, operation func(coreSQLite.Config) error) error {
	if cfg.Type != DatabaseTypeSQLite || cfg.URL != "" || cfg.MinConnections != 0 || cfg.MaxConnections < 1 ||
		cfg.ConnectTimeout != 0 || cfg.MaxLifetime != 0 || cfg.MaxIdleTime != 0 || cfg.HealthInterval != 0 ||
		cfg.SQLitePath == "" || cfg.SQLiteBusyTimeout < time.Millisecond {
		return errors.New("offline database operation requires an explicit SQLite configuration without PostgreSQL settings")
	}
	switch objects.Type {
	case string(objectstore.TypeS3):
		if objects.Directory != "" {
			return errors.New("S3 offline database operation must not configure a filesystem directory")
		}
	case string(objectstore.TypeFS):
		if objects.S3.Endpoint != "" || objects.S3.Region != "" || objects.S3.Bucket != "" || objects.S3.AccessKey != "" || objects.S3.SecretKey != "" ||
			objects.S3.PathStyle || objects.S3.AllowInsecureHTTP || len(objects.S3.InsecureAllowedHosts) != 0 {
			return errors.New("filesystem offline database operation must not configure S3")
		}
		store, err := objectstore.NewFS(objects.Directory)
		if err != nil {
			return err
		}
		defer store.Close()
		lock, err := localstorage.Acquire(filepath.Join(objects.Directory, ".website-engine.lock"))
		if err != nil {
			return err
		}
		defer lock.Close()
	default:
		return errors.New("offline database operation requires an explicit S3 or filesystem object store")
	}
	return operation(coreSQLite.Config{Path: cfg.SQLitePath, MaxConnections: int(cfg.MaxConnections), BusyTimeout: cfg.SQLiteBusyTimeout})
}
