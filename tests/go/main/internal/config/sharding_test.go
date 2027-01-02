package appconfig

import (
	"context"
	"testing"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func shardingTestConfig() Core {
	return Core{
		NamespacePlacement: "configured",
		AccessGroups:       map[string]*platform.AccessLevel{"monitor": nil, "shards": nil, "balance": nil, "resources": nil, "coordinator": nil, "audit": nil},
		Sharding: &ShardingConfig{
			SystemID:              "system",
			Access:                ShardingAccess{Monitoring: "monitor", Shards: "shards", Balancing: "balance", Resources: "resources", Coordinator: "coordinator", Audit: "audit"},
			MaxJournalChangeBytes: 1024,
			Worker:                ShardingWorker{Concurrency: 1, PageRows: 10, PageBytes: 4096, StepsPerTask: 1, LeaseDuration: "10s", TaskTimeout: "1m", PollInterval: "1s"},
			Shards:                []ConfiguredShard{{ID: "other", SQLitePath: "/tmp/qa-shard.db"}},
			Assignments:           []NamespaceAssignment{{Module: "engine.website", Namespace: "records", Strategy: "hash", Partitions: 2, Initialize: true, InitialOwners: []string{"system", "other"}}},
		},
	}
}

func TestConfiguredShardingRequiresCompleteExplicitPlacement(t *testing.T) {
	cfg := shardingTestConfig()
	db := platform.DatabaseConfig{Type: platform.DatabaseTypeSQLite, SQLitePath: "/tmp/qa-system.db"}
	_, placements, shards, err := cfg.resolveSharding(db, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	p, ok := placements[NamespaceKey{Module: "engine.website", Namespace: "records"}]
	if !ok || p.Strategy != "hash" || p.Partitions != 2 || shards.SystemID != "system" || len(shards.Shards) != 1 || shards.Shards[0].Database.SQLitePath != "/tmp/qa-shard.db" {
		t.Fatal("incorrect placement projection")
	}
	for _, test := range []struct {
		name   string
		change func(*Core)
	}{
		{"missing configuration", func(c *Core) { c.Sharding = nil }},
		{"implicit single", func(c *Core) { c.NamespacePlacement = "single" }},
		{"duplicate permission groups", func(c *Core) { c.Sharding.Access.Audit = c.Sharding.Access.Monitoring }},
		{"unknown permission group", func(c *Core) { c.Sharding.Access.Audit = "missing" }},
		{"missing worker interval", func(c *Core) { c.Sharding.Worker.PollInterval = "" }},
		{"duplicate physical shard", func(c *Core) { c.Sharding.Shards[0].ID = "system" }},
		{"unknown strategy", func(c *Core) { c.Sharding.Assignments[0].Strategy = "auto" }},
		{"missing owner", func(c *Core) { c.Sharding.Assignments[0].InitialOwners[1] = "unknown" }},
		{"duplicate namespace", func(c *Core) { c.Sharding.Assignments = append(c.Sharding.Assignments, c.Sharding.Assignments[0]) }},
		{"dynamic owner at initialization", func(c *Core) {
			c.Sharding.SyncInterval = "1s"
			c.Sharding.AvailableShards = []ConfiguredShard{{ID: "third", SQLitePath: "/tmp/qa-third.db"}}
			c.Sharding.Assignments[0].InitialOwners[1] = "third"
		}},
		{"unknown dynamic interval", func(c *Core) {
			c.Sharding.AvailableShards = []ConfiguredShard{{ID: "third", SQLitePath: "/tmp/qa-third.db"}}
		}},
		{"duplicate dynamic shard", func(c *Core) {
			c.Sharding.SyncInterval = "1s"
			c.Sharding.AvailableShards = []ConfiguredShard{{ID: "other", SQLitePath: "/tmp/qa-third.db"}}
		}},
		{"duplicate dynamic database", func(c *Core) {
			c.Sharding.SyncInterval = "1s"
			c.Sharding.AvailableShards = []ConfiguredShard{{ID: "third", SQLitePath: "/tmp/qa-shard.db"}}
		}},
		{"missing initial owner", func(c *Core) { c.Sharding.Assignments[0].InitialOwners = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := shardingTestConfig()
			test.change(&c)
			if _, _, _, err := c.resolveSharding(db, func(string) string { return "" }); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestDynamicShardsResolveOnlyConfiguredResources(t *testing.T) {
	c := shardingTestConfig()
	c.Sharding.SyncInterval = "1s"
	c.Sharding.AvailableShards = []ConfiguredShard{{ID: "third", SQLitePath: "/tmp/qa-third.db"}}
	_, _, cfg, err := c.resolveSharding(platform.DatabaseConfig{Type: platform.DatabaseTypeSQLite, SQLitePath: "/tmp/qa-system.db"}, func(string) string { return "" })
	if err != nil || cfg.Dynamic == nil {
		t.Fatalf("dynamic: %v", err)
	}
	shard, err := cfg.Dynamic.Resolver.ResolveShard(context.Background(), "third")
	if err != nil || shard.Database.SQLitePath != "/tmp/qa-third.db" {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := cfg.Dynamic.Resolver.ResolveShard(context.Background(), "unknown"); err == nil {
		t.Fatal("unknown shard resolved")
	}
}
