package composition

import (
	"errors"
	"testing"

	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestRequirePublishedDocumentShellPin(t *testing.T) {
	const digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tests := []struct {
		name    string
		current contracts.PublicationDocumentShellState
		wantErr error
	}{
		{name: "current pin", current: contracts.PublicationDocumentShellState{Revision: 3, Digest: digest}},
		{name: "newer revision", current: contracts.PublicationDocumentShellState{Revision: 4, Digest: digest}, wantErr: publication.ErrStale},
		{name: "different digest", current: contracts.PublicationDocumentShellState{Revision: 3, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}, wantErr: publication.ErrStale},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := requirePublishedDocumentShellPin(3, digest, test.current)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("pin check error = %v, want %v", err, test.wantErr)
			}
		})
	}
}
