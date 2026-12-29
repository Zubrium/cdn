package appconfig

import (
	"strings"
	"testing"
	"time"
)

func TestLoadAndResolveSQLiteFilesystemStorageProfile(t *testing.T) {
	loaded, err := Load(strings.NewReader(`core:
  database_type: sqlite
  sqlite_path: /var/lib/website-engine/core/core.db
  sqlite_busy_timeout: 2s
  object_store_type: fs
  fs_directory: /var/lib/website-engine/objects
`))
	if err != nil {
		t.Fatalf("load SQLite+FS storage config: %v", err)
	}
	if loaded.Core.DatabaseType != "sqlite" || loaded.Core.ObjectStoreType != "fs" {
		t.Fatalf("loaded storage selection: database=%q objects=%q", loaded.Core.DatabaseType, loaded.Core.ObjectStoreType)
	}

	cfg := validRuntimeConfig()
	cfg.Core.DatabaseType = "sqlite"
	cfg.Core.PrimaryMode = "local"
	cfg.Core.SQLitePath = "/var/lib/website-engine/core/core.db"
	cfg.Core.SQLiteBusyTimeout = "2s"
	cfg.Core.DatabaseURLEnv = ""
	cfg.Core.MigrationDatabaseURLEnv = ""
	cfg.Core.MinConnections = 0
	cfg.Core.ConnectTimeout = ""
	cfg.Core.MaxLifetime = ""
	cfg.Core.MaxIdleTime = ""
	cfg.Core.HealthInterval = ""
	cfg.Core.MigrationLockTimeout = ""
	cfg.Core.AtlasBinary = ""
	cfg.Core.ObjectStoreType = "fs"
	cfg.Core.FSDirectory = "/var/lib/website-engine/objects"
	cfg.Core.S3MultipartPartBytes, cfg.Core.S3MultipartAbortTimeout, cfg.Core.S3PrivacyPolicy = 0, "", ""
	cfg.Core.S3Endpoint = ""
	cfg.Core.S3Region = ""
	cfg.Core.S3Bucket = ""
	cfg.Core.S3AccessKeyEnv = ""
	cfg.Core.S3SecretKeyEnv = ""
	cfg.Core.S3PathStyle = false
	cfg.Core.S3AllowInsecureHTTP = false
	cfg.Core.S3InsecureAllowedHosts = nil
	resolved, err := cfg.Resolve(func(string) string { return "" })
	if err != nil {
		t.Fatalf("resolve SQLite+FS storage config: %v", err)
	}
	if resolved.Core.Database.Type != "sqlite" || resolved.Core.Database.SQLitePath != cfg.Core.SQLitePath ||
		resolved.Core.Database.SQLiteBusyTimeout != 2*time.Second || resolved.Core.Database.URL != "" ||
		resolved.Core.MigrationDatabaseURL != "" || resolved.Core.AtlasBinary != "" || resolved.Core.ObjectStore.Type != "fs" {
		t.Fatalf("resolved storage selection: database=%+v object_store=%+v", resolved.Core.Database, resolved.Core.ObjectStore)
	}
}

func TestLoadAndResolveAllIndependentStorageCombinations(t *testing.T) {
	values := map[string]string{
		"DB":           "postgres://runtime:local-secret@127.0.0.1:5432/zubrium_core_qa_matrix",
		"MIGRATION_DB": "postgres://migrator:local-secret@127.0.0.1:5432/zubrium_core_qa_matrix",
		"ACCESS":       "access", "SECRET": "secret",
	}
	getenv := func(key string) string { return values[key] }
	profiles := []struct {
		name            string
		configure       func(*Config)
		wantDatabase    string
		wantObjectStore string
	}{
		{name: "postgres+s3", configure: func(*Config) {}, wantDatabase: "postgres", wantObjectStore: "s3"},
		{name: "postgres+fs", configure: func(cfg *Config) {
			cfg.Core.ObjectStoreType = "fs"
			cfg.Core.FSDirectory = "/var/lib/website-engine/objects"
			cfg.Core.S3MultipartPartBytes, cfg.Core.S3MultipartAbortTimeout, cfg.Core.S3PrivacyPolicy = 0, "", ""
			cfg.Core.S3Endpoint, cfg.Core.S3Region, cfg.Core.S3Bucket = "", "", ""
			cfg.Core.S3AccessKeyEnv, cfg.Core.S3SecretKeyEnv = "", ""
			cfg.Core.S3AllowInsecureHTTP = false
		}, wantDatabase: "postgres", wantObjectStore: "fs"},
		{name: "sqlite+s3", configure: func(cfg *Config) {
			cfg.Core.DatabaseType = "sqlite"
			cfg.Core.PrimaryMode = "local"
			cfg.Core.SQLitePath = "/var/lib/website-engine/core/core.db"
			cfg.Core.SQLiteBusyTimeout = "2s"
			cfg.Core.DatabaseURLEnv, cfg.Core.MigrationDatabaseURLEnv = "", ""
			cfg.Core.MinConnections = 0
			cfg.Core.ConnectTimeout, cfg.Core.MaxLifetime, cfg.Core.MaxIdleTime, cfg.Core.HealthInterval = "", "", "", ""
			cfg.Core.MigrationLockTimeout, cfg.Core.AtlasBinary = "", ""
		}, wantDatabase: "sqlite", wantObjectStore: "s3"},
		{name: "sqlite+fs", configure: func(cfg *Config) {
			cfg.Core.DatabaseType = "sqlite"
			cfg.Core.PrimaryMode = "local"
			cfg.Core.SQLitePath = "/var/lib/website-engine/core/core.db"
			cfg.Core.SQLiteBusyTimeout = "2s"
			cfg.Core.DatabaseURLEnv, cfg.Core.MigrationDatabaseURLEnv = "", ""
			cfg.Core.MinConnections = 0
			cfg.Core.ConnectTimeout, cfg.Core.MaxLifetime, cfg.Core.MaxIdleTime, cfg.Core.HealthInterval = "", "", "", ""
			cfg.Core.MigrationLockTimeout, cfg.Core.AtlasBinary = "", ""
			cfg.Core.ObjectStoreType = "fs"
			cfg.Core.FSDirectory = "/var/lib/website-engine/objects"
			cfg.Core.S3MultipartPartBytes, cfg.Core.S3MultipartAbortTimeout, cfg.Core.S3PrivacyPolicy = 0, "", ""
			cfg.Core.S3Endpoint, cfg.Core.S3Region, cfg.Core.S3Bucket = "", "", ""
			cfg.Core.S3AccessKeyEnv, cfg.Core.S3SecretKeyEnv = "", ""
			cfg.Core.S3AllowInsecureHTTP = false
		}, wantDatabase: "sqlite", wantObjectStore: "fs"},
	}
	for _, profile := range profiles {
		t.Run(profile.name, func(t *testing.T) {
			cfg := validRuntimeConfig()
			profile.configure(&cfg)
			resolved, err := cfg.Resolve(getenv)
			if err != nil {
				t.Fatalf("resolve storage combination: %v", err)
			}
			if resolved.Core.Database.Type != profile.wantDatabase || resolved.Core.ObjectStore.Type != profile.wantObjectStore {
				t.Fatalf("resolved database=%q object_store=%q", resolved.Core.Database.Type, resolved.Core.ObjectStore.Type)
			}
		})
	}
}

