package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type partLookupData struct {
	ModuleData
	records     map[contracts.RecordKey]contracts.Record
	gets, lists int
	failure     error
}

func (d *partLookupData) Get(_ context.Context, key contracts.RecordKey) (contracts.Record, error) {
	d.gets++
	if d.failure != nil {
		return contracts.Record{}, d.failure
	}
	r, ok := d.records[key]
	if !ok {
		return contracts.Record{}, contracts.ErrRecordNotFound
	}
	return r, nil
}
func (d *partLookupData) MaxPageSize() int { return 100 }
func (d *partLookupData) List(_ context.Context, _, _, _, _ string, _ []contracts.RecordSelector, _ int) ([]contracts.RecordKey, []contracts.Record, string, error) {
	d.lists++
	if d.failure != nil {
		return nil, nil, "", d.failure
	}
	var keys []contracts.RecordKey
	var records []contracts.Record
	for key, r := range d.records {
		keys = append(keys, key)
		records = append(records, r)
	}
	return keys, records, "", nil
}

func TestPartsForUploadExactSingleKey(t *testing.T) {
	const id = "upload"
	part := storedPart{Number: 1, Size: 4, SHA256: strings.Repeat("a", 64), Stage: stageID(id, 1), State: "ready"}
	payload, err := json.Marshal(part)
	if err != nil {
		t.Fatal(err)
	}
	data := &partLookupData{records: map[contracts.RecordKey]contracts.Record{}}
	svc := &Service{data: data, cfg: Config{MaxParts: 10, MaxPartBytes: 10}}
	upload := storedUpload{ID: id, ExpectedParts: 1}
	parts, err := svc.partsForUpload(context.Background(), upload)
	if err != nil || len(parts) != 0 || data.gets != 1 || data.lists != 0 {
		t.Fatalf("missing: parts=%v err=%v gets=%d lists=%d", parts, err, data.gets, data.lists)
	}
	data.records[partDataKey(id, 1)] = contracts.Record{Payload: payload, PayloadVersion: 1}
	parts, err = svc.partsForUpload(context.Background(), upload)
	if err != nil || len(parts) != 1 || parts[0] != part || data.lists != 0 {
		t.Fatalf("present: parts=%v err=%v lists=%d", parts, err, data.lists)
	}
	data.records[partDataKey(id, 1)] = contracts.Record{Payload: []byte("{}"), PayloadVersion: 1}
	if _, err = svc.partsForUpload(context.Background(), upload); err == nil {
		t.Fatal("invalid record accepted")
	}
	data.failure = errors.New("storage unavailable")
	if _, err = svc.partsForUpload(context.Background(), upload); err == nil {
		t.Fatal("storage failure ignored")
	}
}

func TestPartsForUploadMultipartKeepsCompleteOrdering(t *testing.T) {
	const id = "upload"
	data := &partLookupData{records: map[contracts.RecordKey]contracts.Record{}}
	for _, number := range []int{2, 1} {
		part := storedPart{Number: number, Size: 4, SHA256: strings.Repeat("a", 64), Stage: stageID(id, number), State: "ready"}
		payload, err := json.Marshal(part)
		if err != nil {
			t.Fatal(err)
		}
		data.records[partDataKey(id, number)] = contracts.Record{Payload: payload, PayloadVersion: 1}
	}
	svc := &Service{data: data, cfg: Config{MaxParts: 10, MaxPartBytes: 10}}
	parts, err := svc.partsForUpload(context.Background(), storedUpload{ID: id, ExpectedParts: 2})
	if err != nil || len(parts) != 2 || parts[0].Number != 1 || parts[1].Number != 2 || data.lists != 1 || data.gets != 0 {
		t.Fatalf("parts=%v err=%v gets=%d lists=%d", parts, err, data.gets, data.lists)
	}
}
