package contracts

import (
	"encoding/json"
	"testing"
)

func TestContentModelProjectionDigestIgnoresJSONKeyOrder(t *testing.T) {
	original := json.RawMessage(`{"formatVersion":1,"entities":[{"id":"d6f6bc4f-7d24-4e6e-8d9c-c80c72cfb6a1","key":"e2e_article","name":"E2E Article","cardinality":"many","fields":[{"id":"eb61e434-98a1-4f2c-a6d0-43a6e25de1cb","key":"title","name":"Title","type":"text"}]}]}`)
	reordered := json.RawMessage(`{"entities":[{"fields":[{"type":"text","name":"Title","key":"title","id":"eb61e434-98a1-4f2c-a6d0-43a6e25de1cb"}],"cardinality":"many","name":"E2E Article","key":"e2e_article","id":"d6f6bc4f-7d24-4e6e-8d9c-c80c72cfb6a1"}],"formatVersion":1}`)

	projection := AdminContentModelProjection{Version: 1, ModelRevision: 1, DataModel: original}
	digest, err := projection.ComputeDigest()
	if err != nil {
		t.Fatal(err)
	}
	projection.Digest = digest
	projection.DataModel = reordered
	if !projection.VerifyDigest() {
		t.Fatal("equivalent model with reordered object keys failed digest verification")
	}
}
