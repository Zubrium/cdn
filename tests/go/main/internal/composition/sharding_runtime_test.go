package composition

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

// All database and object-store paths are created under the test's private directory.
func TestConfiguredShardingRuntimeAndAdminAuthorization(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, name := range []string{"system", "second", "objects"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	groups := core.ShardingAccess{Monitoring: "monitor", Shards: "shards", Balancing: "balance", Resources: "resources", Coordinator: "pools", Audit: "audit"}
	levels := map[string]core.AccessLevel{}
	for _, group := range []string{groups.Monitoring, groups.Shards, groups.Balancing, groups.Resources, groups.Coordinator, groups.Audit} {
		levels[group] = core.AccessLevelWrite
	}
	db := core.DatabaseConfig{PrimaryMode: core.LocalPrimary, Type: core.DatabaseTypeSQLite, SQLitePath: filepath.Join(root, "system", "core.db"), SQLiteBusyTimeout: 2 * time.Second, MaxConnections: 8}
	second := db
	second.SQLitePath = filepath.Join(root, "second", "core.db")
	policy := core.Placement{Strategy: "hash", Partitions: 2}
	shards := &core.ShardingConfig{
		SystemID: "system", Access: groups, MaxJournalChangeBytes: 16 << 20,
		MigrationWorker: core.MigrationWorkerConfig{Concurrency: 1, PageRows: 100, PageBytes: 32 << 20, StepsPerTask: 10, LeaseDuration: time.Minute, TaskTimeout: time.Minute, PollInterval: time.Second},
		Shards:          []core.ShardConfig{{ID: "second", Database: second}},
		Assignments:     []core.PartitionAssignment{{ModuleID: "engine.test", Namespace: "records", Policy: policy, Initialize: true, InitialOwners: []string{"system", "second"}}},
	}
	cfg := core.RuntimeConfig{
		ExecutionProfile: core.Full, ResilienceProfile: core.Standalone,
		FileReadPolicies: map[core.FileClass]core.FileReadPolicy{core.FileCritical: {Mode: core.DrainActive, MaxLifetime: time.Minute}, core.FileRebuildable: {Mode: core.DrainActive, MaxLifetime: time.Minute}, core.FileEphemeral: {Mode: core.DrainActive, MaxLifetime: time.Minute}},
		Resources:        core.ResourceConfig{Total: 3, PinnedConnections: 1, Critical: core.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 32, Wait: time.Second}, Interactive: core.ResourceLane{MaxConcurrent: 3, Reserved: 1, Queue: 64, Wait: time.Second}, Background: core.ResourceLane{MaxConcurrent: 2, Queue: 16, Wait: time.Second}},
		Database:         db, ObjectStore: core.ObjectStoreConfig{Type: "fs", Directory: filepath.Join(root, "objects")},
		Sharding: shards, AccessGroups: levels, MaxMetadataBytes: 1 << 16, MaxObjectBytes: 1 << 20, MaxCachedObjectBytes: 512,
		MaintenanceInterval: time.Hour, MaintenanceTimeout: time.Second, PendingTTL: time.Hour, MaintenanceBatchSize: 10,
		EphemeralSessionCapacity: 1024, SessionRenewInterval: time.Minute, SessionIdleTTL: time.Hour, SessionAbsoluteTTL: 24 * time.Hour,
		ModuleData: core.ModuleDataLimits{MaxEphemeralRecords: 1024, MaxEphemeralBytes: 64 << 20, MaxPayloadBytes: 1 << 20, MaxIndexBytes: 1 << 16, MaxBatchBytes: 8 << 20, MaxPageBytes: 2 << 20, MaxSelectors: 16, MaxSelectorValues: 64, MaxPageSize: 100, MaxBatchOperations: 64},
	}
	rt, secret, err := core.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if err := rt.Registry().Register("engine.test"); err != nil {
		t.Fatal(err)
	}
	store, err := rt.Data().RegisterDataModule(core.ModuleDataDescriptor{ModuleID: "engine.test", Namespaces: []core.ModuleDataNamespace{{Name: "records", Mode: core.ModuleDataPersistent, Placement: policy, ScopeTypes: []string{"global"}}}})
	if err != nil || store == nil {
		t.Fatalf("register: %v", err)
	}
	control := adminShardingControl{core: &coreComponent{runtime: rt, config: appconfig.Resolved{Core: cfg}}}
	req := contracts.ShardingRequest{Subject: contracts.AuthorizationSubject{Credential: secret}, Module: "engine.test", Namespace: "records"}
	result, err := control.Execute(ctx, contracts.ShardingPlacement, req)
	if err != nil || result.Placement == nil || len(result.Placement.Owners) != 2 || result.Placement.Owners[1] != "second" {
		t.Fatalf("placement: %+v %v", result.Placement, err)
	}
	result, err = control.Execute(ctx, contracts.ShardingPermissions, req)
	if err != nil || !result.Permissions.Enabled || !result.Permissions.Balancing.Write {
		t.Fatalf("permissions: %+v %v", result.Permissions, err)
	}
	session, _, err := rt.Identity().Authenticate(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	_, reader, err := rt.IdentityAdmin().CreatePrincipal(ctx, session, "unprivileged", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Subject.Credential = reader
	_, err = control.Execute(ctx, contracts.ShardingPlacement, req)
	if !errors.Is(err, contracts.ErrAccessForbidden) {
		t.Fatalf("unauthorized placement: %v", err)
	}
	_, err = control.Execute(ctx, contracts.ShardingSetBalancing, req)
	if !errors.Is(err, contracts.ErrAccessForbidden) {
		t.Fatalf("unauthorized change: %v", err)
	}
}
