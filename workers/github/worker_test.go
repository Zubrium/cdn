package github

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type writer struct {
	data   []byte
	digest string
}

func (w *writer) CreateFileVerified(_ context.Context, _ string, _ []string, _ map[string]string, _ string, _ int64, d string, r io.Reader) (string, error) {
	w.data, _ = io.ReadAll(r)
	w.digest = d
	return "file-id", nil
}
func response(r *http.Request, status int, body string, h http.Header) *http.Response {
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: h, Request: r}
}
func fixture(t *testing.T, mode string) (*Worker, *writer, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, _ := z.Create("manifest.json")
	fmt.Fprint(f, `{"key":"ui.button","version":"1.2.3"}`)
	z.Close()
	archive := buf.Bytes()
	sum := sha256.Sum256(archive)
	digest := hex.EncodeToString(sum[:])
	manifest := fmt.Sprintf(`{"format":1,"features":[{"key":"ui.button","version":"1.2.3","asset":"button.zip","sha256":"%s"}]}`, digest)
	assets := fmt.Sprintf(`[{"id":10,"name":"feature-shop.json","size":%d,"state":"uploaded"},{"id":11,"name":"button.zip","size":%d,"state":"uploaded"}]`, len(manifest), len(archive))
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "release-assets.githubusercontent.com" {
			if r.Header.Get("Authorization") != "" {
				t.Fatal("credential leaked")
			}
			return response(r, 200, string(archive), nil), nil
		}
		if r.URL.Host != "api.github.com" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Fatalf("bad request %s", r.URL)
		}
		path := r.URL.Path
		switch path {
		case "/repos/acme/widgets/installation":
			return response(r, 200, `{"id":7}`, nil), nil
		case "/app/installations/7/access_tokens":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if p := body["permissions"].(map[string]any); p["contents"] != "read" {
				t.Fatal(p)
			}
			return response(r, 200, `{"token":"installation-token"}`, nil), nil
		case "/repos/acme/widgets", "/repositories/42":
			return response(r, 200, `{"id":42,"name":"widgets","owner":{"login":"acme"}}`, nil), nil
		case "/repos/acme/widgets/releases":
			if mode == "rate" {
				return response(r, 403, "", http.Header{"X-Ratelimit-Remaining": []string{"0"}}), nil
			}
			if r.URL.Query().Get("page") == "1" {
				return response(r, 200, `[{"id":9,"tag_name":"v3","draft":false,"prerelease":false}]`, http.Header{"Link": []string{`<https://api.github.com/...>; rel="next"`}}), nil
			}
			return response(r, 200, `[]`, nil), nil
		case "/repos/acme/widgets/releases/9":
			return response(r, 200, `{"id":9,"tag_name":"v3"}`, nil), nil
		case "/repos/acme/widgets/releases/9/assets":
			return response(r, 200, assets, nil), nil
		case "/repos/acme/widgets/releases/assets/10":
			return response(r, 200, manifest, nil), nil
		case "/repos/acme/widgets/releases/assets/11":
			host := "https://release-assets.githubusercontent.com/file"
			if mode == "evil" {
				host = "https://evil.example/file"
			}
			return response(r, 302, "", http.Header{"Location": []string{host}}), nil
		}
		t.Fatalf("unexpected %s", r.URL)
		return nil, nil
	})
	out := &writer{}
	w, err := newWorker(Config{AppID: 1, PrivateKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), Timeout: time.Second, MaxJSONBytes: 1 << 20, MaxManifestBytes: 4096, MaxArchiveBytes: 1 << 20, MaxReleasePages: 3, MaxAssetPages: 3, MaxRedirects: 2}, out, []string{"features"}, tr)
	if err != nil {
		t.Fatal(err)
	}
	return w, out, archive
}
func TestDiscoverAndFetch(t *testing.T) {
	w, out, archive := fixture(t, "")
	c, err := w.Discover(context.Background(), shopmanifest.Source{Owner: "acme", Repository: "widgets"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Source.RepositoryID != 42 || len(c.Releases) != 1 || len(c.Releases[0].Features) != 1 {
		t.Fatalf("%+v", c)
	}
	f := c.Releases[0].Features[0]
	id, err := w.Fetch(context.Background(), c.Source, 9, f, "request")
	if err != nil || id != "file-id" || !bytes.Equal(out.data, archive) || out.digest != f.SHA256 {
		t.Fatalf("%s %v", id, err)
	}
	f.SHA256 = strings.Repeat("0", 64)
	if _, err = w.Fetch(context.Background(), c.Source, 9, f, "request"); !errors.Is(err, ErrIntegrity) {
		t.Fatal(err)
	}
}
func TestRateAndRedirect(t *testing.T) {
	w, _, _ := fixture(t, "rate")
	if _, err := w.Discover(context.Background(), shopmanifest.Source{Owner: "acme", Repository: "widgets"}); !errors.Is(err, ErrRateLimited) {
		t.Fatal(err)
	}
	w, _, _ = fixture(t, "evil")
	c, err := w.Discover(context.Background(), shopmanifest.Source{Owner: "acme", Repository: "widgets"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Fetch(context.Background(), c.Source, 9, c.Releases[0].Features[0], "request"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
