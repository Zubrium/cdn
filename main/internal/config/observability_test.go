package appconfig

import (
	"os"
	"strings"
	"testing"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestObservabilityExampleResolves(t *testing.T) {
	file, err := os.Open("../../config.observability.yaml.example")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cfg, err := Load(file)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Observability.Mode != "otel" || cfg.Observability.OTLP.Endpoint == "" {
		t.Fatalf("observability section was not loaded: %#v", cfg.Observability)
	}
	env := map[string]string{
		"ZUBRIUM_DATABASE_URL":                  "postgres://obs_admin:pwd@obs-postgres:5432/zubrium_obs?sslmode=disable",
		"ZUBRIUM_MIGRATION_DATABASE_URL":        "postgres://obs_migrator:pwd@obs-postgres:5432/zubrium_obs?sslmode=disable",
		"ZUBRIUM_BOOTSTRAP_SECRET":              "dummy-bootstrap",
		"ZUBRIUM_S3_ACCESS_KEY":                 "dummy-access",
		"ZUBRIUM_S3_SECRET_KEY":                 "dummy-secret",
		"ZUBRIUM_ROUTER_SERVICE_CREDENTIAL":     "dummy-router",
		"ZUBRIUM_FORMS_FILE_SERVICE_CREDENTIAL": "dummy-forms",
		"ZUBRIUM_CONTENT_SERVICE_CREDENTIAL":    "dummy-content",
		"ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL":    "dummy-website",
		"ZUBRIUM_OBS_OTLP_HEADERS":              "X-OBS-STACK=observability",
	}
	resolved, err := cfg.Resolve(func(name string) string { return env[name] })
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Observability.Mode != "otel" || resolved.Observability.Endpoint != "http://otel-collector:4318" {
		t.Fatalf("unexpected resolved observability config: %#v", resolved.Observability)
	}
	if len(resolved.Observability.Headers) != 1 || resolved.Observability.Headers["X-OBS-STACK"] != "observability" {
		t.Fatalf("OTLP headers were not resolved from the environment: %#v", resolved.Observability.Headers)
	}
	if resolved.WebsiteAPI.ServiceCredential != "dummy-website" {
		t.Fatal("Website service credential was not resolved")
	}
}

func TestWebsiteEngineRequiresDedicatedServiceCredential(t *testing.T) {
	file, err := os.Open("../../config.observability.yaml.example")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cfg, err := Load(file)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	websiteCredentialEnv := cfg.WebsiteAPI.ServiceCredentialEnv
	if websiteCredentialEnv == "" {
		t.Fatal("observability example must explicitly configure a Website service credential")
	}
	cfg.WebsiteAPI.ServiceCredentialEnv = ""
	env := map[string]string{
		"ZUBRIUM_DATABASE_URL":                  "postgres://obs_admin:pwd@obs-postgres:5432/zubrium_obs?sslmode=disable",
		"ZUBRIUM_MIGRATION_DATABASE_URL":        "postgres://obs_migrator:pwd@obs-postgres:5432/zubrium_obs?sslmode=disable",
		"ZUBRIUM_BOOTSTRAP_SECRET":              "dummy-bootstrap",
		"ZUBRIUM_S3_ACCESS_KEY":                 "dummy-access",
		"ZUBRIUM_S3_SECRET_KEY":                 "dummy-secret",
		"ZUBRIUM_ROUTER_SERVICE_CREDENTIAL":     "dummy-router",
		"ZUBRIUM_FORMS_FILE_SERVICE_CREDENTIAL": "dummy-forms",
		"ZUBRIUM_CONTENT_SERVICE_CREDENTIAL":    "dummy-content",
		"ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL":    "dummy-website",
		"ZUBRIUM_OBS_OTLP_HEADERS":              "X-OBS-STACK=observability",
	}
	getenv := func(name string) string { return env[name] }
	resolved, err := cfg.Resolve(getenv)
	if err != nil {
		t.Fatalf("Resolve without Website service credential setting: %v", err)
	}
	plan := platform.BuildPlan{Components: []string{"engine.website"}}
	resolved.RouterAPI.LocalePreferenceEnabled = false
	if err := resolved.ValidateBuildPlan(plan); err == nil || !strings.Contains(err.Error(), "Website Engine requires an explicit service credential") {
		t.Fatalf("ValidateBuildPlan without Website service credential = %v, want explicit Website credential error", err)
	}
	cfg.WebsiteAPI.ServiceCredentialEnv = websiteCredentialEnv
	resolved, err = cfg.Resolve(getenv)
	if err != nil {
		t.Fatalf("Resolve with Website service credential: %v", err)
	}
	resolved.RouterAPI.LocalePreferenceEnabled = false
	if err := resolved.ValidateBuildPlan(plan); err != nil {
		t.Fatalf("ValidateBuildPlan with Website service credential: %v", err)
	}
}

func TestInsecureS3HostRequiresExactAllowlist(t *testing.T) {
	base := `core:
  database_type: postgres
  object_store_type: s3
  database_url_env: ZUBRIUM_DATABASE_URL
  migration_database_url_env: ZUBRIUM_MIGRATION_DATABASE_URL
  s3_endpoint: http://obs-minio:9000
  s3_multipart_part_bytes: 8388608
  s3_multipart_abort_timeout: 15s
  s3_privacy_policy: policy-and-acl
  s3_region: us-east-1
  s3_bucket: zubrium-private
  s3_access_key_env: ZUBRIUM_S3_ACCESS_KEY
  s3_secret_key_env: ZUBRIUM_S3_SECRET_KEY
  s3_allow_insecure_http: true
`
	if _, err := Load(strings.NewReader(base)); err == nil {
		t.Fatal("non-loopback insecure S3 endpoint was accepted without an allowlist")
	}
	withAllowlist := base + "  s3_insecure_allowed_hosts:\n    - obs-minio\n"
	if _, err := Load(strings.NewReader(withAllowlist)); err != nil {
		t.Fatalf("explicitly allowed host was rejected: %v", err)
	}
}
