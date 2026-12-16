// Package application owns the Shop catalog and review state. External effects
// are performed by composition-owned Coordinator workflows.
package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
)

var (
	ErrInvalid     = errors.New("invalid shop request")
	ErrConflict    = errors.New("shop revision or ownership conflict")
	ErrNotFound    = errors.New("shop record not found")
	ErrUnavailable = errors.New("shop unavailable")
)

const namespace = "shop/catalog"

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

type Service struct {
	store  contracts.RecordDataStore
	access contracts.CoreAccess
}

func New(store contracts.RecordDataStore, access contracts.CoreAccess) (*Service, error) {
	if store == nil || access == nil || store.MaxPageSize() < 1 || store.MaxBatchSize() < 3 {
		return nil, ErrUnavailable
	}
	return &Service{store: store, access: access}, nil
}
func (s *Service) Authorize(ctx context.Context, subject contracts.AuthorizationSubject, write bool) error {
	level := contracts.AccessLevelRead
	if write {
		level = contracts.AccessLevelWrite
	}
	return s.access.RequireGroupLevel(ctx, subject, []string{"features"}, level)
}

func key(kind, id string) contracts.RecordKey {
	return contracts.RecordKey{Namespace: namespace, ScopeType: "global", ScopeID: "global", RecordKey: kind + "/" + id}
}
func digest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func value(kind, source string, v any) (contracts.RecordValue, error) {
	p, e := json.Marshal(v)
	if e != nil {
		return contracts.RecordValue{}, e
	}
	i, _ := json.Marshal(map[string]string{"record_type": kind, "source_id": source})
	return contracts.RecordValue{Payload: p, PayloadVersion: 1, IndexData: i}, nil
}
func read[T any](ctx context.Context, s *Service, k contracts.RecordKey) (T, int64, error) {
	var v T
	r, e := s.store.Get(ctx, k)
	if errors.Is(e, contracts.ErrRecordNotFound) {
		return v, 0, ErrNotFound
	}
	if e != nil {
		return v, 0, e
	}
	if r.PayloadVersion != 1 || json.Unmarshal(r.Payload, &v) != nil {
		return v, 0, ErrUnavailable
	}
	return v, r.Revision, nil
}
func put(ctx context.Context, s *Service, k contracts.RecordKey, v contracts.RecordValue, rev int64) (int64, error) {
	r, e := s.store.Put(ctx, k, v, rev)
	if errors.Is(e, contracts.ErrRecordConflict) {
		return 0, ErrConflict
	}
	return r.Revision, e
}
func mutation(k contracts.RecordKey, v contracts.RecordValue, rev int64) contracts.RecordMutation {
	return contracts.RecordMutation{Key: k, Value: &v, ExpectedRevision: rev}
}
func (s *Service) batch(ctx context.Context, m []contracts.RecordMutation) error {
	e := s.store.Batch(ctx, m)
	if errors.Is(e, contracts.ErrRecordConflict) {
		return ErrConflict
	}
	return e
}

// Register reserves a source for an idempotent request. Its GitHub identity is
// established only by RecordCatalog after the authenticated worker check.
func (s *Service) Register(ctx context.Context, subject contracts.AuthorizationSubject, in shop.SourceInput, idempotency string) (shop.Source, error) {
	if e := s.Authorize(ctx, subject, true); e != nil {
		return shop.Source{}, e
	}
	if !namePattern.MatchString(in.Owner) || !namePattern.MatchString(in.Repository) || in.PollIntervalSeconds < 60 || in.PollIntervalSeconds > 31536000 || len(idempotency) < 1 || len(idempotency) > 128 {
		return shop.Source{}, ErrInvalid
	}
	id := digest("source/" + idempotency)
	k := key("source", id)
	old, rev, e := read[shop.Source](ctx, s, k)
	if e == nil {
		if old.GitHub.Owner != in.Owner || old.GitHub.Repository != in.Repository || old.PollIntervalSeconds != in.PollIntervalSeconds {
			return shop.Source{}, ErrConflict
		}
		old.Revision = rev
		return old, nil
	}
	if !errors.Is(e, ErrNotFound) {
		return shop.Source{}, e
	}
	src := shop.Source{ID: id, GitHub: shopmanifest.Source{Owner: in.Owner, Repository: in.Repository}, Enabled: true, PollIntervalSeconds: in.PollIntervalSeconds, NextCheck: time.Now().UTC()}
	v, _ := value("source", id, src)
	src.Revision, e = put(ctx, s, k, v, 0)
	if errors.Is(e, ErrConflict) {
		return s.Register(ctx, subject, in, idempotency)
	}
	return src, e
}
func (s *Service) Source(ctx context.Context, id string) (shop.Source, error) {
	v, r, e := read[shop.Source](ctx, s, key("source", id))
	v.Revision = r
	return v, e
}
func (s *Service) SetEnabled(ctx context.Context, subject contracts.AuthorizationSubject, id string, rev int64, enabled bool) (shop.Source, error) {
	if e := s.Authorize(ctx, subject, true); e != nil {
		return shop.Source{}, e
	}
	v, e := s.Source(ctx, id)
	if e != nil {
		return v, e
	}
	if rev <= 0 || v.Revision != rev {
		return v, ErrConflict
	}
	v.Enabled = enabled
	if enabled {
		v.NextCheck = time.Now().UTC()
	}
	b, _ := value("source", id, v)
	v.Revision, e = put(ctx, s, key("source", id), b, rev)
	return v, e
}

