package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
)

type memoryStore struct {
	contracts.RecordDataStore
	records  map[contracts.RecordKey]contracts.Record
	revision int64
}

func (m *memoryStore) MaxPageSize() int  { return 100 }
func (m *memoryStore) MaxBatchSize() int { return 100 }
func (m *memoryStore) Get(_ context.Context, k contracts.RecordKey) (contracts.Record, error) {
	r, ok := m.records[k]
	if !ok {
		return r, contracts.ErrRecordNotFound
	}
	return r, nil
}
func (m *memoryStore) Put(_ context.Context, k contracts.RecordKey, v contracts.RecordValue, rev int64) (contracts.Record, error) {
	var object map[string]json.RawMessage
	if json.Unmarshal(v.Payload, &object) != nil || object == nil {
		return contracts.Record{}, contracts.ErrRecordInvalid
	}
	old, ok := m.records[k]
	if (ok && old.Revision != rev) || (!ok && rev != 0) {
		return contracts.Record{}, contracts.ErrRecordConflict
	}
	m.revision++
	r := contracts.Record{Payload: v.Payload, PayloadVersion: v.PayloadVersion, IndexData: v.IndexData, Revision: m.revision}
	m.records[k] = r
	return r, nil
}
func (m *memoryStore) Batch(ctx context.Context, mut []contracts.RecordMutation) error {
	for _, op := range mut {
		r, ok := m.records[op.Key]
		if (ok && r.Revision != op.ExpectedRevision) || (!ok && op.ExpectedRevision != 0) {
			return contracts.ErrRecordConflict
		}
	}
	for _, op := range mut {
		if _, e := m.Put(ctx, op.Key, *op.Value, op.ExpectedRevision); e != nil {
			return e
		}
	}
	return nil
}

type access struct {
	contracts.CoreAccess
	denied bool
}

