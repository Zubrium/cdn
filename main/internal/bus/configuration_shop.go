package bus

import (
	"context"

	"github.com/Zubrium/cdn/pkg/contracts"
	cshop "github.com/Zubrium/cdn/pkg/contracts/configurationshop"
	"github.com/Zubrium/cdn/pkg/contracts/shop"
)

type ConfigurationShop interface {
	Authorize(context.Context, contracts.AuthorizationSubject, bool) error
	Source(context.Context, string) (shop.Source, error)
	Policy(context.Context, string) (shop.Policy, error)
	RegisterConfigured(context.Context, contracts.AuthorizationSubject, shop.SourceInput, bool, string) (shop.Source, error)
	ConfigureSource(context.Context, contracts.AuthorizationSubject, string, int64, int64, bool) (shop.Source, error)
	CreatePolicy(context.Context, contracts.AuthorizationSubject, shop.Policy, string) (shop.Policy, error)
	SetPolicy(context.Context, contracts.AuthorizationSubject, shop.Policy, int64) (shop.Policy, error)
}

func NewConfigurationShopBus(limits ConcurrencyLimits, api ConfigurationShop, credential string) (contracts.Dispatcher, error) {
	if api == nil || credential == "" {
		return nil, contracts.ErrInvalidOperation
	}
	subject := contracts.AuthorizationSubject{Credential: credential}
	d, e := NewAllowlisted(limits, cshop.ConfigurationShopReadOperation().Key, cshop.ConfigurationShopSourceCreateOperation().Key, cshop.ConfigurationShopSourceUpdateOperation().Key, cshop.ConfigurationShopPolicyCreateOperation().Key, cshop.ConfigurationShopPolicyUpdateOperation().Key)
	if e != nil {
		return nil, e
	}
	if e = Register(d, cshop.ConfigurationShopReadOperation(), func(ctx context.Context, r cshop.ConfigurationShopRead) (cshop.ConfigurationShopResult, error) {
		if e := api.Authorize(ctx, subject, false); e != nil {
			return cshop.ConfigurationShopResult{}, e
		}
		switch r.Kind {
		case "source":
			v, e := api.Source(ctx, r.ID)
			return cshop.ConfigurationShopResult{Source: &v}, e
		case "policy":
			v, e := api.Policy(ctx, r.ID)
			return cshop.ConfigurationShopResult{Policy: &v}, e
		default:
			return cshop.ConfigurationShopResult{}, contracts.ErrInvalidOperation
		}
	}); e != nil {
		return nil, e
	}
	if e = Register(d, cshop.ConfigurationShopSourceCreateOperation(), func(ctx context.Context, r cshop.ConfigurationShopSourceCreate) (shop.Source, error) {
		return api.RegisterConfigured(ctx, subject, r.Input, r.Enabled, r.OperationID)
	}); e != nil {
		return nil, e
	}
	if e = Register(d, cshop.ConfigurationShopSourceUpdateOperation(), func(ctx context.Context, r cshop.ConfigurationShopSourceUpdate) (shop.Source, error) {
		return api.ConfigureSource(ctx, subject, r.ID, r.Revision, r.Interval, r.Enabled)
	}); e != nil {
		return nil, e
	}
	if e = Register(d, cshop.ConfigurationShopPolicyCreateOperation(), func(ctx context.Context, r cshop.ConfigurationShopPolicyCreate) (shop.Policy, error) {
		return api.CreatePolicy(ctx, subject, r.Policy, r.OperationID)
	}); e != nil {
		return nil, e
	}
	if e = Register(d, cshop.ConfigurationShopPolicyUpdateOperation(), func(ctx context.Context, r cshop.ConfigurationShopPolicyUpdate) (shop.Policy, error) {
		return api.SetPolicy(ctx, subject, r.Policy, r.Revision)
	}); e != nil {
		return nil, e
	}
	if e = d.Seal(); e != nil {
		return nil, e
	}
	return d, nil
}
