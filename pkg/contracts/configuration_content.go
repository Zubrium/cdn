package contracts

// Configuration Content operations resolve trusted projections in composition.
// Callers cannot supply a model or page projection.
type ConfigurationContentScope struct {
	Locale string `json:"locale"`
	PageID string `json:"page_id"`
}
type ConfigurationContentRecords struct {
	Scope       ConfigurationContentScope             `json:"scope"`
	Request     AdminContentSaveWorkspaceDraftRequest `json:"request"`
	OperationID string                                `json:"operation_id"`
}
type ConfigurationContentSelections struct {
	Scope       ConfigurationContentScope             `json:"scope"`
	Request     AdminContentSavePageSelectionsRequest `json:"request"`
	OperationID string                                `json:"operation_id"`
}
type ConfigurationContentPublish struct {
	Scope       ConfigurationContentScope           `json:"scope"`
	Request     AdminContentPublishWorkspaceRequest `json:"request"`
	OperationID string                              `json:"operation_id"`
}

func ConfigurationContentReadOperation() Operation[ConfigurationContentScope, AdminContentWorkspace] {
	return Operation[ConfigurationContentScope, AdminContentWorkspace]{Key: Key{ID: "configuration.content.read", Version: 1}}
}
func ConfigurationContentRecordsOperation() Operation[ConfigurationContentRecords, AdminContentWorkspace] {
	return Operation[ConfigurationContentRecords, AdminContentWorkspace]{Key: Key{ID: "configuration.content.records", Version: 1}}
}
func ConfigurationContentSelectionsOperation() Operation[ConfigurationContentSelections, AdminContentWorkspace] {
	return Operation[ConfigurationContentSelections, AdminContentWorkspace]{Key: Key{ID: "configuration.content.selections", Version: 1}}
}
func ConfigurationContentPublishOperation() Operation[ConfigurationContentPublish, AdminContentWorkspace] {
	return Operation[ConfigurationContentPublish, AdminContentWorkspace]{Key: Key{ID: "configuration.content.publish", Version: 1}}
}

func ConfigurationContentHistoryOperation() Operation[ConfigurationContentScope, AdminContentHistoryPage] {
	return Operation[ConfigurationContentScope, AdminContentHistoryPage]{Key: Key{ID: "configuration.content.history", Version: 1}}
}
