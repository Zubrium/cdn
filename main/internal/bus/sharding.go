package bus

import (
	"context"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type ShardingControl interface {
	Execute(context.Context, contracts.ShardingAction, contracts.ShardingRequest) (contracts.ShardingResponse, error)
}

func RegisterSharding(dispatcher *Dispatcher, control ShardingControl) error {
	if dispatcher == nil || control == nil {
		return contracts.ErrInvalidOperation
	}
	for _, action := range contracts.ShardingActions() {
		action := action
		if err := Register(dispatcher, contracts.ShardingOperation(action), func(ctx context.Context, request contracts.ShardingRequest) (contracts.ShardingResponse, error) {
			if ModuleIDFromContext(ctx) != "admin.coordinator" {
				return contracts.ShardingResponse{}, ErrInvalidModuleIdentity
			}
			return control.Execute(ctx, action, request)
		}); err != nil {
			return err
		}
	}
	return nil
}
