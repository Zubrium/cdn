package shop

import "github.com/Zubrium/cdn/pkg/contracts"

func RecordDescriptor() contracts.RecordDescriptor {
	return contracts.RecordDescriptor{OwnerID: "shop", Namespaces: []contracts.RecordNamespace{{
		Mode: contracts.RecordStoragePersistent, Name: "shop/catalog", ScopeTypes: []string{"global"},
		Fields: map[string]contracts.RecordSelectorField{
			"record_type": {Type: contracts.RecordSelectorString}, "source_id": {Type: contracts.RecordSelectorString}, "scan_id": {Type: contracts.RecordSelectorString},
		},
	}}}
}

type Descriptor struct{}

func (Descriptor) ComponentDescriptor() contracts.ComponentDescriptor {
	return contracts.ComponentDescriptor{ID: "engine.shop", Kind: "engine", Version: 1, Dependencies: []string{"engine.website", "worker.github"}, AccessGroups: []string{"features"}}
}
