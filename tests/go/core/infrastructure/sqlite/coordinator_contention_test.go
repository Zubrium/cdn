package sqlite

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	coordinator "github.com/Zubrium/cdn/core/application/coordination"
	corecoord "github.com/Zubrium/cdn/core/domain/coordination"
	"github.com/Zubrium/cdn/core/infrastructure/objectstore"
	"github.com/Zubrium/cdn/core/infrastructure/postgres"
	"github.com/Zubrium/cdn/core/infrastructure/sqlstore"
	"github.com/google/uuid"
	modernsqlite "modernc.org/sqlite"
)

// A short SQLite writer conflict must not kill the application while the
// Coordinator instance lease is still valid.
func TestCoordinatorSurvivesBriefSQLiteWriteContention(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(root, "core.db"), MaxConnections: 4, BusyTimeout: 40 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	store := postgres.CoordinatorStore{Pool: db.RelationalPool()}
	svc, err := coordinator.NewService(coordinator.ServiceConfig{
		Store: store, Fingerprint: strings.Repeat("a", 64), InstanceLease: 3 * time.Second, HeartbeatInterval: 100 * time.Millisecond,
		RetryBase: 10 * time.Millisecond, RetryMaximum: time.Second, MaxAttempts: 3, MaxWorkflowTasks: 10, MaxChildrenPerTask: 2, WorkflowRetention: time.Hour,
		TaskClasses: []string{"test.worker"},
		Pools: []coordinator.TaskPoolConfig{{ClassID: "test.worker", Enabled: true, Concurrency: 2, LeaseDuration: 3 * time.Second,
			TaskTimeout: time.Second, PollInterval: 20 * time.Millisecond,
			Executor: coordinator.OperationExecutorFunc(func(context.Context, coordinator.Task) (corecoord.TaskOutcome, error) {
				return corecoord.TaskOutcome{Result: []byte(`{"ok":true}`)}, nil
			}),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := svc.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	tx, err := db.SQL.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Activate(context.Background()); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	var failure error
	select {
	case failure = <-svc.Errors():
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if failure != nil {
		t.Fatalf("brief SQLite writer conflict caused a fatal Coordinator failure: %v", failure)
	}
	if !svc.Ready() {
		t.Fatal("Coordinator remained unavailable after the SQLite writer released its lock")
	}
}

func TestSQLiteCoordinatorClaimReportsWriterContention(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(root, "core.db"), MaxConnections: 4, BusyTimeout: 40 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	store := postgres.CoordinatorStore{Pool: db.RelationalPool()}
	owner := uuid.New()
	epoch, err := store.RegisterInstance(context.Background(), owner, strings.Repeat("a", 64), 3*time.Second, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Claim(context.Background(), owner, epoch, []string{"test.worker"}, 1, 3*time.Second, time.Hour)
	if rollbackErr := tx.Rollback(); rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	var sqliteErr *modernsqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code()&0xff != 5 {
		t.Fatalf("claim during locked writer = %v, want SQLITE_BUSY", err)
	}
	t.Logf("claim returned SQLite primary code %d (SQLITE_BUSY)", sqliteErr.Code()&0xff)
}

type observedCoordinatorStore struct {
	postgres.CoordinatorStore
	extendCalled                       chan struct{}
	completeCalled                     chan struct{}
	failCalled                         chan struct{}
	extendOnce, completeOnce, failOnce sync.Once
}

func (s *observedCoordinatorStore) Extend(ctx context.Context, taskID, owner uuid.UUID, epoch, token int64, lease time.Duration) error {
	s.extendOnce.Do(func() { close(s.extendCalled) })
	return s.CoordinatorStore.Extend(ctx, taskID, owner, epoch, token, lease)
}
func (s *observedCoordinatorStore) Complete(ctx context.Context, taskID, owner uuid.UUID, epoch, token int64, maxTasks, maxChildren int, retention time.Duration, outcome corecoord.TaskOutcome) error {
	s.completeOnce.Do(func() { close(s.completeCalled) })
	return s.CoordinatorStore.Complete(ctx, taskID, owner, epoch, token, maxTasks, maxChildren, retention, outcome)
}
func (s *observedCoordinatorStore) Fail(ctx context.Context, taskID, owner uuid.UUID, epoch, token int64, code string, retryable bool, delay, retention time.Duration) error {
	s.failOnce.Do(func() { close(s.failCalled) })
	return s.CoordinatorStore.Fail(ctx, taskID, owner, epoch, token, code, retryable, delay, retention)
}

func TestCoordinatorTasksRecoverFromBriefSQLiteContention(t *testing.T) {
	for _, stage := range []string{"lease", "complete", "fail"} {
		t.Run(stage, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			db, err := Open(context.Background(), Config{Path: filepath.Join(root, "core.db"), MaxConnections: 4, BusyTimeout: 40 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})
			store := &observedCoordinatorStore{CoordinatorStore: postgres.CoordinatorStore{Pool: db.RelationalPool()}, extendCalled: make(chan struct{}), completeCalled: make(chan struct{}), failCalled: make(chan struct{})}
			started, finish := make(chan struct{}), make(chan struct{})
			var finishOnce sync.Once
			t.Cleanup(func() { finishOnce.Do(func() { close(finish) }) })
			svc, err := coordinator.NewService(coordinator.ServiceConfig{Store: store, Fingerprint: strings.Repeat("a", 64), InstanceLease: 3 * time.Second, HeartbeatInterval: 100 * time.Millisecond,
				RetryBase: 10 * time.Millisecond, RetryMaximum: time.Second, MaxAttempts: 1, MaxWorkflowTasks: 10, MaxChildrenPerTask: 2, WorkflowRetention: time.Hour, TaskClasses: []string{"test.worker"},
				Pools: []coordinator.TaskPoolConfig{{ClassID: "test.worker", Enabled: true, Concurrency: 1, LeaseDuration: 3 * time.Second, TaskTimeout: 5 * time.Second, PollInterval: 20 * time.Millisecond,
					Executor: coordinator.OperationExecutorFunc(func(ctx context.Context, _ coordinator.Task) (corecoord.TaskOutcome, error) {
						close(started)
						select {
						case <-finish:
						case <-ctx.Done():
							return corecoord.TaskOutcome{}, ctx.Err()
						}
						if stage == "fail" {
							return corecoord.TaskOutcome{}, coordinator.NewTaskFailure("fixture_failed", false)
						}
						return corecoord.TaskOutcome{Result: []byte(`{"ok":true}`)}, nil
					}),
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err = svc.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := svc.Close(ctx); err != nil {
					t.Error(err)
				}
			})
			if err = svc.Activate(context.Background()); err != nil {
				t.Fatal(err)
			}
			client, err := svc.NewWorkflowClient("test.worker")
			if err != nil {
				t.Fatal(err)
			}
			request := coordinator.WorkflowStartRequest{OperationID: "run", ContractVersion: 1, IdempotencyKey: "contention-test", Payload: []byte(`{}`)}
			receipt, err := client.Start(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("task did not start")
			}
			tx, err := db.SQL.BeginTx(context.Background(), nil)
			if err != nil {
				t.Fatal(err)
			}
			released := false
			defer func() {
				if !released {
					_ = tx.Rollback()
				}
			}()
			var attempt <-chan struct{}
			switch stage {
			case "lease":
				attempt = store.extendCalled
			case "complete":
				attempt = store.completeCalled
				finishOnce.Do(func() { close(finish) })
			case "fail":
				attempt = store.failCalled
				finishOnce.Do(func() { close(finish) })
			}
			select {
			case <-attempt:
			case <-time.After(3 * time.Second):
				t.Fatal("target operation did not start")
			}
			var failure error
			select {
			case failure = <-svc.Errors():
			case <-time.After(180 * time.Millisecond):
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			released = true
			finishOnce.Do(func() { close(finish) })
			if failure != nil {
				t.Fatalf("%s during a brief SQLite writer lock caused a fatal error: %v", stage, failure)
			}
			expected := "succeeded"
			if stage == "fail" {
				expected = "failed"
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				workflow, getErr := client.Get(context.Background(), receipt.WorkflowID)
				if getErr != nil {
					if errors.Is(getErr, sqlstore.ErrBusy) && time.Now().Before(deadline) {
						time.Sleep(20 * time.Millisecond)
						continue
					}
					t.Fatalf("read workflow: %v", getErr)
				}
				if workflow.State == expected {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("workflow remained in %s, expected %s", workflow.State, expected)
				}
				time.Sleep(20 * time.Millisecond)
			}
			replay, err := client.Start(context.Background(), request)
			if err != nil || replay.Created || replay.WorkflowID != receipt.WorkflowID {
				t.Fatalf("idempotent replay=%+v err=%v", replay, err)
			}
		})
	}
}

type sqliteCoordinatorComponent struct{ service *coordinator.Service }

func (c sqliteCoordinatorComponent) Start(ctx context.Context) error { return c.service.Start(ctx) }
func (c sqliteCoordinatorComponent) Ready(ctx context.Context) error {
	return c.service.CheckStartup(ctx)
}
func (c sqliteCoordinatorComponent) Stop(ctx context.Context) error { return c.service.Close(ctx) }
func (c sqliteCoordinatorComponent) ActivateAfterComponents(ctx context.Context) error {
	return c.service.Activate(ctx)
}
func (c sqliteCoordinatorComponent) Errors() <-chan error { return c.service.Errors() }

func TestSQLiteOutageFailsClosedAndWorkflowSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	objectDir := filepath.Join(root, "objects")
	if err := os.Mkdir(objectDir, 0700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(root, "core.db")
	cfg := Config{Path: dbPath, MaxConnections: 4, BusyTimeout: 40 * time.Millisecond}
	db, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := objectstore.NewFS(objectDir)
	if err != nil {
		t.Fatal(err)
	}
	const key = "64bc4052-7921-4f2c-85b6-6a6b0c765704"
	const object = "disposable-video-bytes"
	if err := fs.Put(context.Background(), key, strings.NewReader(object), int64(len(object)), "video/mp4"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Close(); err != nil {
		t.Fatal(err)
	}
	serviceFor := func(db *Database) *coordinator.Service {
		svc, err := coordinator.NewService(coordinator.ServiceConfig{Store: postgres.CoordinatorStore{Pool: db.RelationalPool()}, Fingerprint: strings.Repeat("a", 64), InstanceLease: 3 * time.Second, HeartbeatInterval: 100 * time.Millisecond,
			RetryBase: time.Second, RetryMaximum: time.Second, MaxAttempts: 1, MaxWorkflowTasks: 10, WorkflowRetention: time.Hour, TaskClasses: []string{"test.worker"}})
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	svc := serviceFor(db)
	registry := coordinator.NewRuntimeRegistry()
	if err := registry.Register(coordinator.RuntimeComponent{ID: "core", New: func(context.Context) (coordinator.ManagedComponent, error) {
		return sqliteCoordinatorComponent{svc}, nil
	}}); err != nil {
		t.Fatal(err)
	}
	runtime, err := coordinator.Compose(context.Background(), coordinator.BuildPlan{Components: []string{"core"}}, registry, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client, err := svc.NewWorkflowClient("test.worker")
	if err != nil {
		t.Fatal(err)
	}
	request := coordinator.WorkflowStartRequest{OperationID: "run", ContractVersion: 1, IdempotencyKey: "restart-test", Payload: []byte(`{"upload":"fixture"}`)}
	receipt, err := client.Start(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var failure error
	select {
	case failure = <-runtime.Failures():
	case <-time.After(5 * time.Second):
		t.Fatal("continued reporting healthy despite lost storage lease")
	}
	if failure == nil || !strings.Contains(failure.Error(), "instance heartbeat") || !strings.Contains(failure.Error(), "storage busy") {
		t.Fatalf("unexpected safe fatal diagnostic: %v", failure)
	}
	if runtime.Ready() {
		t.Fatal("runtime remained ready after persistent SQLite outage")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = OpenExisting(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	restarted := serviceFor(db)
	if err := restarted.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := restarted.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if err := restarted.Activate(context.Background()); err != nil {
		t.Fatal(err)
	}
	restartedClient, err := restarted.NewWorkflowClient("test.worker")
	if err != nil {
		t.Fatal(err)
	}
	replay, err := restartedClient.Start(context.Background(), request)
	if err != nil || replay.Created || replay.WorkflowID != receipt.WorkflowID {
		t.Fatalf("replay after restart=%+v err=%v", replay, err)
	}
	workflow, err := restartedClient.Get(context.Background(), receipt.WorkflowID)
	if err != nil || workflow.State != "queued" {
		t.Fatalf("persisted workflow=%+v err=%v", workflow, err)
	}
	fs, err = objectstore.NewFS(objectDir)
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	reader, err := fs.Read(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if closeErr := reader.Close(); err != nil || closeErr != nil || string(data) != object {
		t.Fatalf("persisted object content=%q read=%v close=%v", data, err, closeErr)
	}
}

func TestSQLiteCoordinatorRenewRespectsDeadlineWhenWriterIsBusy(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(root, "core.db"), MaxConnections: 3, BusyTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	store := postgres.CoordinatorStore{Pool: db.RelationalPool()}
	owner := uuid.New()
	epoch, err := store.RegisterInstance(context.Background(), owner, strings.Repeat("a", 64), 3*time.Second, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err = store.RenewInstance(ctx, owner, epoch, 3*time.Second)
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("renew ignored 50ms deadline and blocked for %s: %v", elapsed, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("renew returned %v, want deadline exceeded", err)
	}
}

func TestCoordinatorHeartbeatSurvivesSQLiteLockLongerThanRequestDeadline(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(root, "core.db"), MaxConnections: 3, BusyTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	svc, err := coordinator.NewService(coordinator.ServiceConfig{Store: postgres.CoordinatorStore{Pool: db.RelationalPool()}, Fingerprint: strings.Repeat("a", 64), InstanceLease: 3 * time.Second, HeartbeatInterval: 100 * time.Millisecond,
		RetryBase: time.Second, RetryMaximum: time.Second, MaxAttempts: 1, MaxWorkflowTasks: 1, WorkflowRetention: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := svc.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if err := svc.Activate(context.Background()); err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var failure error
	select {
	case failure = <-svc.Errors():
	case <-time.After(350 * time.Millisecond):
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if failure != nil {
		t.Fatalf("brief SQLite writer lock caused heartbeat failure: %v", failure)
	}
	if !svc.Ready() {
		t.Fatal("Coordinator not ready after temporary contention")
	}
}

func TestCoordinatorCancelsTaskWhenSQLiteLockOutlivesItsLease(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), Config{Path: filepath.Join(root, "core.db"), MaxConnections: 4, BusyTimeout: 40 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	started, canceled := make(chan struct{}), make(chan struct{})
	svc, err := coordinator.NewService(coordinator.ServiceConfig{Store: postgres.CoordinatorStore{Pool: db.RelationalPool()}, Fingerprint: strings.Repeat("a", 64), InstanceLease: 6 * time.Second, HeartbeatInterval: 100 * time.Millisecond,
		RetryBase: time.Second, RetryMaximum: time.Second, MaxAttempts: 1, MaxWorkflowTasks: 1, WorkflowRetention: time.Hour, TaskClasses: []string{"test.worker"},
		Pools: []coordinator.TaskPoolConfig{{ClassID: "test.worker", Enabled: true, Concurrency: 1, LeaseDuration: 3 * time.Second, TaskTimeout: 10 * time.Second, PollInterval: 20 * time.Millisecond,
			Executor: coordinator.OperationExecutorFunc(func(ctx context.Context, _ coordinator.Task) (corecoord.TaskOutcome, error) {
				close(started)
				<-ctx.Done()
				close(canceled)
				return corecoord.TaskOutcome{}, ctx.Err()
			})}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := svc.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	if err := svc.Activate(context.Background()); err != nil {
		t.Fatal(err)
	}
	client, err := svc.NewWorkflowClient("test.worker")
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Start(context.Background(), coordinator.WorkflowStartRequest{OperationID: "run", ContractVersion: 1, IdempotencyKey: "lease-expiry-test", Payload: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("task did not start")
	}
	tx, err := db.SQL.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	select {
	case <-canceled:
	case <-time.After(4 * time.Second):
		t.Fatal("handler continued past its unrenewed lease")
	}
	var failure error
	select {
	case failure = <-svc.Errors():
	case <-time.After(time.Second):
		t.Fatal("expired task lease was not reported")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if failure == nil || !strings.Contains(failure.Error(), "task lease renewal") || !strings.Contains(failure.Error(), "storage busy") {
		t.Fatalf("unexpected fatal diagnostic: %v", failure)
	}
}
