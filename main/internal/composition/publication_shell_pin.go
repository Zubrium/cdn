package composition

import (
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func requirePublishedDocumentShellPin(revision int64, digest string, current contracts.PublicationDocumentShellState) error {
	if revision < 0 || !current.Valid() || current.Revision != revision || current.Digest != digest {
		return publication.ErrStale
	}
	return nil
}
