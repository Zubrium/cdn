// Package shopmanifest defines the release asset exchanged with feature repositories.
package shopmanifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	httpjson "github.com/Zubrium/cdn/pkg/json"
	"io"
	"regexp"
	"strings"
)

var (
	ErrInvalid     = errors.New("invalid shop manifest")
	repoPattern    = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	ownerPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	keyPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	digestPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-((?:0|[1-9][0-9]*|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*))*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)
)

type Manifest struct {
	Format   int       `json:"format"`
	Features []Feature `json:"features"`
}
type Feature struct {
	Key     string `json:"key"`
	Version string `json:"version"`
	Asset   string `json:"asset"`
	SHA256  string `json:"sha256"`
}
type Asset struct {
	ID   int64
	Name string
	Size int64
}

func ValidOwner(owner string) bool { return ownerPattern.MatchString(owner) }
func ValidRepository(repo string) bool {
	return repoPattern.MatchString(repo) && repo != "." && repo != ".."
}
func ValidKey(key string) bool       { return len(key) <= 128 && keyPattern.MatchString(key) }
func ValidDigest(digest string) bool { return digestPattern.MatchString(digest) }
func ValidVersion(version string) bool {
	return len(version) <= 128 && versionPattern.MatchString(version)
}
func Prerelease(version string) bool {
	m := versionPattern.FindStringSubmatch(version)
	return len(m) > 4 && m[4] != ""
}

// Compare follows SemVer precedence. Build metadata does not affect ordering.
func Compare(a, b string) (int, error) {
	x, y := versionPattern.FindStringSubmatch(a), versionPattern.FindStringSubmatch(b)
	if x == nil || y == nil {
		return 0, ErrInvalid
	}
	for i := 1; i <= 3; i++ {
		if c := compareNumber(x[i], y[i]); c != 0 {
			return c, nil
		}
	}
	if x[4] == y[4] {
		return 0, nil
	}
	if x[4] == "" {
		return 1, nil
	}
	if y[4] == "" {
		return -1, nil
	}
	xs, ys := strings.Split(x[4], "."), strings.Split(y[4], ".")
	for i := 0; i < len(xs) && i < len(ys); i++ {
		xn, yn := numeric(xs[i]), numeric(ys[i])
		var c int
		switch {
		case xn && yn:
			c = compareNumber(xs[i], ys[i])
		case xn:
			c = -1
		case yn:
			c = 1
		default:
			c = strings.Compare(xs[i], ys[i])
		}
		if c != 0 {
			return c, nil
		}
	}
	if len(xs) < len(ys) {
		return -1, nil
	}
	if len(xs) > len(ys) {
		return 1, nil
	}
	return 0, nil
}
func numeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
func compareNumber(a, b string) int {
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return strings.Compare(a, b)
}

func Decode(data []byte, assets []Asset, maxBytes int) (Manifest, error) {
	if maxBytes <= 0 || len(data) > maxBytes || !httpjson.ValidJSON(data) {
		return Manifest{}, fmt.Errorf("%w: size", ErrInvalid)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("%w: JSON", ErrInvalid)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Manifest{}, fmt.Errorf("%w: trailing data", ErrInvalid)
	}
	if m.Format != 1 || m.Features == nil {
		return Manifest{}, fmt.Errorf("%w: format or features", ErrInvalid)
	}
	names := map[string]int{}
	for _, a := range assets {
		names[a.Name]++
	}
	if names["feature-shop.json"] != 1 {
		return Manifest{}, fmt.Errorf("%w: manifest asset count", ErrInvalid)
	}
	pairs, used := map[string]bool{}, map[string]bool{}
	for _, f := range m.Features {
		if !ValidKey(f.Key) || !ValidVersion(f.Version) || !ValidDigest(f.SHA256) || !strings.HasSuffix(f.Asset, ".zip") || strings.ContainsAny(f.Asset, "/\\\x00") || names[f.Asset] != 1 {
			return Manifest{}, fmt.Errorf("%w: feature or asset", ErrInvalid)
		}
		pair := f.Key + "@" + f.Version
		if pairs[pair] || used[f.Asset] {
			return Manifest{}, fmt.Errorf("%w: duplicate feature or asset", ErrInvalid)
		}
		pairs[pair] = true
		used[f.Asset] = true
	}
	return m, nil
}
