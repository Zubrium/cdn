package composition

import (
	"encoding/json"
	"testing"

	contentapi "github.com/Zubrium/cdn/engines/content/presentation"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestSystemContentProjectionKeepsPageScopeAbsentAcrossJSON(t *testing.T) {
	models := []json.RawMessage{
		json.RawMessage(`{"formatVersion":1,"entities":[]}`),
		json.RawMessage(`{"formatVersion":1,"entities":[{"id":"d6f6bc4f-7d24-4e6e-8d9c-c80c72cfb6a1","key":"e2e_article","name":"E2E Article","cardinality":"many","fields":[{"id":"eb61e434-98a1-4f2c-a6d0-43a6e25de1cb","key":"title","name":"Title","type":"text"},{"id":"a070e7f2-b014-4f8c-8d77-079c8f3e16ae","key":"cover","name":"Private cover","type":"media"}]}]}`),
	}
	for _, dataModel := range models {
		model := contentapi.ContentModelProjection{Version: 1, ModelRevision: 1, DataModel: dataModel}
		model.Digest, _ = model.ComputeDigest()
		projection := contentapi.Projections{ContentModel: model, Locale: "en-US"}
		encoded, err := json.Marshal(encodeContentProjection(projection))
		if err != nil {
			t.Fatal(err)
		}
		var wire contracts.ContentProjection
		if err := json.Unmarshal(encoded, &wire); err != nil {
			t.Fatal(err)
		}
		decoded := decodeContentProjection(wire)
		if !decoded.VerifyScope("") {
			t.Fatalf("system projection acquired page scope or changed model digest across JSON round trip: %#v", decoded.Page)
		}
	}
}
