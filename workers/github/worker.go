// Package github reads feature releases through a read-only GitHub App installation.
package github

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
)

var (
	ErrInvalid     = errors.New("invalid GitHub source or response")
	ErrAccess      = errors.New("GitHub access denied")
	ErrRateLimited = errors.New("GitHub rate limit exceeded")
	ErrUnavailable = errors.New("GitHub unavailable")
	ErrIntegrity   = errors.New("feature archive integrity mismatch")
	repoPart       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
)

type Config struct {
	AppID                                           int64
	PrivateKeyPEM                                   []byte
	Timeout                                         time.Duration
	MaxJSONBytes, MaxManifestBytes, MaxArchiveBytes int64
	MaxReleasePages, MaxAssetPages, MaxRedirects    int
}
type FileWriter interface {
	CreateFileVerified(context.Context, string, []string, map[string]string, string, int64, string, io.Reader) (string, error)
}
type Worker struct {
	config Config
	key    *rsa.PrivateKey
	client *http.Client
	files  FileWriter
	groups []string
}

func New(config Config, files FileWriter, groups []string) (*Worker, error) {
	return newWorker(config, files, groups, http.DefaultTransport)
}
func newWorker(c Config, files FileWriter, groups []string, transport http.RoundTripper) (*Worker, error) {
	if c.AppID <= 0 || c.Timeout <= 0 || c.MaxJSONBytes <= 0 || c.MaxManifestBytes <= 0 || c.MaxArchiveBytes <= 0 ||
		c.MaxReleasePages <= 0 || c.MaxAssetPages <= 0 || c.MaxRedirects <= 0 || files == nil || len(groups) == 0 || transport == nil {
		return nil, ErrInvalid
	}
	block, _ := pem.Decode(c.PrivateKeyPEM)
	if block == nil {
		return nil, ErrInvalid
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, e := x509.ParsePKCS8PrivateKey(block.Bytes)
		if e != nil {
			return nil, ErrInvalid
		}
		var ok bool
		key, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, ErrInvalid
		}
	}
	if key.N.BitLen() < 2048 || key.Validate() != nil {
		return nil, ErrInvalid
	}
	c.PrivateKeyPEM = nil
	return &Worker{config: c, key: key, files: files, groups: append([]string(nil), groups...), client: &http.Client{Transport: transport, Timeout: c.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (w *Worker) jwt(now time.Time) (string, error) {
	enc := base64.RawURLEncoding.EncodeToString
	header := enc([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payload, _ := json.Marshal(map[string]any{"iat": now.Unix() - 60, "exp": now.Unix() + 540, "iss": strconv.FormatInt(w.config.AppID, 10)})
	msg := header + "." + enc(payload)
	hash := sha256.Sum256([]byte(msg))
	sig, err := rsa.SignPKCS1v15(rand.Reader, w.key, crypto.SHA256, hash[:])
	if err != nil {
		return "", ErrInvalid
	}
	return msg + "." + enc(sig), nil
}
func (w *Worker) request(ctx context.Context, method, path, token, accept string, body io.Reader, limit int64, asset bool) ([]byte, http.Header, error) {
	target := "https://api.github.com" + path
	for redirects := 0; ; redirects++ {
		req, err := http.NewRequestWithContext(ctx, method, target, body)
		if err != nil {
			return nil, nil, ErrInvalid
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "zubrium-feature-shop")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if req.URL.Host == "api.github.com" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := w.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			return nil, nil, ErrUnavailable
		}
		if asset && (resp.StatusCode == 301 || resp.StatusCode == 302 || resp.StatusCode == 303 || resp.StatusCode == 307 || resp.StatusCode == 308) {
			loc, err := resp.Location()
			resp.Body.Close()
			if err != nil || redirects >= w.config.MaxRedirects || loc.Scheme != "https" || loc.User != nil || loc.Port() != "" || !assetHost(loc.Hostname()) {
				return nil, nil, ErrInvalid
			}
			target = loc.String()
			method = http.MethodGet
			body = nil
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			if resp.StatusCode == 429 || (resp.StatusCode == 403 && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")) {
				return nil, nil, ErrRateLimited
			}
			if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 {
				return nil, nil, ErrAccess
			}
			return nil, nil, ErrUnavailable
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		closeErr := resp.Body.Close()
		if readErr != nil || closeErr != nil || int64(len(data)) > limit {
			return nil, nil, ErrInvalid
		}
		return data, resp.Header, nil
	}
}
func assetHost(host string) bool {
	return host == "release-assets.githubusercontent.com" || host == "objects.githubusercontent.com" || host == "github-releases.githubusercontent.com"
}
func (w *Worker) json(ctx context.Context, method, path, token string, body io.Reader, out any) (http.Header, error) {
	data, h, err := w.request(ctx, method, path, token, "application/vnd.github+json", body, w.config.MaxJSONBytes, false)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, out) != nil {
		return nil, ErrInvalid
	}
	return h, nil
}
func (w *Worker) authorize(ctx context.Context, s shopmanifest.Source) (shopmanifest.Source, string, error) {
	if !repoPart.MatchString(s.Owner) || !repoPart.MatchString(s.Repository) {
		return shopmanifest.Source{}, "", ErrInvalid
	}
	jwt, err := w.jwt(time.Now())
	if err != nil {
		return shopmanifest.Source{}, "", err
	}
	path := "/repos/" + url.PathEscape(s.Owner) + "/" + url.PathEscape(s.Repository)
	var inst struct {
		ID          int64   `json:"id"`
		SuspendedAt *string `json:"suspended_at"`
	}
	if s.RepositoryID < 0 || s.InstallationID < 0 || (s.RepositoryID == 0) != (s.InstallationID == 0) {
		return shopmanifest.Source{}, "", ErrInvalid
	}
	if s.InstallationID == 0 {
		if _, err = w.json(ctx, "GET", path+"/installation", jwt, nil, &inst); err != nil {
			return shopmanifest.Source{}, "", err
		}
	} else {
		inst.ID = s.InstallationID
	}
	if inst.ID <= 0 || inst.SuspendedAt != nil || (s.InstallationID != 0 && s.InstallationID != inst.ID) {
		return shopmanifest.Source{}, "", ErrAccess
	}
	var token struct {
		Token string `json:"token"`
	}
	claims := map[string]any{"permissions": map[string]string{"contents": "read"}}
	if s.RepositoryID != 0 {
		claims["repository_ids"] = []int64{s.RepositoryID}
	}
	body, _ := json.Marshal(claims)
	if _, err = w.json(ctx, "POST", fmt.Sprintf("/app/installations/%d/access_tokens", inst.ID), jwt, bytes.NewReader(body), &token); err != nil {
		return shopmanifest.Source{}, "", err
	}
	if token.Token == "" {
		return shopmanifest.Source{}, "", ErrInvalid
	}
	var repo struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Owner struct {
			Login string `json:"login"`
		} `json:"owner"`
	}
	repoLookup := path
	if s.RepositoryID != 0 {
		repoLookup = fmt.Sprintf("/repositories/%d", s.RepositoryID)
	}
	if _, err = w.json(ctx, "GET", repoLookup, token.Token, nil, &repo); err != nil {
		return shopmanifest.Source{}, "", err
	}
	if repo.ID <= 0 || !repoPart.MatchString(repo.Name) || !repoPart.MatchString(repo.Owner.Login) || (s.RepositoryID != 0 && s.RepositoryID != repo.ID) {
		return shopmanifest.Source{}, "", ErrAccess
	}
	if s.InstallationID != 0 {
		var current struct {
			ID          int64   `json:"id"`
			SuspendedAt *string `json:"suspended_at"`
		}
		canonical := shopmanifest.Source{Owner: repo.Owner.Login, Repository: repo.Name}
		if _, err = w.json(ctx, "GET", repoPath(canonical)+"/installation", jwt, nil, &current); err != nil {
			return shopmanifest.Source{}, "", err
		}
		if current.ID != inst.ID || current.SuspendedAt != nil {
			return shopmanifest.Source{}, "", ErrAccess
		}
	}
	return shopmanifest.Source{Owner: repo.Owner.Login, Repository: repo.Name, RepositoryID: repo.ID, InstallationID: inst.ID}, token.Token, nil
}

type releaseDTO struct {
	ID         int64  `json:"id"`
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}
type assetDTO struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	State string `json:"state"`
}

func nextPage(h http.Header) bool { return strings.Contains(h.Get("Link"), `rel="next"`) }
func repoPath(s shopmanifest.Source) string {
	return "/repos/" + url.PathEscape(s.Owner) + "/" + url.PathEscape(s.Repository)
}
func (w *Worker) assets(ctx context.Context, s shopmanifest.Source, token string, id int64) ([]assetDTO, error) {
	var all []assetDTO
	for page := 1; page <= w.config.MaxAssetPages; page++ {
		var part []assetDTO
		h, err := w.json(ctx, "GET", fmt.Sprintf("%s/releases/%d/assets?per_page=100&page=%d", repoPath(s), id, page), token, nil, &part)
		if err != nil {
			return nil, err
		}
		all = append(all, part...)
		if !nextPage(h) {
			return all, nil
		}
	}
	return nil, ErrInvalid
}
func (w *Worker) asset(ctx context.Context, s shopmanifest.Source, token string, id int64, limit int64) ([]byte, error) {
	b, _, err := w.request(ctx, "GET", fmt.Sprintf("%s/releases/assets/%d", repoPath(s), id), token, "application/octet-stream", nil, limit, true)
	return b, err
}
func (w *Worker) Discover(ctx context.Context, source shopmanifest.Source) (shopmanifest.Catalog, error) {
	s, token, err := w.authorize(ctx, source)
	if err != nil {
		return shopmanifest.Catalog{}, err
	}
	catalog := shopmanifest.Catalog{Source: s, Releases: []shopmanifest.Release{}}
	for page := 1; page <= w.config.MaxReleasePages; page++ {
		var part []releaseDTO
		h, err := w.json(ctx, "GET", fmt.Sprintf("%s/releases?per_page=100&page=%d", repoPath(s), page), token, nil, &part)
		if err != nil {
			return shopmanifest.Catalog{}, err
		}
		for _, r := range part {
			if r.Draft || r.ID <= 0 {
				continue
			}
			out := shopmanifest.Release{ID: r.ID, Tag: r.Tag, Prerelease: r.Prerelease, Features: []shopmanifest.AssetFeature{}}
			assets, err := w.assets(ctx, s, token, r.ID)
			if err != nil {
				return shopmanifest.Catalog{}, err
			}
			var manifest assetDTO
			count := 0
			byName := map[string]assetDTO{}
			refs := make([]shopmanifest.Asset, 0, len(assets))
			for _, a := range assets {
				if a.State != "uploaded" || a.ID <= 0 {
					continue
				}
				refs = append(refs, shopmanifest.Asset{ID: a.ID, Name: a.Name, Size: a.Size})
				byName[a.Name] = a
				if a.Name == "feature-shop.json" {
					manifest = a
					count++
				}
			}
			if count != 1 || manifest.Size <= 0 || manifest.Size > w.config.MaxManifestBytes {
				out.Error = "manifest_missing_or_invalid"
			} else {
				data, err := w.asset(ctx, s, token, manifest.ID, w.config.MaxManifestBytes)
				if err != nil {
					return shopmanifest.Catalog{}, err
				}
				m, err := shopmanifest.Decode(data, refs, int(w.config.MaxManifestBytes))
				if err != nil {
					out.Error = "manifest_invalid"
				} else {
					for _, f := range m.Features {
						a := byName[f.Asset]
						if a.Size <= 0 || a.Size > w.config.MaxArchiveBytes {
							out.Error = "archive_size_invalid"
							out.Features = nil
							break
						}
						out.Features = append(out.Features, shopmanifest.AssetFeature{Feature: f, AssetID: a.ID, Size: a.Size})
					}
				}
			}
			catalog.Releases = append(catalog.Releases, out)
		}
		if !nextPage(h) {
			return catalog, nil
		}
	}
	return shopmanifest.Catalog{}, ErrInvalid
}

// Fetch rechecks the published release and asset identity before storing bytes.
func (w *Worker) Fetch(ctx context.Context, source shopmanifest.Source, releaseID int64, feature shopmanifest.AssetFeature, requestKey string) (string, error) {
	if source.RepositoryID <= 0 || source.InstallationID <= 0 || releaseID <= 0 || feature.AssetID <= 0 || requestKey == "" || !shopmanifest.ValidKey(feature.Key) || !shopmanifest.ValidVersion(feature.Version) || !shopmanifest.ValidDigest(feature.SHA256) {
		return "", ErrInvalid
	}
	s, token, err := w.authorize(ctx, source)
	if err != nil {
		return "", err
	}
	var r releaseDTO
	if _, err = w.json(ctx, "GET", fmt.Sprintf("%s/releases/%d", repoPath(s), releaseID), token, nil, &r); err != nil {
		return "", err
	}
	if r.ID != releaseID || r.Draft {
		return "", ErrInvalid
	}
	assets, err := w.assets(ctx, s, token, releaseID)
	if err != nil {
		return "", err
	}
	refs := make([]shopmanifest.Asset, 0, len(assets))
	var manifest assetDTO
	found := false
	for _, a := range assets {
		if a.State != "uploaded" || a.ID <= 0 {
			continue
		}
		refs = append(refs, shopmanifest.Asset{ID: a.ID, Name: a.Name, Size: a.Size})
		if a.Name == "feature-shop.json" {
			manifest = a
		}
		if a.ID == feature.AssetID && a.Name == feature.Asset && a.Size == feature.Size {
			found = true
		}
	}
	if !found || manifest.ID <= 0 || manifest.Size > w.config.MaxManifestBytes || feature.Size <= 0 || feature.Size > w.config.MaxArchiveBytes {
		return "", ErrInvalid
	}
	raw, err := w.asset(ctx, s, token, manifest.ID, w.config.MaxManifestBytes)
	if err != nil {
		return "", err
	}
	m, err := shopmanifest.Decode(raw, refs, int(w.config.MaxManifestBytes))
	if err != nil {
		return "", ErrInvalid
	}
	matched := false
	for _, f := range m.Features {
		if f == feature.Feature {
			matched = true
		}
	}
	if !matched {
		return "", ErrIntegrity
	}
	data, err := w.asset(ctx, s, token, feature.AssetID, w.config.MaxArchiveBytes)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) != feature.Size || hex.EncodeToString(hash[:]) != feature.SHA256 {
		return "", ErrIntegrity
	}
	if err = checkIdentity(data, feature.Key, feature.Version, w.config.MaxManifestBytes); err != nil {
		return "", err
	}
	return w.files.CreateFileVerified(ctx, requestKey, w.groups, map[string]string{"feature_key": feature.Key, "feature_version": feature.Version}, "application/zip", int64(len(data)), feature.SHA256, bytes.NewReader(data))
}
func checkIdentity(data []byte, key, version string, max int64) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ErrIntegrity
	}
	var found bool
	for _, f := range z.File {
		if f.Name != "manifest.json" || f.FileInfo().IsDir() {
			continue
		}
		if found || f.UncompressedSize64 > uint64(max) {
			return ErrIntegrity
		}
		found = true
		r, err := f.Open()
		if err != nil {
			return ErrIntegrity
		}
		b, e := io.ReadAll(io.LimitReader(r, max+1))
		ce := r.Close()
		var m struct {
			Key     string `json:"key"`
			Version string `json:"version"`
		}
		if e != nil || ce != nil || int64(len(b)) > max || json.Unmarshal(b, &m) != nil || m.Key != key || m.Version != version {
			return ErrIntegrity
		}
	}
	if !found {
		return ErrIntegrity
	}
	return nil
}
