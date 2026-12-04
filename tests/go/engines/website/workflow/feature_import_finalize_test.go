package workflow_test

import (
	"encoding/json"
	"errors"
	"testing"

	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
)

func TestFeatureImportFinalizeChildUsesServerIdempotencyIdentity(t *testing.T) {
	jobID := "11111111-1111-4111-8111-111111111111"
	child, err := websiteworkflow.NewFeatureImportFinalizeChild(jobID, 4)
	if err != nil {
		t.Fatal(err)
	}
	if child.OperationID != websiteworkflow.FeatureImportFinalizeOperationID || child.Version != websiteworkflow.FeatureImportFinalizeVersion ||
		child.EmissionKey != "feature-import:finalize:"+jobID || child.MaxAttempts != 4 {
		t.Fatalf("unexpected finalizer child: %+v", child)
	}
	var payload websiteworkflow.FeatureImportFinalizePayload
	if err := json.Unmarshal(child.Payload, &payload); err != nil || payload.JobID != jobID {
		t.Fatalf("finalizer payload = %#v, err=%v", payload, err)
	}
}

func TestFeatureImportFinalizeChildRejectsUntrustedOrInvalidIdentity(t *testing.T) {
	for _, key := range []string{"not-a-uuid", ""} {
		if _, err := websiteworkflow.NewFeatureImportFinalizeChild(key, 3); !errors.Is(err, websiteworkflow.ErrInvalidPayload) {
			t.Errorf("key %q error = %v, want invalid payload", key, err)
		}
	}
	if _, err := websiteworkflow.NewFeatureImportFinalizeChild("feature-import/11111111-1111-4111-8111-111111111111", 0); !errors.Is(err, websiteworkflow.ErrInvalidPayload) {
		t.Errorf("invalid retry limit error = %v", err)
	}
}
