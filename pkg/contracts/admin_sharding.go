package contracts

import (
	"errors"
	"regexp"
)

type ShardingAction string

const (
	ShardingPermissions  ShardingAction = "permissions"
	ShardingShards       ShardingAction = "shards"
	ShardingRegister     ShardingAction = "register"
	ShardingDrain        ShardingAction = "drain"
	ShardingDetach       ShardingAction = "detach"
	ShardingPlacement    ShardingAction = "placement"
	ShardingMigrate      ShardingAction = "migrate"
	ShardingMigration    ShardingAction = "migration"
	ShardingBalancing    ShardingAction = "balancing"
	ShardingSetBalancing ShardingAction = "set-balancing"
	ShardingResources    ShardingAction = "resources"
	ShardingPools        ShardingAction = "pools"
	ShardingAudit        ShardingAction = "audit"
)

var ErrShardingInvalid = errors.New("invalid sharding request")
var ErrShardingConflict = errors.New("sharding conflict")
var ErrShardingUnavailable = errors.New("sharding unavailable")
var shardIDPattern = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
var namespacePattern = regexp.MustCompile("^[a-z][a-z0-9_.-]{0,127}$")
var migrationIDPattern = regexp.MustCompile("^[a-f0-9]{64}$")
var auditIDPattern = regexp.MustCompile("^[a-f0-9]{32}$")
var idempotencyPattern = regexp.MustCompile("^[a-zA-Z0-9_.:-]{1,128}$")

type ShardingRequest struct {
	Subject        AuthorizationSubject `json:"subject"`
	ID             string               `json:"id,omitempty"`
	Module         string               `json:"module,omitempty"`
	Namespace      string               `json:"namespace,omitempty"`
	Partition      uint32               `json:"partition,omitempty"`
	Generation     int64                `json:"generation,omitempty"`
	Source         string               `json:"source,omitempty"`
	Target         string               `json:"target,omitempty"`
	IdempotencyKey string               `json:"idempotency_key,omitempty"`
	Enabled        bool                 `json:"enabled,omitempty"`
	Limit          int                  `json:"limit,omitempty"`
	BeforeAt       int64                `json:"before_at,omitempty"`
	BeforeID       string               `json:"before_id,omitempty"`
}
type ShardingPermission struct {
	Read  bool `json:"read"`
	Write bool `json:"write"`
}
type ShardingPermissionsView struct {
	Enabled     bool               `json:"enabled"`
	Monitoring  ShardingPermission `json:"monitoring"`
	Shards      ShardingPermission `json:"shards"`
	Balancing   ShardingPermission `json:"balancing"`
	Resources   ShardingPermission `json:"resources"`
	Coordinator ShardingPermission `json:"coordinator"`
	Audit       ShardingPermission `json:"audit"`
}
type ShardView struct {
	ID    string `json:"id"`
	State string `json:"state"`
}
type PlacementView struct {
	Generation int64    `json:"generation"`
	Strategy   string   `json:"strategy"`
	Partitions uint32   `json:"partitions"`
	Stripes    uint32   `json:"stripes"`
	Owners     []string `json:"owners"`
}
type MigrationView struct {
	ID         string `json:"id"`
	Module     string `json:"module"`
	Namespace  string `json:"namespace"`
	Partition  uint32 `json:"partition"`
	Generation int64  `json:"generation"`
	Source     string `json:"source"`
	Target     string `json:"target"`
	Phase      string `json:"phase"`
	Automatic  bool   `json:"automatic"`
}
type MigrationReceipt struct {
	WorkflowID  string `json:"workflow_id"`
	RootTaskID  string `json:"root_task_id"`
	State       string `json:"state"`
	Created     bool   `json:"created"`
	MigrationID string `json:"migration_id"`
}
type ResourceView struct {
	Lane     string `json:"lane"`
	Active   int    `json:"active"`
	Queued   int    `json:"queued"`
	Limit    int    `json:"limit"`
	Admitted uint64 `json:"admitted"`
	Rejected uint64 `json:"rejected"`
	WaitMS   int64  `json:"wait_ms"`
}
type PoolView struct {
	ClassID string `json:"class_id"`
	Healthy bool   `json:"healthy"`
	Failure string `json:"failure,omitempty"`
}
type AuditView struct {
	ID     string `json:"id"`
	Shard  string `json:"shard"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	At     int64  `json:"at_us"`
}
type ShardingResponse struct {
	Permissions *ShardingPermissionsView `json:"permissions,omitempty"`
	Shards      []ShardView              `json:"shards,omitempty"`
	Placement   *PlacementView           `json:"placement,omitempty"`
	Migration   *MigrationView           `json:"migration,omitempty"`
	Receipt     *MigrationReceipt        `json:"receipt,omitempty"`
	Balancing   *bool                    `json:"balancing,omitempty"`
	Resources   []ResourceView           `json:"resources,omitempty"`
	Pools       []PoolView               `json:"pools,omitempty"`
	Audit       []AuditView              `json:"audit,omitempty"`
}

func ShardingActions() []ShardingAction {
	return []ShardingAction{ShardingPermissions, ShardingShards, ShardingRegister, ShardingDrain, ShardingDetach, ShardingPlacement, ShardingMigrate, ShardingMigration, ShardingBalancing, ShardingSetBalancing, ShardingResources, ShardingPools, ShardingAudit}
}

func ValidateShardingRequest(action ShardingAction, r ShardingRequest) error {
	if r.Subject.Validate() != nil {
		return ErrShardingInvalid
	}
	switch action {
	case ShardingPermissions, ShardingShards, ShardingBalancing, ShardingSetBalancing, ShardingResources, ShardingPools:
	case ShardingRegister, ShardingDrain, ShardingDetach:
		if !shardIDPattern.MatchString(r.ID) {
			return ErrShardingInvalid
		}
	case ShardingPlacement:
		if !namespacePattern.MatchString(r.Module) || !namespacePattern.MatchString(r.Namespace) {
			return ErrShardingInvalid
		}
	case ShardingMigrate:
		if !namespacePattern.MatchString(r.Module) || !namespacePattern.MatchString(r.Namespace) || r.Generation <= 0 || !shardIDPattern.MatchString(r.Source) || !shardIDPattern.MatchString(r.Target) || r.Source == r.Target || !idempotencyPattern.MatchString(r.IdempotencyKey) {
			return ErrShardingInvalid
		}
	case ShardingMigration:
		if !migrationIDPattern.MatchString(r.ID) {
			return ErrShardingInvalid
		}
	case ShardingAudit:
		if r.Limit < 1 || r.Limit > 100 || (r.BeforeAt != 0 || r.BeforeID != "") && (r.BeforeAt <= 0 || !auditIDPattern.MatchString(r.BeforeID)) {
			return ErrShardingInvalid
		}
	default:
		return ErrShardingInvalid
	}
	return nil
}

func ShardingOperation(action ShardingAction) Operation[ShardingRequest, ShardingResponse] {
	return Operation[ShardingRequest, ShardingResponse]{Key: Key{ID: "core.admin.sharding." + string(action), Version: 1}, Validate: func(r ShardingRequest) error { return ValidateShardingRequest(action, r) }}
}
