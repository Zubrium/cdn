package bus

import (
	"context"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

type ConfigurationWebsiteValidator interface {
	Authenticate(context.Context, string) (context.Context, error)
	ValidatePageConfiguration(context.Context, featuretree.PageConfig) error
	BuildSnapshotAtPath(context.Context, contracts.AdminWebsiteBuildPathRequest) (contracts.AdminWebsiteBuildJob, error)
	GetBuild(context.Context, string) (contracts.AdminWebsiteBuildJob, error)
}

func NewConfigurationWebsiteBus(limits ConcurrencyLimits, api ConfigurationWebsiteValidator, credential string) (contracts.Dispatcher, error) {
	if api == nil || credential == "" {
		return nil, contracts.ErrInvalidOperation
	}
	d, err := NewAllowlisted(limits, contracts.ConfigurationWebsiteValidateOperation().Key, contracts.ConfigurationWebsiteBuildOperation().Key, contracts.ConfigurationWebsiteBuildReadOperation().Key)
	if err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationWebsiteValidateOperation(), func(ctx context.Context, cfg featuretree.PageConfig) (struct{}, error) {
		ctx, err := api.Authenticate(ctx, credential)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, api.ValidatePageConfiguration(ctx, cfg)
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationWebsiteBuildOperation(), func(ctx context.Context, r contracts.ConfigurationWebsiteBuildRequest) (contracts.AdminWebsiteBuildJob, error) {
		ctx, err := api.Authenticate(ctx, credential)
		if err != nil {
			return contracts.AdminWebsiteBuildJob{}, err
		}
		if r.OperationID == "" {
			return contracts.AdminWebsiteBuildJob{}, contracts.ErrInvalidOperation
		}
		r.Request.IdempotencyKey = r.OperationID
		return api.BuildSnapshotAtPath(ctx, r.Request)
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationWebsiteBuildReadOperation(), func(ctx context.Context, r contracts.AdminWebsiteIDRequest) (contracts.AdminWebsiteBuildJob, error) {
		ctx, err := api.Authenticate(ctx, credential)
		if err != nil {
			return contracts.AdminWebsiteBuildJob{}, err
		}
		return api.GetBuild(ctx, r.ID)
	}); err != nil {
		return nil, err
	}
	if err = d.Seal(); err != nil {
		return nil, err
	}
	return d, nil
}
