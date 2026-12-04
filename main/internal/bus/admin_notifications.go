package bus

import (
	"context"

	"github.com/Zubrium/cdn/pkg/contracts"
)

// RegisterAdminNotificationPublisher exposes the optional process-local
// notification hub only to the Website module. The HTTP API cannot dispatch
// this internal operation or choose the event principal.
func RegisterAdminNotificationPublisher(dispatcher *Dispatcher, publish func(context.Context, string, contracts.AdminNotificationEvent) error) error {
	if dispatcher == nil || publish == nil {
		return contracts.ErrInvalidOperation
	}
	return Register(dispatcher, contracts.AdminNotificationPublishOperation(), func(ctx context.Context, request contracts.AdminNotificationPublishRequest) (contracts.AdminNotificationPublishResponse, error) {
		if ModuleIDFromContext(ctx) != "engine.website" {
			return contracts.AdminNotificationPublishResponse{}, ErrInvalidModuleIdentity
		}
		if err := request.Event.Validate(); err != nil {
			return contracts.AdminNotificationPublishResponse{}, err
		}
		if err := publish(ctx, request.PrincipalID, request.Event); err != nil {
			return contracts.AdminNotificationPublishResponse{}, err
		}
		return contracts.AdminNotificationPublishResponse{}, nil
	})
}
