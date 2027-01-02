package appconfig

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

var configuredShardID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// NamespaceKey identifies a persistent namespace owned by a registered module.
type NamespaceKey struct {
	Module    string
	Namespace string
}

type ShardingConfig struct {
	SystemID              string                `yaml:"system_id"`
	Access                ShardingAccess        `yaml:"access"`
	MaxJournalChangeBytes int                   `yaml:"max_journal_change_bytes"`
	Worker                ShardingWorker        `yaml:"worker"`
	Shards                []ConfiguredShard     `yaml:"shards"`
	AvailableShards       []ConfiguredShard     `yaml:"available_shards"`
	SyncInterval          string                `yaml:"sync_interval"`
	AutoSQLite            *AutoSQLiteConfig     `yaml:"auto_sqlite"`
	Balancing             *BalanceConfig        `yaml:"balancing"`
	Assignments           []NamespaceAssignment `yaml:"assignments"`
}

type ShardingAccess struct {
	Monitoring  string `yaml:"monitoring"`
	Shards      string `yaml:"shards"`
	Balancing   string `yaml:"balancing"`
	Resources   string `yaml:"resources"`
	Coordinator string `yaml:"coordinator"`
	Audit       string `yaml:"audit"`
}

type ShardingWorker struct {
	Concurrency   int    `yaml:"concurrency"`
	PageRows      int    `yaml:"page_rows"`
	PageBytes     int    `yaml:"page_bytes"`
	StepsPerTask  int    `yaml:"steps_per_task"`
	LeaseDuration string `yaml:"lease_duration"`
	TaskTimeout   string `yaml:"task_timeout"`
	PollInterval  string `yaml:"poll_interval"`
}

type ConfiguredShard struct {
	ID                      string `yaml:"id"`
	DatabaseURLEnv          string `yaml:"database_url_env"`
	MigrationDatabaseURLEnv string `yaml:"migration_database_url_env"`
	SQLitePath              string `yaml:"sqlite_path"`
}

type NamespaceAssignment struct {
	Module        string   `yaml:"module"`
	Namespace     string   `yaml:"namespace"`
	Strategy      string   `yaml:"strategy"`
	Partitions    uint32   `yaml:"partitions"`
	Stripes       uint32   `yaml:"stripes"`
	Initialize    bool     `yaml:"initialize"`
	InitialOwners []string `yaml:"initial_owners"`
}

