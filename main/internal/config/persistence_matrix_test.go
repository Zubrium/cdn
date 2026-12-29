package appconfig

import (
	"os"
	"testing"
	"time"
)

// Verify the product configuration boundary independently of Core's real-backend
// runtime matrix. No database or object store is opened by this test.
func TestPersistenceBackendConfigurationMatrix(t *testing.T) {
	for _, database := range []string{"postgres", "sqlite", "mariadb"} {
		for _, objects := range []string{"s3", "fs"} {
			t.Run(database+"/"+objects, func(t *testing.T) {
				file, err := os.Open("../../config.example.yaml")
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := Load(file)
				_ = file.Close()
				if err != nil {
					t.Fatal(err)
				}
				cfg.Core.DatabaseType, cfg.Core.ObjectStoreType = database, objects
				env := map[string]string{
					"ZUBRIUM_DATABASE_URL":           "postgres://runtime:runtime@127.0.0.1:5432/zubrium_qa?sslmode=disable",
					"ZUBRIUM_MIGRATION_DATABASE_URL": "postgres://migration:migration@127.0.0.1:5432/zubrium_qa?sslmode=disable",
					"ZUBRIUM_S3_ACCESS_KEY":          "test-access", "ZUBRIUM_S3_SECRET_KEY": "test-secret",
					"ZUBRIUM_ROUTER_SERVICE_CREDENTIAL": "test-router", "ZUBRIUM_FORMS_FILE_SERVICE_CREDENTIAL": "test-forms",
					"ZUBRIUM_CONTENT_SERVICE_CREDENTIAL": "test-content", "ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL": "test-website",
				}
				switch database {
				case "sqlite":
					cfg.Core.PrimaryMode = "local"
					cfg.Core.DatabaseURLEnv, cfg.Core.MigrationDatabaseURLEnv = "", ""
					cfg.Core.AtlasBinary, cfg.Core.MigrationLockTimeout = "", ""
					cfg.Core.ConnectTimeout, cfg.Core.MaxLifetime, cfg.Core.MaxIdleTime, cfg.Core.HealthInterval = "", "", "", ""
					cfg.Core.SQLitePath, cfg.Core.SQLiteBusyTimeout = "/tmp/zubrium-qa-config/core.db", "2s"
				case "mariadb":
					cfg.Core.HealthInterval = ""
					env["ZUBRIUM_DATABASE_URL"] = "mariadb://runtime:runtime@127.0.0.1:3306/zubrium_qa"
					env["ZUBRIUM_MIGRATION_DATABASE_URL"] = "mariadb://migration:migration@127.0.0.1:3306/zubrium_qa"
				}
				if objects == "fs" {
					cfg.Core.FSDirectory = "/tmp/zubrium-qa-config/objects"
					cfg.Core.S3Endpoint, cfg.Core.S3Region, cfg.Core.S3Bucket = "", "", ""
					cfg.Core.S3AccessKeyEnv, cfg.Core.S3SecretKeyEnv = "", ""
					cfg.Core.S3MultipartPartBytes, cfg.Core.S3MultipartAbortTimeout, cfg.Core.S3PrivacyPolicy = 0, "", ""
					cfg.Core.S3PathStyle, cfg.Core.S3AllowInsecureHTTP = false, false
				}
				resolved, err := cfg.Resolve(func(key string) string { return env[key] })
				if err != nil {
					t.Fatalf("resolve: %v", err)
				}
				if !resolved.NamespacePlacement.Valid() || resolved.NamespacePlacement.Strategy != "single" || resolved.NamespacePlacement.Partitions != 1 {
					t.Fatal("explicit single placement was not projected")
				}
				if resolved.Core.Database.Type != database || resolved.Core.ObjectStore.Type != objects {
					t.Fatal("backend selection changed during resolution")
				}
				if database == "sqlite" && (resolved.Core.Database.SQLitePath != cfg.Core.SQLitePath || resolved.Core.Database.SQLiteBusyTimeout != 2*time.Second || resolved.Core.Database.URL != "" || resolved.Core.MigrationDatabaseURL != "") {
					t.Fatal("invalid SQLite projection")
				}
				if database != "sqlite" && (resolved.Core.Database.URL != env["ZUBRIUM_DATABASE_URL"] || resolved.Core.MigrationDatabaseURL != env["ZUBRIUM_MIGRATION_DATABASE_URL"]) {
					t.Fatal("invalid server database projection")
				}
				if objects == "fs" && (resolved.Core.ObjectStore.Directory != cfg.Core.FSDirectory || resolved.Core.ObjectStore.S3.Endpoint != "") {
					t.Fatal("invalid filesystem projection")
				}
				if objects == "s3" && (resolved.Core.ObjectStore.S3.Bucket != cfg.Core.S3Bucket || resolved.Core.ObjectStore.Directory != "") {
					t.Fatal("invalid S3 projection")
				}
			})
		}
	}
}
