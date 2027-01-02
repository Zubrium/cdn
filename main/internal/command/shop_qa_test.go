//go:build full && shop_qa

package command

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	config "github.com/Zubrium/cdn/main/internal/config"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

// This opt-in harness runs the real composition against a disposable database.
// The only simulated GitHub endpoints are the App installation exchange.
type shopQATransport struct {
	base  http.RoundTripper
	token string
}

type shopQACacheObserver struct{}

func (shopQACacheObserver) IncCounter(context.Context, string, float64, ...core.CacheLabel)       {}
func (shopQACacheObserver) SetGauge(context.Context, string, float64, ...core.CacheLabel)         {}
func (shopQACacheObserver) ObserveHistogram(context.Context, string, float64, ...core.CacheLabel) {}

func (q shopQATransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "api.github.com" {
		var body string
		switch r.URL.Path {
		case "/repos/docup1/test/installation":
			body = `{"id":7}`
		case "/app/installations/7/access_tokens":
			body = `{"token":"shop-qa-fixture"}`
		}
		if body != "" {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		}
		r = r.Clone(r.Context())
		r.Header = r.Header.Clone()
		r.Header.Del("Authorization")
		if q.token != "" {
			r.Header.Set("Authorization", "Bearer "+q.token)
		}
	}
	return q.base.RoundTrip(r)
}

func shopQAConfig(t *testing.T) (string, string, config.Resolved) {
	t.Helper()
	dir := os.Getenv("SHOP_QA_DIR")
	if !strings.HasPrefix(dir, "/tmp/shop-qa-") || filepath.Clean(dir) != dir {
		t.Fatal("SHOP_QA_DIR must identify a disposable /tmp/shop-qa-* directory")
	}
	path := filepath.Join(dir, "config.yaml")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := cfg.Resolve(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	run := os.Getenv("SHOP_QA_RUN_ID")
	db, err := url.Parse(resolved.Core.Database.URL)
	migration, migrationErr := url.Parse(resolved.Core.MigrationDatabaseURL)
	if !regexp.MustCompile(`^shopqa-[0-9]+-[0-9]+$`).MatchString(run) || err != nil || migrationErr != nil ||
		resolved.Core.Database.Type != "postgres" || db.Scheme != "postgres" ||
		db.Hostname() != "127.0.0.1" || db.Port() == "" || db.Path != "/zubrium_core_qa_"+run ||
		migration.Scheme != db.Scheme || migration.Host != db.Host || migration.Path != db.Path {
		t.Fatal("refusing database outside the declared disposable Shop QA run")
	}
	for _, connection := range []*url.URL{db, migration} {
		for key := range connection.Query() {
			if key != "sslmode" {
				t.Fatal("refusing database connection overrides in Shop QA")
			}
		}
	}
	if resolved.Core.AtlasBinary != filepath.Join(dir, "atlas") {
		t.Fatal("refusing Atlas binary outside the disposable Shop QA directory")
	}
	if resolved.Core.ObjectStore.Type != "fs" ||
		resolved.Core.ObjectStore.Directory != filepath.Join(dir, "objects") {
		t.Fatal("refusing object storage outside the disposable Shop QA directory")
	}
	for _, path := range []string{
		resolved.FeatureImport.StagingDirectory, resolved.Prerender.StagingDirectory, resolved.Media.StagingDirectory,
	} {
		if path != "" && path != filepath.Join(dir, "staging") {
			t.Fatal("refusing staging outside the disposable Shop QA directory")
		}
	}
	for _, address := range []string{resolved.HTTP.ListenAddress, resolved.RouterAPI.PublicListenAddress} {
		if address == "" {
			continue
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
			t.Fatal("refusing a non-loopback Shop QA listener")
		}
	}
	for _, name := range []string{"objects", "staging"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatal("Shop QA storage directories must exist and must not be symlinks")
		}
	}
	return dir, path, resolved
}

func TestShopQAValidateEnvironment(t *testing.T) {
	shopQAConfig(t)
}

func TestShopQAProvision(t *testing.T) {
	dir, _, cfg := shopQAConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cfg.Core.CacheObserver = shopQACacheObserver{}
	cfg.Core.CacheStore.Observer = shopQACacheObserver{}
	r, _, err := core.Start(ctx, cfg.Core)
	if err != nil {
		t.Fatalf("start disposable Core: %v", err)
	}
	defer r.Close()
	secret, err := os.ReadFile(filepath.Join(dir, "bootstrap"))
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := r.Identity().Authenticate(ctx, strings.TrimSpace(string(secret)))
	if err != nil {
		t.Fatal(err)
	}
	set, err := r.Files().CreateManagedFileSet(ctx, session, "shop-qa", "feature-import", "features")
	if err != nil {
		t.Fatal(err)
	}
	credentials := map[string]string{"fileset": set.ID}
	for _, name := range []string{"ROUTER", "FORMS_FILE", "CONTENT", "WEBSITE", "FEATURE_IMPORT", "SHOP"} {
		_, credential, err := r.IdentityAdmin().CreatePrincipalWithAccess(ctx, session, "Shop QA "+name, nil, false, cfg.Core.AccessGroups)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		credentials["ZUBRIUM_"+name+"_SERVICE_CREDENTIAL"] = credential
	}
	data, err := json.Marshal(credentials)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "services.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestShopQAServer(t *testing.T) {
	_, path, _ := shopQAConfig(t)
	original := http.DefaultTransport
	http.DefaultTransport = shopQATransport{base: original, token: os.Getenv("SHOP_QA_GITHUB_TOKEN")}
	defer func() { http.DefaultTransport = original }()
	code := Run([]string{"--suppress-bootstrap-secret", "--config", path}, os.Stdout, os.Stderr)
	if code != 0 {
		t.Fatalf("product exited with %d", code)
	}
}
