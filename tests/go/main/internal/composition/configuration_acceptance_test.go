//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	"github.com/Zubrium/cdn/pkg/contracts/dockerexecutor"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/Zubrium/cdn/pkg/observability"
	archive "github.com/Zubrium/cdn/workers/archive"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

func configurationTestCertificates(t *testing.T, dir string) (string, string, string, string, string) {
	t.Helper()
	key := func() *ecdsa.PrivateKey {
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		return k
	}
	now := time.Now()
	caKey := key()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, e := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if e != nil {
		t.Fatal(e)
	}
	write := func(name, typ string, der []byte) string {
		p := filepath.Join(dir, name)
		if e := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0600); e != nil {
			t.Fatal(e)
		}
		return p
	}
	leaf := func(n int64, usage x509.ExtKeyUsage, name string) (string, string) {
		k := key()
		c := &x509.Certificate{SerialNumber: big.NewInt(n), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
		der, e := x509.CreateCertificate(rand.Reader, c, ca, &k.PublicKey, caKey)
		if e != nil {
			t.Fatal(e)
		}
		pk, e := x509.MarshalPKCS8PrivateKey(k)
		if e != nil {
			t.Fatal(e)
		}
		return write(name+".pem", "CERTIFICATE", der), write(name+".key", "PRIVATE KEY", pk)
	}
	caFile := write("ca.pem", "CERTIFICATE", caDER)
	server, serverKey := leaf(2, x509.ExtKeyUsageServerAuth, "server")
	client, clientKey := leaf(3, x509.ExtKeyUsageClientAuth, "client")
	return caFile, server, serverKey, client, clientKey
}

