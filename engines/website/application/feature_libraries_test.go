package application

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

type libraryTestStore struct{ *shellTestStore }

func (s *libraryTestStore) List(_ context.Context, _, _, _, _ string, selectors []recorddata.RecordSelector, _ int) ([]recorddata.RecordKey, []recorddata.Record, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []recorddata.RecordKey
	for key, record := range s.records {
		var index struct {
			Type string `json:"record_type"`
		}
		wanted := ""
		if len(selectors) > 0 && len(selectors[0].Values) > 0 {
			wanted, _ = selectors[0].Values[0].(string)
		}
		if json.Unmarshal(record.IndexData, &index) == nil && index.Type == wanted {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, _ := json.Marshal(keys[i])
		b, _ := json.Marshal(keys[j])
		return string(a) < string(b)
	})
	records := make([]recorddata.Record, 0, len(keys))
	for _, key := range keys {
		records = append(records, s.records[key])
	}
	return keys, records, "", nil
}

func TestFeaturePagePinsDeclaredLibrary(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	service.store = &libraryTestStore{store}
	doc := seedTreeDocument(t, store)
	key := websiterepo.FeatureVersionKey(doc.Key, doc.Version)
	record := store.records[key]
	var build featureVersionRecord
	if json.Unmarshal(record.Payload, &build) != nil {
		t.Fatal("decode document")
	}
	build.Manifest = []byte(strings.Replace(string(build.Manifest), `"exports":[]`, `"exports":[],"dependencies":[{"key":"buttons","range":"^1.0.0","api_version":"v1"}]`, 1))
	record.Payload, _ = json.Marshal(build)
	store.records[key] = record
	lib := wire.Pin{Key: "buttons", Version: "1.2.0", Digest: strings.Repeat("b", 64)}
	build = featureVersionRecord{RecordType: "feature_version", FeatureID: lib.Key, Version: lib.Version,
		Manifest:  []byte(`{"formatVersion":3,"key":"buttons","name":"Buttons","version":"1.2.0","engineApi":"website-runtime-api/v2","slots":[],"composition":{"ui":false,"document":false,"modes":[],"slots":[],"library_api":"v1","exports":["button"]},"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`),
		FileSetID: "11111111-1111-4111-8111-111111111111", Files: map[string]string{"entry.mjs": "22222222-2222-4222-8222-222222222222"},
		Digest: lib.Digest, ArtifactSize: 100, State: importStateReady, CreatedAt: time.Now().UTC()}
	payload, _ := json.Marshal(build)
	index, _ := json.Marshal(map[string]string{"record_type": "feature_version", "feature_id": lib.Key, "version": lib.Version, "state": importStateReady})
	store.records[websiterepo.FeatureVersionKey(lib.Key, lib.Version)] = recorddata.Record{Payload: payload, IndexData: index, PayloadVersion: importPayloadVersion, Revision: 1}
	config := wire.PageConfig{FormatVersion: 4, Tree: wire.Tree{Placements: []wire.Placement{{ID: "root", Feature: doc, Mode: wire.Prerender, Policy: wire.Policy{InsertSlots: []string{}, ArgumentPaths: []string{}, BindingPaths: []string{}}, Arguments: json.RawMessage(`{}`), Bindings: json.RawMessage(`{}`)}}}}
	config.Page.Name = "Base"
	page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{Name: "Base", FeatureConfig: &config, IdempotencyKey: "library-create-0001"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, _, err := service.snapshotInPage(ctx, page.ID, page.LatestSnapshotID)
	if err != nil {
		t.Fatal(err)
	}
	saved, ok, err := decodeFeaturePage(snapshot.Payload.Config)
	if err != nil || !ok || len(saved.DependencyLock) != 1 || saved.DependencyLock[0].Digest != lib.Digest {
		t.Fatalf("lock = %+v, %v", saved.DependencyLock, err)
	}
	if err := validatePinnedFeatureLibraries(ctx, service.store, saved); err != nil {
		t.Fatal(err)
	}
	saved.DependencyLock[0].Digest = strings.Repeat("c", 64)
	if validatePinnedFeatureLibraries(ctx, service.store, saved) == nil {
		t.Fatal("accepted changed library digest")
	}
}
