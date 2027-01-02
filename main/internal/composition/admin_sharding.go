package composition

import (
	"context"
	"errors"

	"github.com/Zubrium/cdn/pkg/contracts"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

type adminShardingControl struct{ core *coreComponent }

func (c adminShardingControl) Execute(ctx context.Context, action contracts.ShardingAction, req contracts.ShardingRequest) (contracts.ShardingResponse, error) {
	var result contracts.ShardingResponse
	if err := contracts.ValidateShardingRequest(action, req); err != nil {
		return result, err
	}
	if c.core == nil || c.core.runtime == nil {
		return result, contracts.ErrShardingUnavailable
	}
	r := c.core.runtime
	var session platform.Session
	var err error
	if req.Subject.Credential != "" {
		session, _, err = r.Identity().Authenticate(ctx, req.Subject.Credential)
	} else {
		session, _, err = r.Sessions().AuthenticateSession(ctx, req.Subject.SessionToken)
	}
	if err != nil {
		return result, mapCoreAccessError(err)
	}
	if action == contracts.ShardingPermissions {
		view := contracts.ShardingPermissionsView{}
		if cfg := c.core.config.Core.Sharding; cfg != nil {
			view.Enabled = true
			groups := []struct {
				name       string
				permission *contracts.ShardingPermission
			}{
				{cfg.Access.Monitoring, &view.Monitoring}, {cfg.Access.Shards, &view.Shards}, {cfg.Access.Balancing, &view.Balancing},
				{cfg.Access.Resources, &view.Resources}, {cfg.Access.Coordinator, &view.Coordinator}, {cfg.Access.Audit, &view.Audit},
			}
			for _, group := range groups {
				err = r.GroupAuthorization().RequireGroupLevel(ctx, session, []string{group.name}, platform.AccessLevelWrite)
				if err == nil {
					group.permission.Read, group.permission.Write = true, true
					continue
				}
				if !errors.Is(err, platform.ErrForbidden) {
					return result, mapCoreAccessError(err)
				}
				err = r.GroupAuthorization().RequireGroupLevel(ctx, session, []string{group.name}, platform.AccessLevelRead)
				if err == nil {
					group.permission.Read = true
				} else if !errors.Is(err, platform.ErrForbidden) {
					return result, mapCoreAccessError(err)
				}
			}
		}
		result.Permissions = &view
		return result, nil
	}
	if c.core.config.Core.Sharding == nil {
		return result, contracts.ErrShardingUnavailable
	}
	shards := r.Sharding()
	switch action {
	case contracts.ShardingShards:
		items, e := shards.ListShards(ctx, session)
		err = e
		result.Shards = make([]contracts.ShardView, 0, len(items))
		for _, v := range items {
			result.Shards = append(result.Shards, contracts.ShardView{ID: v.ID, State: string(v.State)})
		}
	case contracts.ShardingRegister:
		err = shards.RegisterShard(ctx, session, req.ID)
	case contracts.ShardingDrain:
		err = shards.DrainShard(ctx, session, req.ID)
	case contracts.ShardingDetach:
		err = shards.DetachShard(ctx, session, req.ID)
	case contracts.ShardingPlacement:
		v, e := shards.Placement(ctx, session, req.Module, req.Namespace)
		err = e
		result.Placement = &contracts.PlacementView{Generation: v.Generation, Strategy: string(v.Policy.Strategy), Partitions: v.Policy.Partitions, Stripes: v.Policy.Stripes, Owners: v.Owners}
	case contracts.ShardingMigrate:
		input := platform.MigrationRequest{Module: req.Module, Namespace: req.Namespace, Partition: req.Partition, Generation: req.Generation, Source: req.Source, Target: req.Target, IdempotencyKey: req.IdempotencyKey}
		v, e := shards.StartMigration(ctx, session, input)
		err = e
		result.Receipt = &contracts.MigrationReceipt{WorkflowID: v.WorkflowID.String(), RootTaskID: v.RootTaskID.String(), State: v.State, Created: v.Created, MigrationID: platform.MigrationID(input)}
	case contracts.ShardingMigration:
		v, e := shards.Migration(ctx, session, req.ID)
		err = e
		result.Migration = &contracts.MigrationView{ID: v.ID, Module: v.Module, Namespace: v.Namespace, Partition: v.Partition, Generation: v.Generation, Source: v.Source, Target: v.Target, Phase: string(v.Phase), Automatic: v.Automatic}
	case contracts.ShardingBalancing:
		v, e := shards.Balancing(ctx, session)
		err = e
		result.Balancing = &v
	case contracts.ShardingSetBalancing:
		err = shards.SetBalancing(ctx, session, req.Enabled)
		if err == nil {
			v := req.Enabled
			result.Balancing = &v
		}
	case contracts.ShardingResources:
		items, e := r.ResourceStatus(ctx, session)
		err = e
		result.Resources = make([]contracts.ResourceView, 0, len(items))
		for _, v := range items {
			result.Resources = append(result.Resources, contracts.ResourceView{Lane: v.Lane, Active: v.Active, Queued: v.Queued, Limit: v.Limit, Admitted: v.Admitted, Rejected: v.Rejected, WaitMS: v.WaitMS})
		}
	case contracts.ShardingPools:
		items, e := shards.CoordinatorPools(ctx, session)
		err = e
		result.Pools = make([]contracts.PoolView, 0, len(items))
		for _, v := range items {
			result.Pools = append(result.Pools, contracts.PoolView{ClassID: v.ClassID, Healthy: v.Healthy, Failure: v.Failure})
		}
	case contracts.ShardingAudit:
		var cursor *platform.ShardAuditCursor
		if req.BeforeAt != 0 {
			cursor = &platform.ShardAuditCursor{AtMicroseconds: req.BeforeAt, ID: req.BeforeID}
		}
		items, e := shards.ShardAudit(ctx, session, cursor, req.Limit)
		err = e
		result.Audit = make([]contracts.AuditView, 0, len(items))
		for _, v := range items {
			result.Audit = append(result.Audit, contracts.AuditView{ID: v.ID, Shard: v.Shard, Actor: v.Actor, Action: v.Action, At: v.AtMicroseconds})
		}
	default:
		return result, contracts.ErrShardingInvalid
	}
	if err != nil {
		return contracts.ShardingResponse{}, mapCoreShardingError(err)
	}
	return result, nil
}

func mapCoreShardingError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, platform.ErrUnauthorized), errors.Is(err, platform.ErrForbidden):
		return mapCoreAccessError(err)
	case errors.Is(err, platform.ErrStaleMap), errors.Is(err, platform.ErrCoordinatorConflict), errors.Is(err, platform.ErrPlacementProof):
		return errors.Join(contracts.ErrShardingConflict, err)
	case errors.Is(err, platform.ErrInvalid), errors.Is(err, platform.ErrCoordinatorInvalid):
		return errors.Join(contracts.ErrShardingInvalid, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return errors.Join(contracts.ErrShardingUnavailable, err)
	}
}
