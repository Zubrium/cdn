package coordinator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	corecoord "github.com/Zubrium/cdn/core/domain/coordination"
	"github.com/google/uuid"
)

// Only the lifecycle and claim operations are used by these tests.
type diagnosticStore struct{ ServiceStore }

func (*diagnosticStore) RegisterInstance(context.Context, uuid.UUID, string, time.Duration, time.Duration) (int64, error) {
	return 1, nil
}
func (*diagnosticStore) RenewInstance(context.Context, uuid.UUID, int64, time.Duration) error {
	return nil
}
func (*diagnosticStore) ReleaseInstance(context.Context, uuid.UUID, int64) error { return nil }
func (*diagnosticStore) Claim(context.Context, uuid.UUID, int64, []string, int, time.Duration, time.Duration) ([]Task, error) {
	return nil, nil
}

type diagnosticInstanceStore struct {
	*diagnosticStore
	trigger chan struct{}
}

func (s *diagnosticInstanceStore) RenewInstance(ctx context.Context, id uuid.UUID, epoch int64, lease time.Duration) error {
	select {
	case <-s.trigger:
		return fmt.Errorf("%w: password=must-not-be-logged", context.DeadlineExceeded)
	default:
		return s.diagnosticStore.RenewInstance(ctx, id, epoch, lease)
	}
}

type diagnosticComponent struct{ service *Service }

func (c diagnosticComponent) Start(ctx context.Context) error { return c.service.Start(ctx) }
func (c diagnosticComponent) Ready(ctx context.Context) error { return c.service.CheckStartup(ctx) }
func (c diagnosticComponent) Stop(ctx context.Context) error  { return c.service.Close(ctx) }
func (c diagnosticComponent) ActivateAfterComponents(ctx context.Context) error {
	return c.service.Activate(ctx)
}
func (c diagnosticComponent) Errors() <-chan error { return c.service.Errors() }

func TestRuntimeReportsSanitizedHeartbeatFailure(t *testing.T) {
	store := &diagnosticInstanceStore{diagnosticStore: &diagnosticStore{}, trigger: make(chan struct{})}
	svc, err := NewService(ServiceConfig{Store: store, Fingerprint: strings.Repeat("a", 64), InstanceLease: 3 * time.Second,
		HeartbeatInterval: 10 * time.Millisecond, RetryBase: time.Second, RetryMaximum: time.Second,
		MaxAttempts: 1, MaxWorkflowTasks: 1, WorkflowRetention: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	registry := NewRuntimeRegistry()
	if err := registry.Register(RuntimeComponent{ID: "core", New: func(context.Context) (ManagedComponent, error) { return diagnosticComponent{svc}, nil }}); err != nil {
		t.Fatal(err)
	}
	runtime, err := Compose(context.Background(), BuildPlan{Components: []string{"core"}}, registry, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := runtime.Close(context.Background()); err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	close(store.trigger)
	select {
	case failure := <-runtime.Failures():
		if failure == nil {
			t.Fatal("missing fatal failure")
		}
		message := failure.Error()
		if !strings.Contains(message, "instance heartbeat") || !strings.Contains(message, "deadline exceeded") {
			t.Fatalf("missing safe operation and cause in fatal diagnostic: %q", message)
		}
		if strings.Contains(message, "must-not-be-logged") || strings.Contains(message, "password=") {
			t.Fatalf("secret leaked in fatal diagnostic: %q", message)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("heartbeat failure not reported")
	}
	if runtime.Ready() {
		t.Fatal("runtime remained ready after heartbeat failure")
	}
}

type diagnosticClaimStore struct {
	*diagnosticStore
	trigger chan struct{}
}

func (s *diagnosticClaimStore) Claim(ctx context.Context, owner uuid.UUID, epoch int64, classes []string, limit int, lease, retention time.Duration) ([]Task, error) {
	select {
	case <-s.trigger:
		return nil, errors.New("password=must-not-be-logged")
	default:
		return s.diagnosticStore.Claim(ctx, owner, epoch, classes, limit, lease, retention)
	}
}

func TestRuntimeReportsSanitizedTaskPoolFailure(t *testing.T) {
	store := &diagnosticClaimStore{diagnosticStore: &diagnosticStore{}, trigger: make(chan struct{})}
	svc, err := NewService(ServiceConfig{Store: store, Fingerprint: strings.Repeat("a", 64), InstanceLease: 3 * time.Second, HeartbeatInterval: 100 * time.Millisecond,
		RetryBase: time.Second, RetryMaximum: time.Second, MaxAttempts: 1, MaxWorkflowTasks: 1, WorkflowRetention: time.Hour, TaskClasses: []string{"test.worker"},
		Pools: []TaskPoolConfig{{ClassID: "test.worker", Enabled: true, Concurrency: 1, LeaseDuration: 3 * time.Second, TaskTimeout: time.Second, PollInterval: 10 * time.Millisecond,
			Executor: OperationExecutorFunc(func(context.Context, Task) (corecoord.TaskOutcome, error) {
				return corecoord.TaskOutcome{Result: []byte(`{}`)}, nil
			})}},
	})
	if err != nil {
		t.Fatal(err)
	}
	registry := NewRuntimeRegistry()
	if err := registry.Register(RuntimeComponent{ID: "core", New: func(context.Context) (ManagedComponent, error) { return diagnosticComponent{svc}, nil }}); err != nil {
		t.Fatal(err)
	}
	runtime, err := Compose(context.Background(), BuildPlan{Components: []string{"core"}}, registry, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := runtime.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	close(store.trigger)
	select {
	case failure := <-runtime.Failures():
		if failure == nil {
			t.Fatal("missing fatal failure")
		}
		message := failure.Error()
		for _, want := range []string{"task pool test.worker", "task claim", "store error"} {
			if !strings.Contains(message, want) {
				t.Fatalf("missing %q in diagnostic %q", want, message)
			}
		}
		if strings.Contains(message, "password=") || strings.Contains(message, "must-not-be-logged") {
			t.Fatalf("secret leaked in diagnostic: %q", message)
		}
	case <-time.After(time.Second):
		t.Fatal("task pool failure not reported")
	}
}
