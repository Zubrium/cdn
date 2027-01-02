package bus

import (
	"context"
	"github.com/Zubrium/cdn/pkg/contracts"
)

type ConfigurationArtifactService interface {
	Read(context.Context, contracts.ConfigurationArtifactRef) (contracts.ConfigurationArtifact, error)
	Publish(context.Context, contracts.ConfigurationArtifactCreate) (contracts.ConfigurationArtifact, error)
	Lookup(context.Context, contracts.ConfigurationRouteID) (contracts.ConfigurationArtifact, error)
}

func NewConfigurationArtifactBus(limits ConcurrencyLimits, service ConfigurationArtifactService) (contracts.Dispatcher, error) {
	if service == nil {
		return nil, contracts.ErrInvalidOperation
	}
	d, e := NewAllowlisted(limits, contracts.ConfigurationArtifactReadOperation().Key, contracts.ConfigurationArtifactCreateOperation().Key, contracts.ConfigurationArtifactLookupOperation().Key)
	if e != nil {
		return nil, e
	}
	if e = Register(d, contracts.ConfigurationArtifactReadOperation(), service.Read); e != nil {
		return nil, e
	}
	if e = Register(d, contracts.ConfigurationArtifactCreateOperation(), service.Publish); e != nil {
		return nil, e
	}
	if e = Register(d, contracts.ConfigurationArtifactLookupOperation(), service.Lookup); e != nil {
		return nil, e
	}
	if e = d.Seal(); e != nil {
		return nil, e
	}
	return d, nil
}
