package composition

import (
	"context"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type documentShellPublicationAdapter struct {
	dispatcher contracts.Dispatcher
}

func (adapter *documentShellPublicationAdapter) Publish(ctx context.Context, request contracts.DocumentShellPublicationRequest) (contracts.DocumentShellPublicationResponse, error) {
	return contracts.Call(ctx, adapter.dispatcher, contracts.DocumentShellPublicationOperation(), request)
}

func (adapter *documentShellPublicationAdapter) Status(ctx context.Context, request contracts.DocumentShellPublicationStatusRequest) (contracts.DocumentShellPublicationResponse, error) {
	return contracts.Call(ctx, adapter.dispatcher, contracts.DocumentShellPublicationStatusOperation(), request)
}

func (adapter *documentShellPublicationAdapter) Retry(ctx context.Context, request contracts.DocumentShellPublicationRetryRequest) (contracts.DocumentShellPublicationRun, error) {
	response, err := contracts.Call(ctx, adapter.dispatcher, contracts.DocumentShellPublicationRetryOperation(), request)
	return response.Run, err
}
