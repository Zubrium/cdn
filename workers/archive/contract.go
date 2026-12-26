// Package archive implements bounded ZIP inspection and the fail-closed
// boundary for importing archives into Core.
package archive

import (
	"context"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
)

const (
	DataModuleID                 = "worker.archive"
	DataNamespace                = "imports"
	DataScopeType                = "task"
	DataPayloadVersion           = 1
	OperationID                  = "feature-import"
	FeatureImportContractVersion = 1
)

type Descriptor struct{}

func (Descriptor) ComponentDescriptor() recorddata.ComponentDescriptor { return ComponentDescriptor() }
func (Descriptor) DataDescriptor() recorddata.RecordDescriptor         { return DataDescriptor() }

var (
	_ recorddata.ComponentDescriptorProvider = Descriptor{}
)

func ComponentDescriptor() recorddata.ComponentDescriptor {
	return recorddata.ComponentDescriptor{ID: DataModuleID, Kind: "worker", Version: 1,
		Operations: []recorddata.ComponentOperation{
			{ID: OperationID, ContractVersion: FeatureImportContractVersion},
		}}
}

func DataDescriptor() recorddata.RecordDescriptor {
	return recorddata.RecordDescriptor{OwnerID: DataModuleID, Namespaces: []recorddata.RecordNamespace{{
		Mode: recorddata.RecordStoragePersistent, Name: DataNamespace, ScopeTypes: []string{DataScopeType},
	}}}
}

// Request contains opaque Core identifiers prepared by trusted composition.
// It never accepts access groups, filenames, or storage paths from visitors.
type Request struct {
	TaskID       string `json:"job_id"` // Task.ID is authoritative.
	SourceFileID string `json:"source_file_id"`
}

// ImportRequest carries an opaque caller-owned correlation ID. Archive does not
// interpret it; composition uses it to complete the Website import record.
type ImportRequest struct {
	CorrelationID string `json:"correlation_id"`
	SourceFileID  string `json:"source_file_id"`
}

// Result's Ready flag remains false until the durable import state can prove
// that every output and target FileSet membership has been reconciled.
type Result struct {
	Ready   bool     `json:"ready"`
	FileIDs []string `json:"file_ids,omitempty"`
}

type Worker interface {
	Import(context.Context, Request) (Result, error)
}
