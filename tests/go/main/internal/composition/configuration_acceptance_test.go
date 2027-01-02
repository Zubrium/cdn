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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/main/internal/productconfig"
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
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	objects := filepath.Join(root, "objects")
	if e := os.Mkdir(objects, 0700); e != nil {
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
	env := func(name string) string {
		if name == "QA_BOOTSTRAP" || strings.HasSuffix(name, "_SERVICE_CREDENTIAL") {
			return token
		}
		return ""
	}
	cfg.RouterAPI.LocalePreference.Enabled = false
	cfg.RouterAPI.LocalePreference.Secure = nil
	cfg.RouterAPI.LocalePreference.MaxAge = ""
	resolved, e := cfg.Resolve(env)
	if e != nil {
		t.Fatalf("resolve disposable configuration: %v", e)
	}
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
	if e := os.Mkdir(staging, 0700); e != nil {
		t.Fatal(e)
	}
	resolved.HTTP.ListenAddress = "127.0.0.1:0"
	publicReservation, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	resolved.RouterAPI.PublicListenAddress = publicReservation.Addr().String()
	publicReservation.Close()
	plan := core.BuildPlan{Components: []string{"core", "engine.loader", "engine.website", "engine.content", "engine.forms", "engine.router", "engine.publication", "composition.retirement", "worker.archive", "admin.files", "public.router"}}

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
		plan.Components = append(plan.Components, "worker.prerender", "public.form-session", "public.form-submit")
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
	set, e := bootstrap.Files().CreateManagedFileSet(context.Background(), session, "qa", "feature-import", "features")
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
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
 default_locale = "en-US"
 artifacts = [{locale="en-US",file_id=resource.artifact_publish.home.file_id}]
}
resource "router_route" "form_session" {
 intent = "manage"
 path = "/forms/contact/session"
 match = "exact"
 target_json = jsonencode({kind="registered-operation", operation_id="public.form-session", operation_config={enabled=true,form_id=resource.forms_schema.contact.id,schema_version=resource.forms_schema.contact.version}})
}
resource "router_route" "form_submit" {
 intent = "manage"
 path = "/forms/contact/submit"
 match = "exact"
 target_json = jsonencode({kind="registered-operation", operation_id="public.form-submit", operation_config={enabled=true,form_id=resource.forms_schema.contact.id,schema_version=resource.forms_schema.contact.version}})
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
		out, e := exec.CommandContext(ctx, binary, argv...).CombinedOutput()
		if e != nil {
			if command == "apply" && sandbox {
				store, storeErr := components.core.recordDataStore(ctx, "configuration")
				sum := sha256.Sum256([]byte("build.home"))
				if storeErr == nil {
					rec, readErr := store.Get(ctx, contracts.RecordKey{Namespace: "configuration/bindings", ScopeType: "global", ScopeID: "global", RecordKey: hex.EncodeToString(sum[:])})
					var pending struct {
						Pending struct {
							OperationID string
							Desired     struct {
								SnapshotID       string `json:"snapshot_id"`
								SnapshotRevision int64  `json:"snapshot_revision"`
								Path             string
								Locale           string
								ContentRevision  int64 `json:"content_revision"`
							}
						}
					}
					if readErr == nil && json.Unmarshal(rec.Payload, &pending) == nil {
						authCtx, authErr := components.core.websiteHandle.Load().service.Authenticate(ctx, token)
						if authErr == nil {
							v := pending.Pending.Desired
							job, buildErr := components.core.websiteHandle.Load().service.BuildSnapshotAtPath(authCtx, contracts.AdminWebsiteBuildPathRequest{SnapshotID: v.SnapshotID, ExpectedSnapshotRevision: v.SnapshotRevision, Path: v.Path, Locale: v.Locale, ContentRevision: v.ContentRevision, IdempotencyKey: pending.Pending.OperationID})
							t.Logf("native build diagnostic: error=%v state=%s code=%s id=%s", buildErr, job.State, job.ErrorCode, job.ID)
							if job.ID != "" {
								current, getErr := components.core.websiteHandle.Load().service.GetBuild(authCtx, job.ID)
								t.Logf("native build read: state=%s code=%s error=%v", current.State, current.ErrorCode, getErr)
							}
							var binding struct{ Pending *core.ConfigurationChange }
							if json.Unmarshal(rec.Payload, &binding) == nil && binding.Pending != nil {
								website := components.core.websiteHandle.Load().service
								b, busErr := bus.NewConfigurationWebsiteBus(bus.ConcurrencyLimits{MaxInFlight: resolved.Scales.Bus.MaxInFlight}, website, token)
								if busErr == nil {
									probe := productconfig.Build{Bus: b, PollInterval: 50 * time.Millisecond, WaitTimeout: 2 * time.Second}
									_, _, probeErr := probe.Create(ctx, *binding.Pending)
									t.Logf("same-key build reconciliation probe: error=%v", probeErr)
								}
							}
							if job.ID != "" {
								websiteStore, e := components.core.recordDataStore(ctx, "website")
								if e == nil {
									record, e := websiteStore.Get(ctx, websiterepo.BuildKey(job.ID))
									var ids struct {
										WorkflowID string `json:"workflow_id"`
										RootTaskID string `json:"root_task_id"`
									}
									if e == nil && json.Unmarshal(record.Payload, &ids) == nil {
										workflowID, e1 := uuid.Parse(ids.WorkflowID)
										rootID, e2 := uuid.Parse(ids.RootTaskID)
										client, e3 := components.core.runtime.Coordinator().WorkflowClient("engine.website")
										if e1 == nil && e2 == nil && e3 == nil {
											rootResult, e := client.GetTaskResult(ctx, workflowID, rootID)
											t.Logf("root task state=%s code=%s error=%v", rootResult.State, rootResult.ErrorCode, e)
											childID, e := client.ResolveTaskID(ctx, workflowID, rootID, "prerender:"+job.ID)
											if e == nil {
												child, e := client.GetTaskResult(ctx, workflowID, childID)
												t.Logf("render task state=%s code=%s error=%v", child.State, child.ErrorCode, e)
											}
										}
									}
								}
							}
						}
					} else {
						t.Logf("build binding unavailable: %v", readErr)
					}
				}
			}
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
		expected := 13
		if sandbox {
			expected += 5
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

		jar, e := cookiejar.New(nil)
		if e != nil {
			t.Fatal(e)
		}
		client := &http.Client{Jar: jar, Timeout: 15 * time.Second}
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
			response, err := client.Do(req)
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