func (a access) RequireGroupLevel(context.Context, contracts.AuthorizationSubject, []string, contracts.AccessLevel) error {
	if a.denied {
		return contracts.ErrAccessForbidden
	}
	return nil
}
func service(t *testing.T) *Service {
	t.Helper()
	s, e := New(&memoryStore{records: map[contracts.RecordKey]contracts.Record{}}, access{})
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestCatalogOwnershipAndImmutableVersions(t *testing.T) {
	ctx := context.Background()
	s := service(t)
	subject := contracts.AuthorizationSubject{Credential: "test"}
	src, e := s.Register(ctx, subject, shop.SourceInput{Owner: "acme", Repository: "widgets", PollIntervalSeconds: 60}, "create")
	if e != nil {
		t.Fatal(e)
	}
	f := shopmanifest.AssetFeature{Feature: shopmanifest.Feature{Key: "ui.button", Version: "1.0.0", Asset: "button.zip", SHA256: strings.Repeat("a", 64)}, AssetID: 2, Size: 12}
	cat := shopmanifest.Catalog{Source: shopmanifest.Source{Owner: "acme", Repository: "widgets", RepositoryID: 10, InstallationID: 20}, Releases: []shopmanifest.Release{{ID: 1, Features: []shopmanifest.AssetFeature{f}}}}
	if e = s.RecordCatalog(ctx, src.ID, src.Revision, cat, "scan1"); e != nil {
		t.Fatal(e)
	}
	if e = s.RecordCatalog(ctx, src.ID, src.Revision, cat, "stale"); !errors.Is(e, shop.ErrConflict) {
		t.Fatal(e)
	}
	src, _ = s.Source(ctx, src.ID)
	cat.Releases[0].Features[0].SHA256 = strings.Repeat("b", 64)
	if e = s.RecordCatalog(ctx, src.ID, src.Revision, cat, "scan2"); e != nil {
		t.Fatal(e)
	}
	r, _, e := read[shop.Release](ctx, s, key("release", digest(src.ID+"/scan2/1")))
	if e != nil || r.Blocked["ui.button@1.0.0"] == "" {
		t.Fatalf("%+v %v", r, e)
	}
	src2, e := s.Register(ctx, subject, shop.SourceInput{Owner: "other", Repository: "widgets", PollIntervalSeconds: 60}, "create2")
	if e != nil {
		t.Fatal(e)
	}
	cat.Source.Owner = "other"
	cat.Source.RepositoryID = 11
	if e = s.RecordCatalog(ctx, src2.ID, src2.Revision, cat, "scan3"); e != nil {
		t.Fatal(e)
	}
	r, _, e = read[shop.Release](ctx, s, key("release", digest(src2.ID+"/scan3/1")))
	if e != nil || r.Blocked["ui.button@1.0.0"] == "" {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestPolicyAndAuthorization(t *testing.T) {
	ctx := context.Background()
	s := service(t)
	p := shop.Policy{Key: "ui.button", Enabled: true, Channel: "stable", MinInclusive: "1.0.0", MaxExclusive: "1.1.0"}
	candidates := []shopmanifest.AssetFeature{}
	for _, v := range []string{"1.0.1", "1.0.3", "1.0.4-rc.1", "1.1.0"} {
		candidates = append(candidates, shopmanifest.AssetFeature{Feature: shopmanifest.Feature{Key: p.Key, Version: v}})
	}
	f, ok := Eligible(p, "1.0.0", candidates)
	if !ok || f.Version != "1.0.3" {
		t.Fatal(f)
	}
	p.Channel = "prerelease"
	f, ok = Eligible(p, "1.0.0", candidates)
	if !ok || f.Version != "1.0.4-rc.1" {
		t.Fatal(f)
	}
	p.Enabled = false
	if _, ok = Eligible(p, "1.0.0", candidates); ok {
		t.Fatal("disabled policy")
	}
	saved, e := s.SetPolicy(ctx, contracts.AuthorizationSubject{Credential: "test"}, p, 0)
	if e != nil || saved.Revision == 0 {
		t.Fatal(e)
	}
	if _, e = s.SetPolicy(ctx, contracts.AuthorizationSubject{Credential: "test"}, p, 0); !errors.Is(e, shop.ErrConflict) {
		t.Fatal(e)
	}
	denied, _ := New(s.store, access{denied: true})
	if _, e = denied.Register(ctx, contracts.AuthorizationSubject{}, shop.SourceInput{}, ""); !errors.Is(e, contracts.ErrAccessForbidden) {
		t.Fatal(e)
	}
	b, _ := json.Marshal(saved)
	if !strings.Contains(string(b), `"revision":`) {
		t.Fatal(string(b))
	}
}

func TestTransferRevokesOldReleaseAndPreservesObservedDigest(t *testing.T) {
	ctx := context.Background()
	s := service(t)
	subject := contracts.AuthorizationSubject{Credential: "test"}
	register := func(owner, id string) shop.Source {
		src, err := s.Register(ctx, subject, shop.SourceInput{Owner: owner, Repository: "widgets", PollIntervalSeconds: 60}, id)
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	a, b := register("first", "first"), register("second", "second")
	feature := shopmanifest.AssetFeature{Feature: shopmanifest.Feature{Key: "button", Version: "1.0.0", Asset: "button.zip", SHA256: strings.Repeat("a", 64)}, AssetID: 2, Size: 10}
	catalog := func(src shop.Source, id int64, f shopmanifest.AssetFeature) shopmanifest.Catalog {
		return shopmanifest.Catalog{Source: shopmanifest.Source{Owner: src.GitHub.Owner, Repository: "widgets", RepositoryID: id, InstallationID: 20}, Releases: []shopmanifest.Release{{ID: 1, Features: []shopmanifest.AssetFeature{f}}}}
	}
	if err := s.RecordCatalog(ctx, a.ID, a.Revision, catalog(a, 10, feature), "a1"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCatalog(ctx, b.ID, b.Revision, catalog(b, 11, feature), "b1"); err != nil {
		t.Fatal(err)
	}
	_, rev, err := read[shop.Ownership](ctx, s, key("owner", "button"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Transfer(ctx, subject, "button", a.ID, b.ID, rev); err != nil {
		t.Fatal(err)
	}
	release, err := s.Release(ctx, a.ID, 1)
	if err != nil || release.Blocked["button@1.0.0"] == "" {
		t.Fatalf("old owner: %+v %v", release, err)
	}
	b, _ = s.Source(ctx, b.ID)
	feature.SHA256 = strings.Repeat("b", 64)
	if err = s.RecordCatalog(ctx, b.ID, b.Revision, catalog(b, 11, feature), "b2"); err != nil {
		t.Fatal(err)
	}
	release, err = s.Release(ctx, b.ID, 1)
	if err != nil || release.Blocked["button@1.0.0"] == "" {
		t.Fatalf("changed digest: %+v %v", release, err)
	}
}
