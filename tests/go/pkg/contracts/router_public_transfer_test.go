package contracts

import (
	"testing"

	"github.com/google/uuid"
)

func TestPublicLoaderTransferValidation(t *testing.T) {
	part := PublicLoaderStagedPart{Number: 1, Size: 5, SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ObjectID: uuid.NewString()}
	for _, tc := range []struct {
		mode     PublicLoaderTransferMode
		expected int
		parts    []PublicLoaderStagedPart
		valid    bool
	}{
		{PublicLoaderTransferDirect, 0, nil, true},
		{PublicLoaderTransferDirect, 1, nil, true},
		{PublicLoaderTransferDirect, 2, nil, false},
		{PublicLoaderTransferDirect, 1, []PublicLoaderStagedPart{part}, false},
		{PublicLoaderTransferStaged, 1, []PublicLoaderStagedPart{part}, true},
		{PublicLoaderTransferStaged, 1, nil, false},
		{"", 0, nil, false},
		{"unknown", 0, nil, false},
	} {
		session := PublicLoaderUploadSession{ID: uuid.NewString(), State: "uploading", PartSize: 5, ExpectedParts: tc.expected, TransferMode: tc.mode, StagedParts: tc.parts}
		if (session.Validate() == nil) != tc.valid {
			t.Errorf("session=%+v valid=%t", session, tc.valid)
		}
	}
}
