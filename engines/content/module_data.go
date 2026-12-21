package content

import recorddata "github.com/Zubrium/cdn/pkg/contracts"

const moduleID = "content"

func RecordDescriptor() recorddata.RecordDescriptor {
	return recorddata.RecordDescriptor{
		OwnerID: moduleID,
		// Locale workspaces/history use global scope; selections are keyed by stable
		// page ID. page_snapshot remains registered only for the one-time legacy
		// selection cleanup performed by the Content repository migration.
		Namespaces: []recorddata.RecordNamespace{
			{Mode: recorddata.RecordStoragePersistent, Name: "content/workspaces", ScopeTypes: []string{"global", "page", "page_snapshot"}, Fields: map[string]recorddata.RecordSelectorField{
				"record_type": {Type: recorddata.RecordSelectorString}, "content_revision": {Type: recorddata.RecordSelectorNumber},
				"locale": {Type: recorddata.RecordSelectorString}, "page_id": {Type: recorddata.RecordSelectorString}, "page_snapshot_id": {Type: recorddata.RecordSelectorString},
			}},
		},
	}
}