func (c Core) resolveSharding(database platform.DatabaseConfig, getenv func(string) string) (platform.Placement, map[NamespaceKey]platform.Placement, *platform.ShardingConfig, error) {
	invalid := errors.New("invalid or missing Core sharding configuration")
	if c.NamespacePlacement == "single" {
		if c.Sharding != nil {
			return platform.Placement{}, nil, nil, invalid
		}
		return platform.Placement{Strategy: "single", Partitions: 1}, nil, nil, nil
	}
	if c.NamespacePlacement != "configured" || c.Sharding == nil {
		return platform.Placement{}, nil, nil, invalid
	}
	s := c.Sharding
	if !configuredShardID.MatchString(s.SystemID) || s.MaxJournalChangeBytes <= 0 || len(s.Assignments) == 0 {
		return platform.Placement{}, nil, nil, invalid
	}
	worker := platform.MigrationWorkerConfig{Concurrency: s.Worker.Concurrency, PageRows: s.Worker.PageRows, PageBytes: s.Worker.PageBytes, StepsPerTask: s.Worker.StepsPerTask}
	var err error
	if worker.LeaseDuration, err = time.ParseDuration(s.Worker.LeaseDuration); err != nil {
		return platform.Placement{}, nil, nil, invalid
	}
	if worker.TaskTimeout, err = time.ParseDuration(s.Worker.TaskTimeout); err != nil {
		return platform.Placement{}, nil, nil, invalid
	}
	if worker.PollInterval, err = time.ParseDuration(s.Worker.PollInterval); err != nil {
		return platform.Placement{}, nil, nil, invalid
	}
	access := platform.ShardingAccess{Monitoring: s.Access.Monitoring, Shards: s.Access.Shards, Balancing: s.Access.Balancing, Resources: s.Access.Resources, Coordinator: s.Access.Coordinator, Audit: s.Access.Audit}
	seenGroups := map[string]bool{}
	for _, group := range []string{access.Monitoring, access.Shards, access.Balancing, access.Resources, access.Coordinator, access.Audit} {
		if !platform.ValidAccessGroupKey(group) || seenGroups[group] {
			return platform.Placement{}, nil, nil, invalid
		}
		if _, ok := c.AccessGroups[group]; !ok {
			return platform.Placement{}, nil, nil, invalid
		}
		seenGroups[group] = true
	}
	cfg := &platform.ShardingConfig{SystemID: s.SystemID, Access: access, MigrationWorker: worker, MaxJournalChangeBytes: s.MaxJournalChangeBytes}
	ids := map[string]bool{s.SystemID: true}
	endpoints := map[string]bool{}
	if database.Type == platform.DatabaseTypeSQLite {
		endpoints[filepath.Clean(database.SQLitePath)] = true
	} else {
		endpoints[database.URL] = true
	}
	resolve := func(shard ConfiguredShard) (platform.ShardConfig, error) {
		if !configuredShardID.MatchString(shard.ID) || strings.HasPrefix(shard.ID, "autosqlite-") || ids[shard.ID] {
			return platform.ShardConfig{}, invalid
		}
		ids[shard.ID] = true
		db := database
		migration := ""
		endpoint := ""
		if database.Type == platform.DatabaseTypeSQLite {
			if !filepath.IsAbs(shard.SQLitePath) || filepath.Clean(shard.SQLitePath) != shard.SQLitePath || shard.DatabaseURLEnv != "" || shard.MigrationDatabaseURLEnv != "" {
				return platform.ShardConfig{}, invalid
			}
			db.SQLitePath = shard.SQLitePath
			endpoint = db.SQLitePath
		} else {
			if shard.SQLitePath != "" || strings.TrimSpace(shard.DatabaseURLEnv) == "" || strings.TrimSpace(shard.MigrationDatabaseURLEnv) == "" {
				return platform.ShardConfig{}, invalid
			}
			db.URL, migration = getenv(shard.DatabaseURLEnv), getenv(shard.MigrationDatabaseURLEnv)
			if db.URL == "" || migration == "" {
				return platform.ShardConfig{}, invalid
			}
			switch database.Type {
			case platform.DatabaseTypePostgres:
				if platform.ValidateDatabaseURLs(db.URL, migration) != nil {
					return platform.ShardConfig{}, invalid
				}
			case platform.DatabaseTypeMariaDB:
				if platform.ValidateMariaDBURLs(db.URL, migration) != nil {
					return platform.ShardConfig{}, invalid
				}
			default:
				return platform.ShardConfig{}, invalid
			}
			endpoint = db.URL
		}
		if endpoints[endpoint] {
			return platform.ShardConfig{}, invalid
		}
		endpoints[endpoint] = true
		return platform.ShardConfig{ID: shard.ID, Database: db, MigrationDatabaseURL: migration}, nil
	}
	for _, shard := range s.Shards {
		resolved, err := resolve(shard)
		if err != nil {
			return platform.Placement{}, nil, nil, err
		}
		cfg.Shards = append(cfg.Shards, resolved)
	}
	staticIDs := make(map[string]bool, len(ids))
	for id := range ids {
		staticIDs[id] = true
	}
	if len(s.AvailableShards) > 0 || s.AutoSQLite != nil {
		interval, err := time.ParseDuration(s.SyncInterval)
		if err != nil || interval <= 0 {
			return platform.Placement{}, nil, nil, invalid
		}
		cfg.Dynamic = &platform.DynamicShardsConfig{SyncInterval: interval}
		if len(s.AvailableShards) > 0 {
			available := make(configuredShardResolver, len(s.AvailableShards))
			for _, shard := range s.AvailableShards {
				resolved, err := resolve(shard)
				if err != nil {
					return platform.Placement{}, nil, nil, err
				}
				available[shard.ID] = resolved
			}
			cfg.Dynamic.Resolver = available
		}
		if s.AutoSQLite != nil {
			if database.Type != platform.DatabaseTypeSQLite || s.Balancing == nil || s.AutoSQLite.MinFreeBytes == 0 {
				return platform.Placement{}, nil, nil, invalid
			}
			cfg.Dynamic.AutoSQLite = &platform.AutoSQLiteConfig{Directory: s.AutoSQLite.Directory, MaxShards: s.AutoSQLite.MaxShards, MinFreeBytes: s.AutoSQLite.MinFreeBytes}
		}
	} else if s.SyncInterval != "" {
		return platform.Placement{}, nil, nil, invalid
	}
	placements := make(map[NamespaceKey]platform.Placement, len(s.Assignments))
	for _, a := range s.Assignments {
		key := NamespaceKey{Module: a.Module, Namespace: a.Namespace}
		// Strategy is checked explicitly before conversion to the Core contract.
		var policy platform.Placement
		switch a.Strategy {
		case "single":
			policy.Strategy = "single"
		case "global":
			policy.Strategy = "global"
		case "hash":
			policy.Strategy = "hash"
		case "affinity":
			policy.Strategy = "affinity"
		case "striped":
			policy.Strategy = "striped"
		default:
			return platform.Placement{}, nil, nil, invalid
		}
		policy.Partitions, policy.Stripes = a.Partitions, a.Stripes
		if _, duplicate := placements[key]; duplicate || key.Module == "" || key.Namespace == "" || !policy.Valid() {
			return platform.Placement{}, nil, nil, invalid
		}
		if a.Initialize && len(a.InitialOwners) != int(a.Partitions) || !a.Initialize && len(a.InitialOwners) != 0 {
			return platform.Placement{}, nil, nil, invalid
		}
		for _, owner := range a.InitialOwners {
			if !staticIDs[owner] {
				return platform.Placement{}, nil, nil, invalid
			}
		}
		placements[key] = policy
		cfg.Assignments = append(cfg.Assignments, platform.PartitionAssignment{ModuleID: a.Module, Namespace: a.Namespace, Policy: policy, Initialize: a.Initialize, InitialOwners: append([]string(nil), a.InitialOwners...)})
	}
	return platform.Placement{}, placements, cfg, nil
}

// configuredShardResolver exposes only operator-configured resources. Requests
// contain an ID and never a database URL or filesystem path.
type configuredShardResolver map[string]platform.ShardConfig

func (r configuredShardResolver) ResolveShard(ctx context.Context, id string) (platform.ShardConfig, error) {
	if err := ctx.Err(); err != nil {
		return platform.ShardConfig{}, err
	}
	shard, ok := r[id]
	if !ok {
		return platform.ShardConfig{}, errors.New("unknown configured shard")
	}
	return shard, nil
}
