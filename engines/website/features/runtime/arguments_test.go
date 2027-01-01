package runtime

import (
	"encoding/json"
	"testing"
)

func TestValidateArgumentsDoesNotApplyDefaults(t *testing.T) {
	var schema, valid, invalid map[string]any
	if json.Unmarshal([]byte(`{"type":"object","additionalProperties":false,"required":["title"],"properties":{"title":{"type":"string","minLength":2,"default":"fallback"}}}`), &schema) != nil ||
		json.Unmarshal([]byte(`{"title":"Hi"}`), &valid) != nil ||
		json.Unmarshal([]byte(`{}`), &invalid) != nil {
		t.Fatal("decode")
	}
	if err := ValidateArguments(schema, valid); err != nil {
		t.Fatal(err)
	}
	if ValidateArguments(schema, invalid) == nil || len(invalid) != 0 {
		t.Fatal("default applied or missing value accepted")
	}
	valid["unknown"] = true
	if ValidateArguments(schema, valid) == nil {
		t.Fatal("unknown argument accepted")
	}
	delete(valid, "unknown")
	valid["title"] = 1.0
	if ValidateArguments(schema, valid) == nil {
		t.Fatal("wrong type accepted")
	}
	schema["pattern"] = ".*"
	if ValidateArguments(schema, valid) == nil {
		t.Fatal("unsupported schema accepted")
	}
}
