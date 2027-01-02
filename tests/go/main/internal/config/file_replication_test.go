package appconfig

import (
	"testing"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestFileReplicationRequiresDistinctTargetsAndExplicitPolicy(t *testing.T) {
	cfg := Core{ResilienceProfile: platform.MultiDisk, ObjectStoreType: "fs", FSDirectory: "/tmp/qa-primary",
		FileBlocks: &FileBlocksConfig{BlockBytes: 1024, MaxBlocks: 100},
		FileReplication: &FileReplicationConfig{Placement: "hash", Policies: map[string]FileReplicaPolicy{"critical": {Copies: 2, Minimum: 2}, "rebuildable": {Copies: 2, Minimum: 2}, "ephemeral": {Copies: 2, Minimum: 2}},
			Worker: FileRepairConfig{Concurrency: 1, ScanBatchSize: 10, LeaseDuration: "1m", TaskTimeout: "1m", PollInterval: "1s", ReportTimeout: "1s", RetryAfter: "1s"},
			Targets: []FileReplicaTarget{
				{ID: "one", FailureDomain: "disk-one", Store: ReplicaStore{Type: "fs", Directory: "/tmp/qa-one"}},
				{ID: "two", FailureDomain: "disk-two", Store: ReplicaStore{Type: "fs", Directory: "/tmp/qa-two"}},
			}}}
	getenv := func(string) string { return "" }
	blocks, replicas, err := cfg.resolveFileReplication(getenv)
	if err != nil || blocks == nil || replicas == nil || len(replicas.Targets) != 2 || replicas.Policies[platform.FileCritical].Minimum != 2 || replicas.Sharding == nil || replicas.Sharding.Strategy != "hash" {
		t.Fatalf("valid replication: %v", err)
	}
	delete(cfg.FileReplication.Policies, "ephemeral")
	if _, _, err := cfg.resolveFileReplication(getenv); err == nil {
		t.Fatal("missing class policy accepted")
	}
	cfg.FileReplication.Policies["ephemeral"] = FileReplicaPolicy{Copies: 1, Minimum: 1}
	if _, resolved, err := cfg.resolveFileReplication(getenv); err != nil || resolved.Policies[platform.FileEphemeral].Copies != 1 {
		t.Fatalf("independent ephemeral policy: %v", err)
	}
	cfg.FileReplication.Targets[1].FailureDomain = "disk-one"
	if _, _, err := cfg.resolveFileReplication(getenv); err == nil {
		t.Fatal("accepted duplicate failure domain")
	}
	cfg.FileReplication.Targets[1].FailureDomain = "disk-two"
	cfg.FileReplication.Targets[1].Store.Directory = "/tmp/qa-primary"
	if _, _, err := cfg.resolveFileReplication(getenv); err == nil {
		t.Fatal("accepted primary as independent replica")
	}
	cfg.FileReplication.Policies["critical"] = FileReplicaPolicy{Copies: 2, Minimum: 1}
	if _, _, err := cfg.resolveFileReplication(getenv); err == nil {
		t.Fatal("accepted weak durability policy")
	}
}
