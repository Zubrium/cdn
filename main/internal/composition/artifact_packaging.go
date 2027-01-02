package composition

import (
	"context"
	"encoding/json"
	"fmt"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"io"
	"strings"
)

// encodeVerifiedArtifact accepts only a verified prerender manifest and
// constructs the immutable Router manifest without activating a route.
func encodeVerifiedArtifact(ctx context.Context, files contracts.CoreFileReader, sourceFileID, digest, locale string, limit int64) ([]byte, error) {
	if files == nil || limit < 1 {
		return nil, publication.ErrInvalid
	}
	reader, _, err := files.ReadFile(ctx, sourceFileID)
	if err != nil {
		return nil, fmt.Errorf("publication artifact read: %w", err)
	}
	defer reader.Close()

	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, fmt.Errorf("publication artifact read: %w", publication.ErrInvalid)
	}
	source, err := prerendercontract.VerifyManifest(data, digest)
	if err != nil || source.Locale != locale || len(source.Artifacts) == 0 {
		return nil, publication.ErrStale
	}
	manifest := featureruntime.ArtifactManifest{Format: "static-page-artifact/v1", Assets: map[string]featureruntime.ArtifactFile{}}
	for _, artifact := range source.Artifacts {
		entry := featureruntime.ArtifactFile{FileID: artifact.FileID, ContentType: artifact.MediaType,
			SHA256: artifact.SHA256, Size: artifact.Size}
		if artifact.FileID == "" || artifact.SHA256 == "" || artifact.Size < 1 {
			return nil, publication.ErrInvalid
		}
		if artifact.Path == "index.html" {
			if manifest.Document.FileID != "" {
				return nil, publication.ErrInvalid
			}
			manifest.Document = entry
			continue
		}
		if artifact.Path == "" || strings.Contains(artifact.Path, "..") {
			return nil, publication.ErrInvalid
		}
		// Generated resources are cacheable only when the URL identifies the
		// verified bytes. A new locale publication may reuse unversioned paths.
		switch artifact.Path {
		case "assets/runtime." + artifact.SHA256 + ".mjs",
			"assets/hydrate." + artifact.SHA256 + ".mjs",
			"theme." + artifact.SHA256 + ".css":
			entry.CacheClass = "immutable"
		}
		manifest.Assets[artifact.Path] = entry
	}
	if manifest.Document.FileID == "" {
		return nil, publication.ErrInvalid
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	manifest.Digest, err = featureruntime.ArtifactDigest(encoded)
	if err != nil {
		return nil, fmt.Errorf("publication artifact digest: %w", err)
	}
	encoded, err = json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}
