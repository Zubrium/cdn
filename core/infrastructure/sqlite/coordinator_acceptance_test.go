package sqlite

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Zubrium/cdn/core/domain/coordination"
	"github.com/Zubrium/cdn/core/infrastructure/postgres"
	"github.com/google/uuid"
)

func TestSQLiteCoordinatorLeaseClaimCompleteRecoveryAcceptance(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(dir, "coordinator.db"), MaxConnections: 4, BusyTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	pool := db.RelationalPool()
	ctx := context.Background()
	owner := uuid.New()
	fingerprint := fmt.Sprintf("%064x", 42)
	retention := time.Hour
	epoch, err := postgres.RegisterCoordinatorInstance(ctx, pool, owner, fingerprint, time.Minute, retention)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"request":"smoke"}`)
	inputHash := sha256.Sum256([]byte("operation.test\x001\x00" + string(payload)))
	workflowID, rootID := uuid.New(), uuid.New()
	request := coordination.WorkflowRequest{
		ID: workflowID, Owner: owner, OwnerClassID: "worker.test", IdempotencyKey: "sqlite-coordinator-smoke",
		InputHash: inputHash[:], ConfigEpoch: epoch, Retention: retention,
		Root: coordination.TaskRequest{ID: rootID, Kind: coordination.TaskKindOperation,
			Operation: &coordination.OperationRef{ClassID: "worker.test", ID: "operation.test", Version: 1},
			Payload:   payload, MaxAttempts: 3},
	}
	workflow, created, err := postgres.StartCoordinatorWorkflow(ctx, pool, request)
	if err != nil {
		_ = db.Close()
		t.Fatalf("start workflow: %v", err)
	}
	if !created || workflow.State != "queued" {
		_ = db.Close()
		t.Fatalf("created=%v workflow=%+v", created, workflow)
	}
	replayed, created, err := postgres.StartCoordinatorWorkflow(ctx, pool, request)
	if err != nil || created || replayed.ID != workflowID {
		_ = db.Close()
		t.Fatalf("idempotent workflow replay=%+v created=%v err=%v", replayed, created, err)
	}
	const claimers = 8
	var wait sync.WaitGroup
	results := make(chan []postgres.Task, claimers)
	errorsFound := make(chan error, claimers)
	for i := 0; i < claimers; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			claimed, err := postgres.ClaimTasks(ctx, pool, owner, epoch, []string{"worker.test"}, 4, time.Minute, retention)
			if err != nil {
				errorsFound <- err
				return
			}
			results <- claimed
		}()
	}
	wait.Wait()
	close(results)
	close(errorsFound)
	var claimed []postgres.Task
	for err := range errorsFound {
		_ = db.Close()
		t.Fatalf("concurrent task claim: %v", err)
	}
	for batch := range results {
		claimed = append(claimed, batch...)
	}
	if len(claimed) != 1 || claimed[0].ID != rootID || claimed[0].Attempts != 1 || claimed[0].FencingToken != 1 {
		_ = db.Close()
		t.Fatalf("claimed tasks=%+v", claimed)
	}
	if err := postgres.CompleteCoordinatorTask(ctx, pool, rootID, owner, epoch, claimed[0].FencingToken,
		10, 4, retention, coordination.TaskOutcome{Result: []byte(`{"done":true}`)}); err != nil {
		_ = db.Close()
		t.Fatalf("complete workflow task: %v", err)
	}
	resolved, err := postgres.GetCoordinatorWorkflow(ctx, pool, "worker.test", owner, epoch, workflowID)
	if err != nil {
		_ = db.Close()
		t.Fatalf("read completed workflow: %v", err)
	}
	if resolved.State != "succeeded" || string(resolved.Result) != `{"done":true}` {
		_ = db.Close()
		t.Fatalf("completed workflow=%+v", resolved)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Close performs the offline WAL checkpoint; reopening proves the durable
	// workflow result survives a process restart and an empty pending WAL.
	reopened, err := Open(ctx, Config{Path: filepath.Join(dir, "coordinator.db"), MaxConnections: 4, BusyTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	}()
	var state string
	var result string
	if err := reopened.SQL.QueryRow(`SELECT state,result FROM coordination_workflows WHERE workflow_id=?`, workflowID.String()).Scan(&state, &result); err != nil {
		t.Fatal(err)
	}
	if state != "succeeded" || result != `{"done":true}` {
		t.Fatalf("recovered workflow state=%q result=%q", state, result)
	}
	if _, err := reopened.SQL.Exec(`UPDATE coordination_workflows SET expires_at=core_now() WHERE workflow_id=?`, workflowID.String()); err != nil {
		t.Fatal(err)
	}
	deleted, err := postgres.PruneCoordinatorWorkflows(ctx, reopened.RelationalPool(), 10)
	if err != nil || deleted != 1 {
		t.Fatalf("pruned workflows=%d err=%v", deleted, err)
	}
}
