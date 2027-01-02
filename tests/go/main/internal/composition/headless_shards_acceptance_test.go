//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

// configureHeadlessShards places whole product namespaces on run-owned SQLite
// files. The files share one filesystem; this is not a MultiDisk test.
func configureHeadlessShards(t *testing.T, root string, cfg *appconfig.Resolved) {
	t.Helper()
	value := os.Getenv("TEST_CONFIGURATION_SHARDS")
	if value == "" {
		return
	}
	count, err := strconv.Atoi(value)
	if err != nil || (count != 1 && count != 2 && count != 4 && count != 8) ||
		os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE") == "" || os.Getenv("TEST_CONFIGURATION_SANDBOX") != "1" ||
		cfg.Core.Sharding != nil {
		t.Fatal("shard load requires an explicit disposable sandbox profile")
	}
	topology := os.Getenv("TEST_CONFIGURATION_TOPOLOGY")
	if (topology == "postgres" && cfg.Core.Database.Type != core.DatabaseTypePostgres) ||
		(topology != "postgres" && cfg.Core.Database.Type != core.DatabaseTypeSQLite) {
		t.Fatal("unexpected shard database type")
	}
	raw, err := os.ReadFile("../../../tests/qa/shard-namespaces.json")
	if err != nil {
		t.Fatal(err)
	}
	var inventory []struct {
		Module    string `json:"module"`
		Namespace string `json:"namespace"`
	}
	if err := json.Unmarshal(raw, &inventory); err != nil || len(inventory) < count {
		t.Fatal("invalid product shard inventory", err)
	}
	access := core.ShardingAccess{Monitoring: "qa_monitor", Shards: "qa_shards", Balancing: "qa_balance", Resources: "qa_resources", Coordinator: "qa_coordinator", Audit: "qa_audit"}
	for _, group := range []string{access.Monitoring, access.Shards, access.Balancing, access.Resources, access.Coordinator, access.Audit} {
		cfg.Core.AccessGroups[group] = core.AccessLevelWrite
	}
	shards := &core.ShardingConfig{SystemID: "system", Access: access, MaxJournalChangeBytes: 16 << 20,
		MigrationWorker: core.MigrationWorkerConfig{Concurrency: 1, PageRows: 100, PageBytes: 32 << 20, StepsPerTask: 10,
			LeaseDuration: time.Minute, TaskTimeout: time.Minute, PollInterval: time.Second}}
	owners := []string{"system"}
	for i := 1; i < count; i++ {
		id := fmt.Sprintf("shard-%d", i)
		database := cfg.Core.Database
		migrationURL := ""
		if topology == "postgres" {
			name := fmt.Sprintf("zubrium_qa_%s_s%d", strings.ReplaceAll(os.Getenv("TEST_CONFIGURATION_RUN_ID"), "-", "_"), i)
			runtime, err := url.Parse(database.URL)
			if err != nil {
				t.Fatal("invalid runtime URL")
			}
			runtime.Path = "/" + name
			database.URL = runtime.String()
			migration, err := url.Parse(cfg.Core.MigrationDatabaseURL)
			if err != nil {
				t.Fatal("invalid migration URL")
			}
			migration.Path = "/" + name
			migrationURL = migration.String()
		} else {
			database.SQLitePath = filepath.Join(root, id+".db")
		}
		shards.Shards = append(shards.Shards, core.ShardConfig{ID: id, Database: database, MigrationDatabaseURL: migrationURL})
		owners = append(owners, id)
	}
	cfg.NamespacePlacements = make(map[appconfig.NamespaceKey]core.Placement, len(inventory))
	for i, item := range inventory {
		key := appconfig.NamespaceKey{Module: item.Module, Namespace: item.Namespace}
		if _, exists := cfg.NamespacePlacements[key]; exists || item.Module == "" || item.Namespace == "" {
			t.Fatal("duplicate or empty product namespace")
		}
		placement := core.Placement{Strategy: "single", Partitions: 1}
		cfg.NamespacePlacements[key] = placement
		owner := owners[i%count]
		if item.Module == "configuration" {
			owner = "system"
		}
		shards.Assignments = append(shards.Assignments, core.PartitionAssignment{ModuleID: item.Module,
			Namespace: item.Namespace, Policy: placement, InitialOwners: []string{owner}, Initialize: true})
	}
	cfg.Core.Sharding = shards
	t.Logf("HEADLESS_SHARD_LAYOUT count=%d namespaces=%d topology=%s-on-one-host", count, len(inventory), cfg.Core.Database.Type)
}