func TestLoadRejectsContradictoryBackendFields(t *testing.T) {
	configs := []struct {
		name string
		yaml string
	}{
		{name: "SQLite with PostgreSQL URL", yaml: `core:
  database_type: sqlite
  sqlite_path: /var/lib/website-engine/core/core.db
  sqlite_busy_timeout: 2s
  database_url_env: DATABASE_URL
  max_connections: 8
  object_store_type: fs
  fs_directory: /var/lib/website-engine/objects
`},
		{name: "FS with S3 endpoint", yaml: `core:
  database_type: sqlite
  sqlite_path: /var/lib/website-engine/core/core.db
  sqlite_busy_timeout: 2s
  max_connections: 8
  object_store_type: fs
  fs_directory: /var/lib/website-engine/objects
  s3_endpoint: https://objects.example.invalid
  s3_multipart_part_bytes: 8388608
  s3_multipart_abort_timeout: 15s
  s3_privacy_policy: policy-and-acl
`},
		{name: "S3 with filesystem directory", yaml: `core:
  database_type: postgres
  database_url_env: DATABASE_URL
  migration_database_url_env: MIGRATION_DATABASE_URL
  object_store_type: s3
  s3_endpoint: https://objects.example.invalid
  s3_multipart_part_bytes: 8388608
  s3_multipart_abort_timeout: 15s
  s3_privacy_policy: policy-and-acl
  s3_region: us-east-1
  s3_bucket: website-engine
  s3_access_key_env: ACCESS
  s3_secret_key_env: SECRET
  fs_directory: /var/lib/website-engine/objects
`},
		{name: "implicit database type", yaml: `core:
  sqlite_path: /var/lib/website-engine/core/core.db
  sqlite_busy_timeout: 2s
  max_connections: 8
  object_store_type: fs
  fs_directory: /var/lib/website-engine/objects
`},
		{name: "implicit object-store type", yaml: `core:
  database_type: sqlite
  sqlite_path: /var/lib/website-engine/core/core.db
  sqlite_busy_timeout: 2s
  max_connections: 8
  fs_directory: /var/lib/website-engine/objects
`},
	}
	for _, test := range configs {
		t.Run(test.name, func(t *testing.T) {
			if _, err := Load(strings.NewReader(test.yaml)); err == nil {
				t.Fatal("contradictory or implicit backend selection was accepted")
			}
		})
	}
}

func TestResolveMariaDBRequiresExplicitSeparateCredentials(t *testing.T) {
	cfg := validRuntimeConfig()
	cfg.Core.DatabaseType = "mariadb"
	cfg.Core.HealthInterval = ""
	values := map[string]string{
		"DB":           "mariadb://runtime:secret@127.0.0.1:3306/zubrium_core_qa_test",
		"MIGRATION_DB": "mariadb://migration:secret@127.0.0.1:3306/zubrium_core_qa_test",
		"ACCESS":       "access", "SECRET": "secret",
	}
	getenv := func(k string) string { return values[k] }
	if _, err := cfg.Resolve(getenv); err != nil {
		t.Fatalf("valid MariaDB: %v", err)
	}
	cfg.Core.HealthInterval = "30s"
	if _, err := cfg.Resolve(getenv); err == nil {
		t.Fatal("accepted PostgreSQL health interval for MariaDB")
	}
	cfg.Core.HealthInterval = ""
	values["MIGRATION_DB"] = values["DB"]
	if _, err := cfg.Resolve(getenv); err == nil {
		t.Fatal("accepted identical runtime and migration credentials")
	}
}