func (s *Service) Transfer(ctx context.Context, subject contracts.AuthorizationSubject, feature, from, to string, expected int64) error {
	if err := s.Authorize(ctx, subject, true); err != nil {
		return err
	}
	if !shopmanifest.ValidKey(feature) || from == "" || to == "" || from == to || expected <= 0 {
		return ErrInvalid
	}
	if _, err := s.Source(ctx, to); err != nil {
		return err
	}
	owner, rev, err := read[shop.Ownership](ctx, s, key("owner", feature))
	if err != nil {
		return err
	}
	if owner.SourceID != from || rev != expected {
		return ErrConflict
	}
	owner.SourceID = to
	v, _ := value("owner", to, owner)
	audit, _ := value("transfer", to, map[string]any{"key": feature, "from": from, "to": to, "previous_revision": rev, "at": time.Now().UTC()})
	return s.batch(ctx, []contracts.RecordMutation{
		mutation(key("owner", feature), v, rev),
		mutation(key("transfer", digest(feature+"/"+fmt.Sprint(rev))), audit, 0),
	})
}

func (s *Service) Release(ctx context.Context, sourceID string, releaseID int64) (shop.Release, error) {
	src, err := s.Source(ctx, sourceID)
	if err != nil {
		return shop.Release{}, err
	}
	if !src.Enabled || src.ScanID == "" || releaseID <= 0 {
		return shop.Release{}, ErrConflict
	}
	rel, _, err := read[shop.Release](ctx, s, key("release", digest(sourceID+"/"+src.ScanID+"/"+fmt.Sprint(releaseID))))
	return rel, err
}

// Due uses the persisted schedule. The caller follows the cursor to avoid
// starving sources beyond the first page.
func (s *Service) Due(ctx context.Context, cursor string, limit int, now time.Time) ([]shop.Source, string, error) {
	raw, next, err := s.list(ctx, "source", "", cursor, limit)
	if err != nil {
		return nil, "", err
	}
	var due []shop.Source
	for _, b := range raw {
		var src shop.Source
		if json.Unmarshal(b, &src) != nil {
			return nil, "", ErrUnavailable
		}
		if src.Enabled && !src.NextCheck.After(now) {
			due = append(due, src)
		}
	}
	return due, next, nil
}

func (s *Service) CheckFailed(ctx context.Context, id string, expected int64, code string) error {
	if code == "" || len(code) > 64 {
		return ErrInvalid
	}
	src, err := s.Source(ctx, id)
	if err != nil {
		return err
	}
	if !src.Enabled || src.Revision != expected {
		return ErrConflict
	}
	src.LastError = code
	src.NextCheck = time.Now().UTC().Add(time.Duration(src.PollIntervalSeconds) * time.Second)
	v, _ := value("source", id, src)
	_, err = put(ctx, s, key("source", id), v, expected)
	return err
}

