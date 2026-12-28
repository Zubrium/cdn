package contracts

import (
	"encoding/json"
	"testing"
)

func TestRecordProjectionTransport(t *testing.T) {
	for _, input := range []string{"", "null", "{}", `{"tag":"blue"}`} {
		value := RecordValue{Payload: []byte(`{"a":1}`), PayloadVersion: 1, IndexData: json.RawMessage(input)}
		raw, err := json.Marshal(RecordPutRequest{Value: value})
		if err != nil {
			t.Fatal(err)
		}
		var decoded RecordPutRequest
		if err = json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if got := string(decoded.Value.IndexData); got != input {
			t.Fatalf("projection %q became %q", input, got)
		}
	}
}
