package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
)

// TestLivePublicRelease exercises the real GitHub release API and asset redirects.
// Only the App installation exchange is simulated. Never use this transport in
// production. The optional token is scoped to the GitHub API origin.
func TestLivePublicRelease(t *testing.T) {
	if os.Getenv("SHOP_QA_LIVE_RELEASE") != "1" {
		t.Skip("set SHOP_QA_LIVE_RELEASE=1 for the docup1/test public release")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	token := os.Getenv("SHOP_QA_GITHUB_TOKEN")
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.github.com" {
			switch r.URL.Path {
			case "/repos/docup1/test/installation":
				return response(r, 200, `{"id":7}`, nil), nil
			case "/app/installations/7/access_tokens":
				return response(r, 200, `{"token":"qa-fixture"}`, nil), nil
			}
			r = r.Clone(r.Context())
			r.Header = r.Header.Clone()
			r.Header.Del("Authorization")
			if token != "" {
				r.Header.Set("Authorization", "Bearer "+token)
			}
		} else if !assetHost(r.URL.Hostname()) || r.URL.Scheme != "https" {
			t.Fatalf("unexpected asset origin %s", r.URL.Host)
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	out := &writer{}
	w, err := newWorker(Config{
		AppID: 1, PrivateKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
		Timeout: 30 * time.Second, MaxJSONBytes: 1 << 20, MaxManifestBytes: 1 << 20,
		MaxArchiveBytes: 1 << 20, MaxReleasePages: 5, MaxAssetPages: 5, MaxRedirects: 3,
	}, out, []string{"features"}, transport)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	catalog, err := w.Discover(ctx, shopmanifest.Source{Owner: "docup1", Repository: "test"})
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, release := range catalog.Releases {
		for _, feature := range release.Features {
			if !strings.HasPrefix(feature.Key, "qa-") {
				continue
			}
			if _, err := w.Fetch(ctx, catalog.Source, release.ID, feature, "qa-live-"+feature.Key+"-"+feature.Version); err != nil {
				t.Fatalf("fetch %s@%s: %v", feature.Key, feature.Version, err)
			}
			sum := sha256.Sum256(out.data)
			if hex.EncodeToString(sum[:]) != feature.SHA256 || out.digest != feature.SHA256 {
				t.Fatalf("digest mismatch for %s@%s", feature.Key, feature.Version)
			}
			found[feature.Key] = true
			t.Logf("downloaded %s@%s (%d bytes)", feature.Key, feature.Version, len(out.data))
		}
	}
	if !found["qa-button"] || !found["qa-article"] {
		t.Fatalf("missing test features: %v", found)
	}
}