// RecordCatalog accepts only worker-verified identities. Every scan is pinned
// separately; readers see the new scan only after its complete CAS commit.
func (s *Service) RecordCatalog(ctx context.Context, id string, expected int64, c shopmanifest.Catalog, scanID string) error {
	src, e := s.Source(ctx, id)
	if e != nil {
		return e
	}
	if !src.Enabled || src.Revision != expected || scanID == "" || len(scanID) > 128 || c.Source.RepositoryID <= 0 || c.Source.InstallationID <= 0 || !namePattern.MatchString(c.Source.Owner) || !namePattern.MatchString(c.Source.Repository) {
		return ErrConflict
	}
	if src.GitHub.RepositoryID != 0 && (src.GitHub.RepositoryID != c.Source.RepositoryID || src.GitHub.InstallationID != c.Source.InstallationID) {
		return ErrConflict
	}
	if src.GitHub.RepositoryID == 0 {
		if !strings.EqualFold(src.GitHub.Owner, c.Source.Owner) || !strings.EqualFold(src.GitHub.Repository, c.Source.Repository) {
			return ErrConflict
		}
		rk := key("repository", fmt.Sprint(c.Source.RepositoryID))
		owner, _, err := read[string](ctx, s, rk)
		if err == nil && owner != id {
			return ErrConflict
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if errors.Is(err, ErrNotFound) {
			v, _ := value("repository", id, id)
			if _, err = put(ctx, s, rk, v, 0); err != nil {
				return err
			}
		}
	}
	seen := map[int64]bool{}
	for _, rel := range c.Releases {
		if rel.ID <= 0 || seen[rel.ID] {
			return ErrInvalid
		}
		seen[rel.ID] = true
		blocked := make(map[string]string)
		for _, f := range rel.Features {
			if !shopmanifest.ValidKey(f.Key) || !shopmanifest.ValidVersion(f.Version) || !shopmanifest.ValidDigest(f.SHA256) || f.AssetID <= 0 || f.Size <= 0 {
				return ErrInvalid
			}
			if e = s.observe(ctx, id, f); errors.Is(e, ErrConflict) {
				blocked[f.Key+"@"+f.Version] = "ownership_or_digest_conflict"
			} else if e != nil {
				return e
			}
		}
		r := shop.Release{SourceID: id, ScanID: scanID, Blocked: blocked, Release: rel}
		v, _ := value("release", id, r)
		k := key("release", digest(id+"/"+scanID+"/"+fmt.Sprint(rel.ID)))
		if _, e = put(ctx, s, k, v, 0); errors.Is(e, ErrConflict) {
			old, _, err := read[shop.Release](ctx, s, k)
			a, _ := json.Marshal(old)
			b, _ := json.Marshal(r)
			if err != nil || string(a) != string(b) {
				return ErrConflict
			}
		} else if e != nil {
			return e
		}
	}
	src.GitHub = c.Source
	src.ScanID = scanID
	src.LastError = ""
	src.NextCheck = time.Now().UTC().Add(time.Duration(src.PollIntervalSeconds) * time.Second)
	v, _ := value("source", id, src)
	_, e = put(ctx, s, key("source", id), v, expected)
	return e
}
func (s *Service) observe(ctx context.Context, id string, f shopmanifest.AssetFeature) error {
	ok := key("owner", f.Key)
	vk := key("version", digest(id+"/"+f.Key+"/"+f.Version))
	own, or, e := read[shop.Ownership](ctx, s, ok)
	if e == nil && own.SourceID != id {
		return ErrConflict
	}
	if e != nil && !errors.Is(e, ErrNotFound) {
		return e
	}
	obs, _, ve := read[shop.Observed](ctx, s, vk)
	if ve == nil && obs.SHA256 != f.SHA256 {
		return ErrConflict
	}
	if ve != nil && !errors.Is(ve, ErrNotFound) {
		return ve
	}
	var m []contracts.RecordMutation
	if or == 0 {
		v, _ := value("owner", id, shop.Ownership{Key: f.Key, SourceID: id})
		m = append(m, mutation(ok, v, 0))
	}
	if errors.Is(ve, ErrNotFound) {
		v, _ := value("version", id, shop.Observed{SourceID: id, Key: f.Key, Version: f.Version, SHA256: f.SHA256})
		m = append(m, mutation(vk, v, 0))
	}
	if len(m) == 0 {
		return nil
	}
	return s.batch(ctx, m)
}

// List returns a bounded page. The caller follows the opaque Core cursor.
func (s *Service) List(ctx context.Context, subject contracts.AuthorizationSubject, kind, source, cursor string, limit int) ([]json.RawMessage, string, error) {
	if e := s.Authorize(ctx, subject, false); e != nil {
		return nil, "", e
	}
	switch kind {
	case "source", "release", "owner", "version", "policy", "import", "proposal":
	default:
		return nil, "", ErrInvalid
	}
	return s.list(ctx, kind, source, cursor, limit)
}
func (s *Service) list(ctx context.Context, kind, source, cursor string, limit int) ([]json.RawMessage, string, error) {
	if limit < 1 || limit > s.store.MaxPageSize() {
		return nil, "", ErrInvalid
	}
	filters := []contracts.RecordSelector{{Field: "record_type", Operator: contracts.RecordSelectorEqual, Values: []any{kind}}}
	if source != "" {
		filters = append(filters, contracts.RecordSelector{Field: "source_id", Operator: contracts.RecordSelectorEqual, Values: []any{source}})
	}
	_, records, next, e := s.store.List(ctx, namespace, "global", "global", cursor, filters, limit)
	out := make([]json.RawMessage, 0, len(records))
	for _, r := range records {
		var obj map[string]json.RawMessage
		if json.Unmarshal(r.Payload, &obj) != nil || obj == nil {
			return nil, "", ErrUnavailable
		}
		obj["revision"], _ = json.Marshal(r.Revision)
		b, _ := json.Marshal(obj)
		out = append(out, b)
	}
	return out, next, e
}
func (s *Service) SetPolicy(ctx context.Context, subject contracts.AuthorizationSubject, p shop.Policy, expected int64) (shop.Policy, error) {
	if e := s.Authorize(ctx, subject, true); e != nil {
		return shop.Policy{}, e
	}
	if !shopmanifest.ValidKey(p.Key) || !shopmanifest.ValidVersion(p.MinInclusive) || !shopmanifest.ValidVersion(p.MaxExclusive) || (p.Channel != "stable" && p.Channel != "prerelease") {
		return shop.Policy{}, ErrInvalid
	}
	c, _ := shopmanifest.Compare(p.MinInclusive, p.MaxExclusive)
	if c >= 0 {
		return shop.Policy{}, ErrInvalid
	}
	k := key("policy", p.Key)
	p.Revision = 0
	v, _ := value("policy", "", p)
	r, e := put(ctx, s, k, v, expected)
	p.Revision = r
	return p, e
}
func Eligible(p shop.Policy, installed string, candidates []shopmanifest.AssetFeature) (shopmanifest.AssetFeature, bool) {
	var best shopmanifest.AssetFeature
	found := false
	if !p.Enabled || !shopmanifest.ValidVersion(installed) || !shopmanifest.ValidVersion(p.MinInclusive) || !shopmanifest.ValidVersion(p.MaxExclusive) || (p.Channel != "stable" && p.Channel != "prerelease") {
		return best, false
	}
	for _, f := range candidates {
		if f.Key != p.Key || !shopmanifest.ValidVersion(f.Version) || (p.Channel == "stable" && shopmanifest.Prerelease(f.Version)) {
			continue
		}
		newer, _ := shopmanifest.Compare(f.Version, installed)
		lo, _ := shopmanifest.Compare(f.Version, p.MinInclusive)
		hi, _ := shopmanifest.Compare(f.Version, p.MaxExclusive)
		if newer <= 0 || lo < 0 || hi >= 0 {
			continue
		}
		if !found {
			best = f
			found = true
			continue
		}
		c, _ := shopmanifest.Compare(f.Version, best.Version)
		if c > 0 {
			best = f
		}
	}
	return best, found
}
func ImportKey(source string, release int64, f shopmanifest.AssetFeature) string {
	return digest(fmt.Sprintf("%s/%d/%s/%s/%s", source, release, f.Key, f.Version, f.SHA256))
}
func (s *Service) SaveImport(ctx context.Context, item shop.ImportItem, expected int64) (shop.ImportItem, error) {
	if item.ID != ImportKey(item.SourceID, item.ReleaseID, item.Feature) || item.SourceID == "" || item.ReleaseID <= 0 {
		return shop.ImportItem{}, ErrInvalid
	}
	switch item.State {
	case "queued", "file_ready", "importing", "ready", "failed":
	default:
		return shop.ImportItem{}, ErrInvalid
	}
	k := key("import", item.ID)
	item.Revision = 0
	v, _ := value("import", item.SourceID, item)
	r, e := put(ctx, s, k, v, expected)
	item.Revision = r
	return item, e
}
func (s *Service) Import(ctx context.Context, id string) (shop.ImportItem, error) {
	v, r, e := read[shop.ImportItem](ctx, s, key("import", id))
	v.Revision = r
	return v, e
}
