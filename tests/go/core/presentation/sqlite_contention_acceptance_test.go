package presentation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zubrium/cdn/core/domain/access"
	corecoord "github.com/Zubrium/cdn/core/domain/coordination"
	"github.com/Zubrium/cdn/core/infrastructure/sqlstore"
	"github.com/google/uuid"
)

// Synthetic bytes and a private temporary SQLite+FS store exercise concurrent
// file writes while Coordinator pools poll, then verify idempotency on restart.
func TestSQLiteFilesystemConcurrentUploadsAndWorkflowRestart(t *testing.T) {
	root := t.TempDir()
	dbDir, objectDir := filepath.Join(root, "database"), filepath.Join(root, "objects")
	for _, dir := range []string{dbDir, objectDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := contentionStorageRuntimeConfig(filepath.Join(dbDir, "core.db"), ObjectStoreConfig{Type: "fs", Directory: objectDir})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	runtime, secret, err := Start(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			if err := runtime.Close(); err != nil {
				t.Error(err)
			}
		}
	}()
	session, err := runtime.Authenticate(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"coordinator", "worker.test"} {
		if err := runtime.Registry.Register(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := runtime.StartCoordinator(ctx, CoordinatorRuntimeConfig{Fingerprint: strings.Repeat("d", 64), InstanceLease: 15 * time.Second, HeartbeatInterval: 250 * time.Millisecond,
		RetryBase: 20 * time.Millisecond, RetryMaximum: time.Second, MaxAttempts: 3, MaxWorkflowTasks: 10, MaxChildrenPerTask: 2, WorkflowRetention: time.Hour, ShutdownTimeout: 5 * time.Second,
		TaskClasses: []string{"worker.test"}, Pools: []TaskPoolConfig{{ClassID: "worker.test", Enabled: true, Concurrency: 3, LeaseDuration: 9 * time.Second, TaskTimeout: 15 * time.Second, PollInterval: 20 * time.Millisecond,
			Executor: OperationExecutorFunc(func(context.Context, Task) (TaskOutcome, error) {
				return TaskOutcome{Result: []byte(`{"ok":true}`)}, nil
			})}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ActivateCoordinator(ctx); err != nil {
		t.Fatal(err)
	}
	client, err := runtime.NewWorkflowClient("worker.test")
	if err != nil {
		t.Fatal(err)
	}
	type upload struct{ key, body, hash, id string }
	uploads := make([]upload, 6)
	for i := range uploads {
		uploads[i].key = uuid.NewString()
		uploads[i].body = strings.Repeat(fmt.Sprintf("video-%d-", i), 8192)
		sum := sha256.Sum256([]byte(uploads[i].body))
		uploads[i].hash = hex.EncodeToString(sum[:])
	}
	errs := make(chan error, len(uploads)+6)
	var wg sync.WaitGroup
	for i := range uploads {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			u := &uploads[i]
			id, err := retryTestStorageBusy(ctx, func() (string, error) {
				return runtime.CreateFileVerified(ctx, session, u.key, []string{"content"}, nil, "video/mp4", int64(len(u.body)), u.hash, strings.NewReader(u.body))
			})
			if err != nil {
				errs <- fmt.Errorf("synthetic upload %d: %w", i, err)
				return
			}
			u.id = id
		}(i)
	}
	receipts := make([]WorkflowReceipt, 6)
	for i := range receipts {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			receipt, err := retryTestStorageBusy(ctx, func() (WorkflowReceipt, error) {
				return client.Start(ctx, WorkflowStartRequest{OperationID: "run", ContractVersion: 1, IdempotencyKey: fmt.Sprintf("upload-workflow-%d", i), Payload: []byte(`{}`)})
			})
			if err != nil {
				errs <- fmt.Errorf("workflow %d: %w", i, err)
				return
			}
			receipts[i] = receipt
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if t.Failed() {
		return
	}
	for _, receipt := range receipts {
		for {
			workflow, err := client.Get(ctx, receipt.WorkflowID)
			if err != nil {
				t.Fatal(err)
			}
			if workflow.State == "succeeded" {
				break
			}
			if workflow.State == "failed" || workflow.State == "canceled" {
				t.Fatalf("workflow %s reached terminal state %s", receipt.WorkflowID, workflow.State)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	select {
	case failure := <-runtime.CoordinatorErrors():
		t.Fatalf("Coordinator failed during concurrent uploads: %v", failure)
	default:
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true
	config.BootstrapSecret = secret
	restarted, _, err := Start(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	session, err = restarted.Authenticate(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	for i, u := range uploads {
		id, err := restarted.CreateFileVerified(ctx, session, u.key, []string{"content"}, nil, "video/mp4", int64(len(u.body)), u.hash, strings.NewReader(u.body))
		if err != nil || id != u.id {
			t.Fatalf("upload %d retry id=%s original=%s err=%v", i, id, u.id, err)
		}
		reader, _, err := restarted.ReadFile(ctx, session, id)
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		closeErr := reader.Close()
		if err != nil || closeErr != nil || string(content) != u.body {
			t.Fatalf("upload %d changed after restart: read=%v close=%v", i, err, closeErr)
		}
	}
}

func contentionStorageRuntimeConfig(databasePath string, objectStore ObjectStoreConfig) RuntimeConfig {
	return RuntimeConfig{
		Database:    DatabaseConfig{Type: DatabaseTypeSQLite, SQLitePath: databasePath, SQLiteBusyTimeout: 40 * time.Millisecond, MaxConnections: 8},
		ObjectStore: objectStore, AccessGroups: map[string]access.Level{"content": access.LevelWrite},
		CacheMaxBytes: 1 << 20, CacheTTL: time.Minute,
		MaxMetadataBytes: 1 << 16, MaxObjectBytes: 1 << 20, MaxCachedObjectBytes: 512,
		MaintenanceInterval: time.Hour, MaintenanceTimeout: time.Second, PendingTTL: time.Hour, MaintenanceBatchSize: 10,
		SessionIdleTTL: time.Hour, SessionAbsoluteTTL: 24 * time.Hour,
		ModuleData: ModuleDataLimits{MaxPayloadBytes: 1 << 20, MaxIndexBytes: 1 << 16, MaxBatchBytes: 8 << 20, MaxPageBytes: 2 << 20,
			MaxSelectors: 16, MaxSelectorValues: 64, MaxPageSize: 100, MaxBatchOperations: 64},
	}
}

// Requests retain their idempotency key and use a fresh body on each attempt.
// Only explicit SQLite contention is retried, within the test deadline.
func retryTestStorageBusy[T any](ctx context.Context, call func() (T, error)) (T, error) {
	for {
		value, err := call()
		if !errors.Is(err, sqlstore.ErrBusy) && !errors.Is(err, corecoord.ErrStoreBusy) {
			return value, err
		}
		select {
		case <-ctx.Done():
			return value, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}
