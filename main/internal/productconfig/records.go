package productconfig

import "github.com/Zubrium/cdn/pkg/contracts"

// RecordDescriptor declares the durable bindings owned by the configuration API.
func RecordDescriptor() contracts.RecordDescriptor {
	return contracts.RecordDescriptor{OwnerID: "configuration", Namespaces: []contracts.RecordNamespace{{
		Mode: contracts.RecordStoragePersistent, Name: "configuration/bindings",
		ScopeTypes: []string{"global"}, Fields: map[string]contracts.RecordSelectorField{},
	}}}
}