// This test uses only its temporary SQLite database, filesystem and loopback
// listeners. Crico must be supplied explicitly to exercise the real client.
func TestConfigurationCDNHeadless(t *testing.T) {
	binary := os.Getenv("TEST_CRICO_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("TEST_CRICO_BINARY must be an absolute path")
	}
	crashPhase := os.Getenv("TEST_CONFIGURATION_CRASH_PHASE")
	root := ""
	var err error
	if crashPhase != "" {
		root = os.Getenv("TEST_CONFIGURATION_CRASH_ROOT")
		owner, readErr := os.ReadFile(filepath.Join(root, ".qa-crash-owner"))
		if (crashPhase != "write" && crashPhase != "read" && crashPhase != "write-before" && crashPhase != "read-before") || !filepath.IsAbs(root) ||
			!strings.HasPrefix(filepath.Base(root), "headless-crash-") || readErr != nil ||
			string(owner) != os.Getenv("TEST_CONFIGURATION_CRASH_OWNER") || len(owner) < 16 {
			t.Fatal("invalid disposable crash fixture")
		}
	} else {
		root, err = filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	objects := filepath.Join(root, "objects")
	if e := os.Mkdir(objects, 0700); e != nil && !(strings.HasPrefix(crashPhase, "read") && os.IsExist(e)) {
		t.Fatal(e)
	}
	ca, server, serverKey, client, clientKey := configurationTestCertificates(t, root)
	f, e := os.Open("../../config.example.yaml")
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := appconfig.Load(f)
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	cfg.Core.DatabaseType = "sqlite"
	cfg.Core.PrimaryMode = core.LocalPrimary
	cfg.Core.DatabaseURLEnv = ""
	cfg.Core.MigrationDatabaseURLEnv = ""
	cfg.Core.SQLitePath = filepath.Join(root, "core.db")
	cfg.Core.SQLiteBusyTimeout = "5s"
	cfg.Core.AtlasBinary = ""
	cfg.Core.MigrationLockTimeout = ""
	cfg.Core.MinConnections = 0
	cfg.Core.MaxConnections = 40
	cfg.Core.ConnectTimeout = ""
	cfg.Core.MaxLifetime = ""
	cfg.Core.MaxIdleTime = ""
	cfg.Core.HealthInterval = ""
	cfg.Core.ObjectStoreType = "fs"
	cfg.Core.FSDirectory = objects
	cfg.Core.S3Endpoint = ""
	cfg.Core.S3Region = ""
	cfg.Core.S3Bucket = ""
	cfg.Core.S3AccessKeyEnv = ""
	cfg.Core.S3SecretKeyEnv = ""
	cfg.Core.S3PathStyle = false
	cfg.Core.S3AllowInsecureHTTP = false
	cfg.Core.S3MultipartPartBytes = 0
	cfg.Core.S3MultipartAbortTimeout = ""
	cfg.Core.S3PrivacyPolicy = ""
	cfg.Core.BootstrapSecretEnv = "QA_BOOTSTRAP"
	const token = "test-only-bootstrap-credential-01234567890123456789"
	// PostgreSQL shard layouts use only the run-owned Compose service.
	if os.Getenv("TEST_CONFIGURATION_TOPOLOGY") == "postgres" {
		run := os.Getenv("TEST_CONFIGURATION_RUN_ID")
		if !regexp.MustCompile(`^r255-compose-[0-9]+-[0-9]+$`).MatchString(run) || os.Getenv("TEST_CONFIGURATION_SANDBOX") != "1" {
			t.Fatal("invalid disposable PostgreSQL shard run")
		}
		for _, name := range []string{"QA_DB_URL", "QA_MIGRATION_URL"} {
			u, err := url.Parse(os.Getenv(name))
			role := "obs_runtime"
			if name == "QA_MIGRATION_URL" {
				role = "obs_migrator"
			}
			if err != nil || u.Scheme != "postgres" || u.Host != "obs-postgres:5432" || u.Path != "/zubrium_qa_"+strings.ReplaceAll(run, "-", "_")+"_s0" || u.User == nil || u.User.Username() != role {
				t.Fatal("PostgreSQL must be the run-owned Compose service")
			}
		}
		cfg.Core.DatabaseType, cfg.Core.PrimaryMode = "postgres", core.StablePrimary
		cfg.Core.DatabaseURLEnv, cfg.Core.MigrationDatabaseURLEnv = "QA_DB_URL", "QA_MIGRATION_URL"
		cfg.Core.SQLitePath, cfg.Core.SQLiteBusyTimeout = "", ""
		cfg.Core.AtlasBinary = os.Getenv("TEST_CONFIGURATION_ATLAS")
		if cfg.Core.AtlasBinary != "/usr/local/bin/atlas" {
			t.Fatal("unexpected Atlas path")
		}
		cfg.Core.MigrationLockTimeout = "30s"
		cfg.Core.MinConnections, cfg.Core.ConnectTimeout = 1, "5s"
		cfg.Core.MaxLifetime, cfg.Core.MaxIdleTime, cfg.Core.HealthInterval = "1h", "1m", "1s"
	}
	if os.Getenv("TEST_CONFIGURATION_FAILOVER_RUN_ID") != "" {
		cfg.Core.DatabaseType, cfg.Core.PrimaryMode = "postgres", core.StablePrimary
		cfg.Core.DatabaseURLEnv, cfg.Core.MigrationDatabaseURLEnv = "QA_DB_URL", "QA_MIGRATION_URL"
		cfg.Core.SQLitePath, cfg.Core.SQLiteBusyTimeout = "", ""
		cfg.Core.AtlasBinary = os.Getenv("TEST_CONFIGURATION_ATLAS")
		if !filepath.IsAbs(cfg.Core.AtlasBinary) {
			t.Fatal("absolute Atlas path required")
		}
		cfg.Core.MigrationLockTimeout = "30s"
		cfg.Core.MinConnections, cfg.Core.ConnectTimeout = 1, "5s"
		cfg.Core.MaxLifetime, cfg.Core.MaxIdleTime, cfg.Core.HealthInterval = "1h", "1m", "1s"
	}
	// The optional matrix is provisioned exclusively by the disposable QA runner.
	if storage := os.Getenv("TEST_CONFIGURATION_STORAGE"); storage != "" {
		parts := strings.Split(storage, "-")
		if len(parts) != 2 || (parts[0] != "sqlite" && parts[0] != "postgres" && parts[0] != "mariadb") ||
			(parts[1] != "fs" && parts[1] != "s3") {
			t.Fatal("invalid disposable storage matrix selection")
		}
		run := os.Getenv("TEST_CONFIGURATION_RUN_ID")
		if run == "" || strings.Trim(run, "0123456789-") != "" {
			t.Fatal("invalid disposable storage run ID")
		}
		if parts[0] != "sqlite" {
			for _, name := range []string{"QA_DB_URL", "QA_MIGRATION_URL"} {
				u, err := url.Parse(os.Getenv(name))
				port := "15432"
				if parts[0] == "mariadb" {
					port = "13306"
				}
				if err != nil || u.Hostname() != "127.0.0.1" || u.Port() != port ||
					u.Path != "/zubrium_qa_"+strings.Replace(run, "-", "_", 1)+"_"+parts[0]+"_"+parts[1] {
					t.Fatal("database must be owned by this disposable run")
				}
			}
			cfg.Core.DatabaseType = parts[0]
			cfg.Core.PrimaryMode = core.StablePrimary
			cfg.Core.DatabaseURLEnv = "QA_DB_URL"
			cfg.Core.MigrationDatabaseURLEnv = "QA_MIGRATION_URL"
			cfg.Core.SQLitePath, cfg.Core.SQLiteBusyTimeout = "", ""
			cfg.Core.AtlasBinary = os.Getenv("TEST_CONFIGURATION_ATLAS")
			if !filepath.IsAbs(cfg.Core.AtlasBinary) {
				t.Fatal("absolute Atlas path required")
			}
			cfg.Core.MigrationLockTimeout = "30s"
			cfg.Core.ConnectTimeout, cfg.Core.MaxLifetime, cfg.Core.MaxIdleTime = "5s", "1h", "1m"
			if parts[0] == "postgres" {
				cfg.Core.MinConnections, cfg.Core.HealthInterval = 1, "1s"
			}
		}
		if parts[1] == "s3" {
			bucket := "zubrium-core-qa-" + run
			if os.Getenv("TEST_CONFIGURATION_BUCKET") != bucket {
				t.Fatal("unexpected disposable bucket")
			}
			cfg.Core.ObjectStoreType, cfg.Core.FSDirectory = "s3", ""
			cfg.Core.S3Endpoint, cfg.Core.S3Region, cfg.Core.S3Bucket = "http://127.0.0.1:19000", "us-east-1", bucket
			cfg.Core.S3AccessKeyEnv, cfg.Core.S3SecretKeyEnv = "QA_S3_KEY", "QA_S3_SECRET"
			cfg.Core.S3PathStyle, cfg.Core.S3AllowInsecureHTTP = true, true
			cfg.Core.S3InsecureAllowedHosts = []string{"127.0.0.1"}
			cfg.Core.S3MultipartPartBytes, cfg.Core.S3MultipartAbortTimeout = 8<<20, "15s"
			cfg.Core.S3PrivacyPolicy = "policy-and-acl"
		}
	}
	env := func(name string) string {
		if name == "QA_BOOTSTRAP" || strings.HasSuffix(name, "_SERVICE_CREDENTIAL") {
			return token
		}
		switch name {
		case "QA_DB_URL", "QA_MIGRATION_URL", "QA_S3_KEY", "QA_S3_SECRET":
			return os.Getenv(name)
		}
		return ""
	}
	// Exercise form traffic independently of a deliberately small upload limit.
	profile := os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE")
	if profile == "diagnostic" || profile == "calibration" || profile == "peak" || profile == "endurance" {
		budget, err := strconv.Atoi(os.Getenv("TEST_CONFIGURATION_UPLOAD_CONCURRENCY"))
		if err != nil || budget < 1 || budget > 1024 {
			t.Fatal("explicit upload concurrency in 1..1024 required")
		}
		cfg.RouterAPI.UploadMaxConcurrent = budget
		t.Logf("HEADLESS_UPLOAD_CONCURRENCY %d", budget)
	} else if profile == "" && os.Getenv("TEST_CONFIGURATION_FAILOVER_RUN_ID") == "" {
		cfg.RouterAPI.UploadMaxConcurrent = 1
	}
	cfg.RouterAPI.LocalePreference.Enabled = false
	cfg.RouterAPI.LocalePreference.Secure = nil
	cfg.RouterAPI.LocalePreference.MaxAge = ""
	resolved, e := cfg.Resolve(env)
	if e != nil {
		t.Fatalf("resolve disposable configuration: %v", e)
	}
	configureHeadlessShards(t, root, &resolved)
	configureHeadlessPrimaryPromotion(t, &resolved)
	reserve, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := reserve.Addr().String()
	reserve.Close()
	resolved.ConfigurationRPC = &appconfig.ConfigurationRPCSettings{SystemID: "qa", Address: address, CertificateFile: server, PrivateKeyFile: serverKey, ClientCAFile: ca, ServiceCredential: token, SigningKey: []byte(strings.Repeat("k", 32)), PlanTTL: 10 * time.Minute, ReceiptTTL: time.Hour, OperationPollInterval: time.Millisecond * 50, OperationWaitTimeout: 4 * time.Minute, LookupPageSize: 100, LookupMaxPages: 10, MaxResources: 100, MaxRequestBytes: 1 << 20, MaxHeaderBytes: 8192, ReadHeaderTimeout: time.Second * 5, ReadTimeout: time.Second * 30, WriteTimeout: 5 * time.Minute, IdleTimeout: time.Minute}
	sandbox := os.Getenv("TEST_CONFIGURATION_SANDBOX") == "1"
	pools := resolved.Scales.WorkerPools
	resolved.Scales.WorkerPools = appconfig.ResolvedWorkers{Archive: pools.Archive, Publication: pools.Publication}
	if sandbox {
		resolved.Scales.WorkerPools.Prerender = pools.Prerender
	}
	staging := filepath.Join(root, "staging")
	if e := os.Mkdir(staging, 0700); e != nil && !(strings.HasPrefix(crashPhase, "read") && os.IsExist(e)) {
		t.Fatal(e)
	}
	resolved.HTTP.ListenAddress = "127.0.0.1:0"
	publicReservation, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	resolved.RouterAPI.PublicListenAddress = publicReservation.Addr().String()
	publicReservation.Close()
	plan := core.BuildPlan{Components: []string{"core", "engine.loader", "engine.website", "engine.content", "engine.forms", "engine.router", "engine.publication", "composition.retirement", "worker.archive", "composition.health", "public.router", "public.form-session", "public.form-submit"}}
	if os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE") != "" {
		plan.Components = append(plan.Components, "public.form-upload")
	}

	if sandbox {
		image := os.Getenv("WEBSITE_QA_PRERENDER_IMAGE")
		staging := "/var/lib/zubrium/prerender"
		if !strings.HasPrefix(image, "sha256:") || os.Getenv("TMPDIR") != staging {
			t.Fatal("run-scoped immutable image and shared staging are required")
		}
		resolved.SandboxExecutor = dockerexecutor.Config{Binary: os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_BINARY"), Host: os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_HOST"), CACertFile: os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE"), ClientCertFile: os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE"), ClientKeyFile: os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE")}
		if err := resolved.SandboxExecutor.Validate(); err != nil {
			t.Fatal(err)
		}
		resolved.Prerender = appconfig.PrerenderSettings{Enabled: true, SandboxImage: image, SandboxPlatform: "linux/" + runtime.GOARCH, StagingDirectory: staging, CPUs: "1", MemoryLimitBytes: 512 << 20, PIDsLimit: 128, MaxDocumentBytes: 1 << 20, MaxPlanBytes: 1 << 20, MaxArtifacts: 32, MaxArtifactBytes: 2 << 20, MaxTotalBytes: 8 << 20, Timeout: 90 * time.Second}
		plan.Components = append(plan.Components, "worker.prerender")
	}

	observer, e := observability.New(resolved.Observability)
	if e != nil {
		t.Fatal(e)
	}
	defer observer.Close(context.Background())
	resolved.Core.CacheStore.Observer = cacheObserver{observer: observer}
	resolved.Core.CacheObserver = cacheObserver{observer: observer}
	bootstrap, _, e := core.Start(context.Background(), resolved.Core)
	if e != nil {
		t.Fatalf("bootstrap disposable Core: %v", e)
	}
	session, _, e := bootstrap.Identity().Authenticate(context.Background(), token)
	if e != nil {
		t.Fatal(e)
	}
	var set core.FileSet
	if strings.HasPrefix(crashPhase, "read") {
		raw, err := os.ReadFile(filepath.Join(root, "feature-set-id"))
		if err != nil {
			t.Fatal(err)
		}
		set, e = bootstrap.Files().GetManagedFileSet(context.Background(), session, string(raw))
	} else {
		set, e = bootstrap.Files().CreateManagedFileSet(context.Background(), session, "qa", "feature-import", "features")
		if e == nil && strings.HasPrefix(crashPhase, "write") {
			e = os.WriteFile(filepath.Join(root, "feature-set-id"), []byte(set.ID), 0600)
		}
	}
	if e != nil {
		t.Fatal(e)
	}
	if e = bootstrap.Close(); e != nil {
		t.Fatal(e)
	}
	resolved.FeatureImport = appconfig.FeatureImportSettings{Enabled: true, TargetFileSetID: set.ID, OutputGroups: []string{"features"}, StagingDirectory: staging, ServiceCredential: token, Limits: archive.Limits{MaxArchiveBytes: 1 << 20, MaxEntries: 16, MaxEntryBytes: 1 << 18, MaxExpandedBytes: 1 << 20, MaxCompressionRatio: 100}}
	resolved, e = resolved.WithBuildPlan(plan)
	if e != nil {
		t.Fatal(e)
	}
	testTimeout := 15 * time.Minute
	if profile := os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE"); profile != "" {
		if _, ok := productLoadSettings(profile); !ok || !sandbox {
			t.Fatal("load requires a valid profile and the disposable sandbox")
		}
		testTimeout = 3 * time.Hour
	}
	ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
	defer cancel()
	var components *StartupComponents
	start := func() *core.ComponentApplication {
		t.Helper()
		registry, started, e := RegisterComponents(resolved, plan, observer)
		if e != nil {
			t.Fatal(e)
		}
		components = started
		app, e := core.Compose(ctx, plan, registry, 30*time.Second)
		if e != nil {
			t.Fatalf("start disposable CDN: %v", e)
		}
		return app
	}
	app := start()
	defer func() {
		if app != nil {
			if e := app.Close(context.Background()); e != nil {
				t.Error(e)
			}
		}
	}()
	if strings.HasPrefix(crashPhase, "read") {
		verifyHeadlessCrashRecovery(t, ctx, components, resolved, token, root)
		return
	}
	source := filepath.Join(root, "site.hcl")
	planFile := filepath.Join(root, "plan.json")
	envFile := filepath.Join(root, "crico.env")
	write := func(path, data string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(envFile, "CORE_TOKEN="+token+"\n")
	// Upload only fixture ZIPs created for this temporary run.
	auth, _, e := components.core.runtime.Identity().Authenticate(ctx, token)
	if e != nil {
		t.Fatal(e)
	}
	var featureHCL strings.Builder
	for _, name := range []string{"document", "layout", "button", "article"} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for _, file := range []string{"manifest.json", "entry.mjs", "style.css"} {
			b, e := os.ReadFile(filepath.Join("../../../tests/fixtures/feature-trees", name, file))
			if e != nil {
				t.Fatal(e)
			}
			w, e := z.Create(file)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(b); e != nil {
				t.Fatal(e)
			}
		}
		if e = z.Close(); e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(buf.Bytes())
		digest := hex.EncodeToString(sum[:])
		id, e := components.core.runtime.Files().CreateFileVerified(ctx, core.FileCritical, auth, uuid.NewString(), []string{"features"}, nil, "application/zip", int64(buf.Len()), digest, bytes.NewReader(buf.Bytes()))
		if e != nil {
			t.Fatal(e)
		}
		fmt.Fprintf(&featureHCL, "resource \"feature\" %q {\n intent = \"manage\"\n source_file_id = %q\n source_sha256 = %q\n consume_source = true\n}\n", name, id, digest)
	}
	tree := func() string {
		rows := []map[string]any{}
		for i, name := range []string{"document", "layout", "article"} {
			parent, slot := "", ""
			if i == 1 {
				parent, slot = "p0", "content"
			}
			if i == 2 {
				parent, slot = "p1", "items"
			}
			args := "{}"
			if i == 2 {
				args = `{"body":"Example","title":"Fixture"}`
			}
			rows = append(rows, map[string]any{"id": fmt.Sprintf("p%d", i), "parent_id": parent, "slot": slot,
				"feature_key": "$KEY_" + name, "version": "$VERSION_" + name, "digest": "$DIGEST_" + name, "mode": "prerender",
				"arguments_json": args, "bindings_json": "{}", "policy": map[string]any{"insert_slots": []string{}, "argument_paths": []string{}, "binding_paths": []string{}}})
		}
		b, e := json.Marshal(map[string]any{"format_version": 4, "placements": rows})
		if e != nil {
			t.Fatal(e)
		}
		str := string(b)
		for _, name := range []string{"document", "layout", "article"} {
			for token, field := range map[string]string{"KEY": "feature_key", "VERSION": "version", "DIGEST": "digest"} {
				str = strings.ReplaceAll(str, strconv.Quote("$"+token+"_"+name), "resource.feature."+name+"."+field)
			}
		}
		return str
	}
	theme, e := json.Marshal(designtokens.EmptyTheme())
	if e != nil {
		t.Fatal(e)
	}
	var themeObject any
	if e = json.Unmarshal(theme, &themeObject); e != nil {
		t.Fatal(e)
	}
	theme, e = json.Marshal(themeObject)
	if e != nil {
		t.Fatal(e)
	}
	// Save an explicit next-start Loader configuration through HCL.
	l := resolved.Loader
	loaderFields := map[string]any{"part_size": l.PartSize, "max_file_bytes": l.MaxFileBytes, "max_part_bytes": l.MaxPartBytes, "max_parts": l.MaxParts,
		"max_concurrent_commits": l.MaxConcurrentCommits, "max_concurrent_session_lookups": l.MaxConcurrentSessionLookups, "session_ttl": l.SessionTTL.String(),
		"commit_timeout": l.CommitTimeout.String(), "mode": l.Mode, "buffer_threshold": l.BufferThreshold, "max_buffered_bytes": l.MaxBufferedBytes,
		"session_cache_entries": l.SessionCacheEntries, "session_cache_max_bytes": l.SessionCacheMaxBytes, "session_cache_ttl": l.SessionCacheTTL.String(),
		"cleanup_interval": l.CleanupInterval.String(), "cleanup_batch_size": l.CleanupBatchSize + 1}
	var loaderHCL strings.Builder
	loaderHCL.WriteString("resource \"loader_settings\" \"global\" {\n intent = \"manage\"\n")
	for key, value := range loaderFields {
		raw, e := json.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		fmt.Fprintf(&loaderHCL, " %s = %s\n", key, raw)
	}
	loaderHCL.WriteString("}\n")
	write(source, featureHCL.String()+loaderHCL.String()+`resource "content_locales" "global" {
  intent = "manage"
  locales = ["en-US"]
  default_locale = "en-US"
}
resource "content_model" "global" {
  intent = "manage"
  format_version = 1
  entities = []
  positions = []
}
resource "content_records" "locale_en_us" {
  intent = "manage"
  depends_on = [resource.content_locales.global, resource.content_model.global]
  records = []
}
resource "content_selections" "home" {
  intent = "manage"
  page_id = resource.page.home.id
  locale = "en-US"
  selections = []
  depends_on = [resource.content_records.locale_en_us, resource.snapshot.home]
}
resource "content_publish" "locale_en_us" {
  intent = "manage"
  draft_revision = resource.content_selections.home.revision
}
resource "forms_schema" "contact" {
  intent = "manage"
  fields = [{ name = "message", definition = { type = "text", required = true } }]
}
`+fmt.Sprintf(`
resource "page" "home" {
 intent = "manage"
 name = "Home"
 template_enabled = true
 depends_on = [resource.feature.button]
 tree = %s
}
resource "snapshot" "home" {
 intent = "manage"
 page_id = resource.page.home.id
 parent_id = resource.page.home.root_snapshot_id
 parent_revision = resource.page.home.root_snapshot_revision
 name = "Home"
 tree = %s
 metadata_json = %s
 design_json = %s
 detach_from_template = false
}
`, tree(), tree(), strconv.Quote(`{"formatVersion":1,"siteName":"Home"}`), strconv.Quote(string(theme))))
	formFile, err := os.OpenFile(source, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := formFile.WriteString(`
resource "router_form_route" "form_session" {
 intent = "manage"
 path = "/forms/contact/session"
 operation_id = "public.form-session"
 enabled = true
 form_id = resource.forms_schema.contact.id
 schema_version = resource.forms_schema.contact.version
}
resource "router_form_route" "form_submit" {
 intent = "manage"
 path = "/forms/contact/submit"
 operation_id = "public.form-submit"
 enabled = true
 form_id = resource.forms_schema.contact.id
 schema_version = resource.forms_schema.contact.version
}
`); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE") != "" {
		// A standalone, bounded upload exercises Router and Loader without retaining
		// a form session for the upload request. The fixture group is run-owned.
		target, err := json.Marshal(map[string]any{"kind": "registered-operation", "operation_id": "public.form-upload",
			"operation_config": map[string]any{"enabled": true, "access_group": "features", "max_bytes": 1024,
				"allowed_content_types": []string{"image/png"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = fmt.Fprintf(formFile, "resource \"router_route\" \"load_upload\" {\n intent = \"manage\"\n path = \"/load/upload\"\n match = \"exact\"\n target_json = %s\n}\n", strconv.Quote(string(target))); err != nil {
			t.Fatal(err)
		}
	}
	if err := formFile.Close(); err != nil {
		t.Fatal(err)
	}
	if sandbox {
		extra := `
resource "build" "home" {
 intent = "manage"
 snapshot_id = resource.snapshot.home.id
 snapshot_revision = resource.snapshot.home.revision
 path = "/page/home"
 locale = "en-US"
 content_revision = resource.content_publish.locale_en_us.content_revision
}
resource "artifact_publish" "home" {
 intent = "manage"
 build_id = resource.build.home.id
}
resource "site_route" "home" {
 intent = "manage"
 path = "/page/home"
 match = "prefix"
 default_locale = "en-US"
 artifacts = [{locale="en-US",file_id=resource.artifact_publish.home.file_id}]
}

`
		f, e := os.OpenFile(source, os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.WriteString(extra); e != nil {
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
	common := []string{"--url", "https://" + address, "--system", "qa", "--ca", ca, "--cert", client, "--key", clientKey, "--token-env", "CORE_TOKEN", "--env-file", envFile, "--timeout", "4m"}
	run := func(command string, args ...string) []byte {
		t.Helper()
		argv := append(append([]string{command}, common...), args...)
		started := time.Now()
		out, e := exec.CommandContext(ctx, binary, argv...).CombinedOutput()
		t.Logf("HEADLESS_HCL_COMMAND command=%s elapsed_ms=%d success=%t", command, time.Since(started).Milliseconds(), e == nil)
		if e != nil {

			t.Fatalf("Crico %s: %v: %s", command, e, out)
		}
		if strings.Contains(string(out), token) {
			t.Fatal("credential leaked")
		}
		return out
	}
	run("describe")
	run("plan", "--file", source, "--out", planFile)
	run("apply", "--file", source, "--plan", planFile, "--yes")
	if !sandbox {
		// Exercise the real trusted build inputs and plan without requiring a
		// container executor. The sandbox gate additionally renders and publishes.
		bindings, err := components.core.recordDataStore(ctx, "configuration")
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte("snapshot.home"))
		row, err := bindings.Get(ctx, contracts.RecordKey{Namespace: "configuration/bindings", ScopeType: "global", ScopeID: "global", RecordKey: hex.EncodeToString(sum[:])})
		if err != nil {
			t.Fatal(err)
		}
		var binding struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(row.Payload, &binding); err != nil {
			t.Fatal(err)
		}
		website := components.core.websiteHandle.Load()
		authCtx, err := website.service.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := website.service.GetSnapshot(authCtx, binding.ID)
		if err != nil {
			t.Fatal(err)
		}
		store, err := components.core.recordDataStore(ctx, "website")
		if err != nil {
			t.Fatal(err)
		}
		dispatcher := bus.NewModuleDispatcher(components.core.dispatcher, "engine.website")
		files, err := contracts.NewCoreFilesClient(dispatcher, func() contracts.StreamRegistrar { return bus.NewScopedStreams() })
		if err != nil {
			t.Fatal(err)
		}
		content := websiteContentBuildProjectionAdapter{client: website.contentBuildView}
		projection, err := content.ResolveContentBuildProjection(ctx, snapshot.ID, "en-US")
		if err != nil {
			t.Fatalf("Content build projection: %v", err)
		}
		catalog, err := website.localeCatalog.LocaleCatalogRevision(ctx, "en-US")
		if err != nil {
			t.Fatalf("locale catalog: %v", err)
		}
		inputResolver, err := websiteapp.NewModuleBuildInputResolver(store, content, websiteBuildRouteProjectionClient{dispatcher: dispatcher}, "sha256:"+strings.Repeat("a", 64))
		if err != nil {
			t.Fatal(err)
		}
		input, err := inputResolver.ResolveBuildInputAtPath(ctx, snapshot, "/page/home", "en-US", catalog, projection.PublicationRevision)
		if err != nil {
			t.Fatalf("trusted build input: %v", err)
		}
		planResolver, err := websiteapp.NewModuleBuildPlanResolver(store, content, moduleCoreFiles{files: files}, resolved.Media.ProcessorVersion)
		if err != nil {
			t.Fatal(err)
		}
		renderPlan, err := planResolver.ResolveBuildPlan(authCtx, snapshot, input)
		if err != nil {
			t.Fatalf("build plan: %v", err)
		}
		payload, err := json.Marshal(websiteworkflow.Request{
			Version: prerendercontract.BuildPayloadVersion, BuildID: uuid.New(),
			Input: renderPlan.Input, Page: renderPlan.Page, Features: renderPlan.Features,
			Content: renderPlan.Content, Assets: renderPlan.Assets, InputDigest: renderPlan.InputDigest,
		})
		if err != nil {
			t.Fatal(err)
		}
		handler, err := websiteworkflow.NewHandler(websiteworkflow.Config{MaxAttempts: 3})
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := handler.WorkerHandler(ctx, contracts.OperationTask{TaskID: uuid.NewString(), Payload: payload})
		if err != nil || len(outcome.Children) != 1 {
			t.Fatalf("build root task: children=%d error=%v", len(outcome.Children), err)
		}
	}
	replans := 0
	checkNoop := func() {
		t.Helper()
		replans++
		next := filepath.Join(root, fmt.Sprintf("replan-%d.json", replans))
		run("plan", "--file", source, "--out", next)
		data, e := os.ReadFile(next)
		if e != nil {
			t.Fatal(e)
		}
		var p struct {
			Resources []struct{ Address, Action string } `json:"resources"`
		}
		if e = json.Unmarshal(data, &p); e != nil {
			t.Fatal(e)
		}
		expected := 15
		if sandbox {
			expected += 3
		}
		if os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE") != "" {
			expected++
		}
		if len(p.Resources) != expected {
			t.Fatalf("unexpected resource count %d", len(p.Resources))
		}
		for _, r := range p.Resources {
			if r.Action != "noop" {
				t.Errorf("%s action %s", r.Address, r.Action)
			}
		}
	}
	checkNoop()
	if e = app.Close(context.Background()); e != nil {
		t.Fatal(e)
	}
	app = nil
	app = start()
	checkNoop()
	if active := components.core.loaderConfig.Load(); active == nil || active.CleanupBatchSize != l.CleanupBatchSize+1 {
		t.Fatal("managed Loader settings did not survive restart")
	}
	if sandbox {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+resolved.RouterAPI.PublicListenAddress+"/page/home", nil)
		if e != nil {
			t.Fatal(e)
		}
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		data, e := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if e != nil || resp.StatusCode != 200 || !strings.Contains(string(data), "Fixture") || !strings.Contains(string(data), "К списку") {
			t.Fatalf("published page status=%d bytes=%d read=%v", resp.StatusCode, len(data), e)
		}
		asset := regexp.MustCompile(`/page/home/assets/[^" ]+`).FindString(string(data))
		if asset == "" {
			t.Fatal("published page has no route-scoped runtime asset")
		}
		assetURL := "http://" + resolved.RouterAPI.PublicListenAddress + asset
		assetResponse, e := http.Get(assetURL)
		if e != nil {
			t.Fatal(e)
		}
		etag := assetResponse.Header.Get("ETag")
		assetBytes, readErr := io.ReadAll(io.LimitReader(assetResponse.Body, 2<<20))
		assetResponse.Body.Close()
		if readErr != nil || assetResponse.StatusCode != http.StatusOK || len(assetBytes) == 0 || etag == "" {
			t.Fatalf("asset status=%d bytes=%d read=%v", assetResponse.StatusCode, len(assetBytes), readErr)
		}
		conditional, e := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
		if e != nil {
			t.Fatal(e)
		}
		conditional.Header.Set("If-None-Match", etag)
		cached, e := http.DefaultClient.Do(conditional)
		if e != nil {
			t.Fatal(e)
		}
		cached.Body.Close()
		if cached.StatusCode != http.StatusNotModified {
			t.Fatalf("conditional asset status=%d", cached.StatusCode)
		}

	}
	jar, e := cookiejar.New(nil)
	if e != nil {
		t.Fatal(e)
	}
	httpClient := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	base := "http://" + resolved.RouterAPI.PublicListenAddress
	call := func(path, body, key string, expected int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		response, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil || response.StatusCode != expected {
			t.Fatalf("form %s status=%d expected=%d read=%v", path, response.StatusCode, expected, err)
		}
		return data
	}
	call("/forms/contact/session", "", "", http.StatusCreated)
	key := uuid.NewString()
	first := call("/forms/contact/submit", `{"values":{"message":"fixture"}}`, key, http.StatusCreated)
	replay := call("/forms/contact/submit", `{"values":{"message":"fixture"}}`, key, http.StatusCreated)
	if !bytes.Equal(first, replay) {
		t.Fatal("form submission replay changed receipt")
	}
	if os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE") == "" && os.Getenv("TEST_CONFIGURATION_FAILOVER_RUN_ID") == "" {
		checkHeadlessConcurrentForms(t, ctx, base)
	}
	if os.Getenv("TEST_CONFIGURATION_FAILOVER_RUN_ID") != "" {
		checkHeadlessPrimaryPromotion(t, ctx, base, httpClient, key, first)
	}
	if profile := os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE"); profile != "" {
		runHeadlessProductLoad(t, ctx, base, "https://"+address, ca, client, clientKey, token, profile, observer)
	}
	if sandbox {
		buildID, resume := checkHeadlessBuildRecovery(t, ctx, components, resolved, token)
		if buildID == "" {
			t.Fatal("missing durable build identity")
		}
		if strings.HasPrefix(crashPhase, "write") {
			// Deliberately skip application shutdown after the durable Start.
			if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			t.Fatal("SIGKILL did not terminate the child")
		}
		if err := app.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
		app = nil
		app = start()
		resume(components)
	}
	for _, path := range []string{"/admin/", "/api/admin/content/locales", "/rpc"} {
		response, err := http.Get("http://" + resolved.RouterAPI.PublicListenAddress + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("%s returned %d", path, response.StatusCode)
		}
	}
}
