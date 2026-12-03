package composition

import (
	contentapi "github.com/Zubrium/cdn/engines/content/presentation"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func contentBuildProjectionResponse(publication contentapi.PublishedContent) (contracts.ContentBuildProjectionResponse, error) {
	if publication.ContentRevision < 0 || publication.Records == nil || publication.Selections == nil {
		return contracts.ContentBuildProjectionResponse{}, contentapi.ErrUnavailable
	}
	digest, err := contracts.ContentSelectionDigest(publication.Selections)
	if err != nil {
		return contracts.ContentBuildProjectionResponse{}, contentapi.ErrUnavailable
	}
	contentDigest, err := contracts.ContentDataDigest(publication.Records, publication.Selections)
	if err != nil {
		return contracts.ContentBuildProjectionResponse{}, contentapi.ErrUnavailable
	}
	return contracts.ContentBuildProjectionResponse{
		PublicationRevision: publication.ContentRevision,
		SelectionDigest:     digest,
		ContentDigest:       contentDigest,
		Records:             publication.Records,
		Selections:          publication.Selections,
	}, nil
}
