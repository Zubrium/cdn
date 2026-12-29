package composition

import (
	"context"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type busShardingControl struct{ dispatcher contracts.Dispatcher }

func (c busShardingControl) Execute(ctx context.Context, action contracts.ShardingAction, req contracts.ShardingRequest) (contracts.ShardingResponse, error) {
	return contracts.Call(ctx, c.dispatcher, contracts.ShardingOperation(action), req)
}
