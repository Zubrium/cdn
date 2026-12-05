package appconfig

import (
	"os"
	"strings"
	"testing"
)

func TestLoadAcceptsExplicitMediaPixelStreamAndFrameLimits(t *testing.T) {
	input := `core:
  database_url_env: ZUBRIUM_DATABASE_URL
  migration_database_url_env: ZUBRIUM_MIGRATION_DATABASE_URL
  s3_endpoint: https://objects.example.invalid
  s3_region: us-east-1
  s3_bucket: website-engine
  s3_access_key_env: ZUBRIUM_S3_ACCESS_KEY
  s3_secret_key_env: ZUBRIUM_S3_SECRET_KEY
media:
  service_credential_env: ZUBRIUM_MEDIA_SERVICE_CREDENTIAL
  sandbox_image: ffmpeg@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  docker_binary: /usr/bin/docker
  staging_directory: /var/lib/website-engine/media
  processor_version: ffmpeg-test
  cpus: "1"
  memory_limit_bytes: 268435456
  pids_limit: 16
  max_input_bytes: 4194304
  max_output_bytes: 4194304
  max_pixels: 4096
  max_streams: 4
  max_frames: 300
  max_concurrency: 2
  timeout: 60s
`
	cfg, err := Load(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Load rejected configured Media resource bounds: %v", err)
	}
	if cfg.Media.MaxPixels != 4096 || cfg.Media.MaxStreams != 4 || cfg.Media.MaxFrames != 300 {
		t.Fatalf("Media bounds = pixels:%d streams:%d frames:%d, want 4096/4/300",
			cfg.Media.MaxPixels, cfg.Media.MaxStreams, cfg.Media.MaxFrames)
	}
}

func TestResolveRejectsMediaWithoutExplicitPixelStreamAndFrameBounds(t *testing.T) {
	file, err := os.Open("../../config.observability.yaml.example")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cfg, err := Load(file)
	if err != nil {
		t.Fatalf("load disposable observability example: %v", err)
	}
	cfg.Media = Media{
		ServiceCredentialEnv: "ZUBRIUM_MEDIA_SERVICE_CREDENTIAL",
		SandboxImage:         "ffmpeg@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		DockerBinary:         "/usr/bin/docker", StagingDirectory: "/var/lib/website-engine/media",
		ProcessorVersion: "ffmpeg-test", CPUs: "1", MemoryLimitBytes: 268435456, PIDsLimit: 16,
		MaxInputBytes: 4194304, MaxOutputBytes: 4194304, MaxConcurrency: 2, Timeout: "60s",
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
		"ZUBRIUM_MEDIA_SERVICE_CREDENTIAL":      "dummy-media",
		"ZUBRIUM_OBS_OTLP_HEADERS":              "X-OBS-STACK=observability",
	}
	if _, err := cfg.Resolve(func(name string) string { return env[name] }); err == nil || !strings.Contains(err.Error(), "media requires") {
		t.Fatalf("Resolve error = %v, want the Media explicit-limits validation error", err)
	}
	cfg.Media.MaxPixels, cfg.Media.MaxStreams, cfg.Media.MaxFrames = 4096, 4, 300
	resolved, err := cfg.Resolve(func(name string) string { return env[name] })
	if err != nil {
		t.Fatalf("Resolve rejected complete Media limits: %v", err)
	}
	if resolved.Media.MaxPixels != 4096 || resolved.Media.MaxStreams != 4 || resolved.Media.MaxFrames != 300 {
		t.Fatalf("resolved Media bounds = pixels:%d streams:%d frames:%d, want 4096/4/300",
			resolved.Media.MaxPixels, resolved.Media.MaxStreams, resolved.Media.MaxFrames)
	}
	cfg.Media.MaxFrames = int64(1<<63 - 1)
	if _, err := cfg.Resolve(func(name string) string { return env[name] }); err == nil || !strings.Contains(err.Error(), "media requires") {
		t.Fatalf("Resolve error for overflowing max_frames = %v, want Media limit validation", err)
	}
}
