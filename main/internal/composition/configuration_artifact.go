package composition

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	website "github.com/Zubrium/cdn/engines/website/application"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
	"strings"
)

// configurationArtifactService packages a completed path build. It never
// changes Router. The Core file request key makes publication replay-safe.
type configurationArtifactService struct {
	website    *website.Service
	files      contracts.CoreFiles
	credential string
	limit      int64
}

func (s *configurationArtifactService) build(ctx context.Context, id string) (contracts.AdminWebsiteBuildJob, error) {
	u, e := uuid.Parse(id)
	if e != nil || u == uuid.Nil || u.String() != id {
		return contracts.AdminWebsiteBuildJob{}, contracts.ErrAdminWebsiteInvalid
	}
	ctx, e = s.website.Authenticate(ctx, s.credential)
	if e != nil {
		return contracts.AdminWebsiteBuildJob{}, e
	}
	job, e := s.website.GetBuild(ctx, id)
	if e != nil {
		return job, e
	}
	if !job.PathOnly || job.State != "ready" || job.ErrorCode != "" || job.InputDigest == "" || job.ArtifactManifestFileID == "" {
		return job, contracts.ErrAdminWebsiteConflict
	}
	return job, nil
}
func (s *configurationArtifactService) Read(ctx context.Context, r contracts.ConfigurationArtifactRef) (contracts.ConfigurationArtifact, error) {
	job, e := s.build(ctx, r.BuildID)
	if e != nil {
		return contracts.ConfigurationArtifact{}, e
	}
	id, e := uuid.Parse(r.FileID)
	if e != nil || id == uuid.Nil || id.String() != r.FileID {
		return contracts.ConfigurationArtifact{}, contracts.ErrAdminWebsiteInvalid
	}
	data, e := encodeVerifiedArtifact(ctx, s.files, job.ArtifactManifestFileID, job.InputDigest, job.Locale, s.limit)
	if e != nil {
		return contracts.ConfigurationArtifact{}, e
	}
	sum := sha256.Sum256(data)
	file, e := s.files.StatFile(ctx, r.FileID)
	if e != nil {
		return contracts.ConfigurationArtifact{}, e
	}
	if file.Metadata["record_type"] != "publication_artifact" || file.Metadata["build_id"] != job.ID || file.Metadata["route_path"] != job.RoutePath || file.Metadata["locale"] != job.Locale || file.Size != int64(len(data)) || !strings.EqualFold(file.SHA256, hex.EncodeToString(sum[:])) || file.ContentType != "application/json" {
		return contracts.ConfigurationArtifact{}, contracts.ErrRecordUnavailable
	}
	return contracts.ConfigurationArtifact{BuildID: job.ID, FileID: r.FileID, Path: job.RoutePath, Locale: job.Locale, InputDigest: job.InputDigest}, nil
}
func (s *configurationArtifactService) Publish(ctx context.Context, r contracts.ConfigurationArtifactCreate) (contracts.ConfigurationArtifact, error) {
	if r.OperationID == "" {
		return contracts.ConfigurationArtifact{}, contracts.ErrAdminWebsiteInvalid
	}
	job, e := s.build(ctx, r.BuildID)
	if e != nil {
		return contracts.ConfigurationArtifact{}, e
	}
	data, e := encodeVerifiedArtifact(ctx, s.files, job.ArtifactManifestFileID, job.InputDigest, job.Locale, s.limit)
	if e != nil {
		return contracts.ConfigurationArtifact{}, e
	}
	sum := sha256.Sum256(data)
	key := uuid.NewSHA1(uuid.NameSpaceURL, []byte("configuration-artifact/"+r.OperationID)).String()
	id, e := s.files.CreateFileVerified(ctx, key, []string{"features"}, map[string]string{"artifact_path": "manifest.json", "record_type": "publication_artifact", "build_id": job.ID, "route_path": job.RoutePath, "locale": job.Locale}, "application/json", int64(len(data)), hex.EncodeToString(sum[:]), bytes.NewReader(data))
	if e != nil {
		return contracts.ConfigurationArtifact{}, e
	}
	return s.Read(ctx, contracts.ConfigurationArtifactRef{BuildID: job.ID, FileID: id})
}

func (s *configurationArtifactService) Lookup(ctx context.Context, r contracts.ConfigurationRouteID) (contracts.ConfigurationArtifact, error) {
	id, e := uuid.Parse(r.ID)
	if e != nil || id == uuid.Nil || id.String() != r.ID {
		return contracts.ConfigurationArtifact{}, contracts.ErrAdminWebsiteInvalid
	}
	file, e := s.files.StatFile(ctx, r.ID)
	if e != nil {
		return contracts.ConfigurationArtifact{}, e
	}
	if file.Metadata["record_type"] != "publication_artifact" || file.Metadata["build_id"] == "" {
		return contracts.ConfigurationArtifact{}, contracts.ErrRecordUnavailable
	}
	return s.Read(ctx, contracts.ConfigurationArtifactRef{BuildID: file.Metadata["build_id"], FileID: r.ID})
}
