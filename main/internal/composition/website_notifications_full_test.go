//go:build full && !devfixtures && !router

package composition

import (
	"context"
	"encoding/json"
	"testing"

	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestFeatureImportFinalizerUsesExplicitCorrelationID(t *testing.T) {
	jobID := "11111111-1111-4111-8111-111111111111"
	var received contracts.OperationTask
	handler := withFeatureImportFinalize(func(_ context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
		received = task
		return contracts.OperationOutcome{Result: json.RawMessage(`{"ready":true}`)}, nil
	}, 4)
	task := contracts.OperationTask{
		TaskID: "task-1", WorkflowID: "workflow-1", IdempotencyKey: "opaque-coordinator-key",
		Payload: json.RawMessage(`{"source_file_id":"source-1","correlation_id":"` + jobID + `"}`),
	}

	outcome, err := handler(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if string(received.Payload) != string(task.Payload) {
		t.Fatalf("archive handler payload changed: %s", received.Payload)
	}
	if len(outcome.Children) != 1 {
		t.Fatalf("finalizer children = %d, want 1", len(outcome.Children))
	}
	child := outcome.Children[0]
	if child.OperationID != websiteworkflow.FeatureImportFinalizeOperationID || child.Version != websiteworkflow.FeatureImportFinalizeVersion {
		t.Fatalf("finalizer identity = %s/v%d", child.OperationID, child.Version)
	}
	var payload websiteworkflow.FeatureImportFinalizePayload
	if err := json.Unmarshal(child.Payload, &payload); err != nil || payload.JobID != jobID {
		t.Fatalf("finalizer payload = %#v, err=%v", payload, err)
	}
}
