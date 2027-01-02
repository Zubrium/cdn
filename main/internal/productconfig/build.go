package productconfig

import (
	"context"
	"fmt"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"time"
)

type Build struct {
	Bus                       contracts.Dispatcher
	PollInterval, WaitTimeout time.Duration
}

func BuildDescriptor() (core.ConfigurationDescriptor, error) {
	d, e := descriptor("build", "features", map[string]core.ConfigurationField{"snapshot_id": scalar("string", true), "snapshot_revision": scalar("number", true), "path": scalar("string", true), "locale": scalar("string", true), "content_revision": scalar("number", true)}, map[string]core.ConfigurationField{"id": scalar("string", true), "input_digest": scalar("string", true), "artifact_manifest_file_id": scalar("string", true)})
	d.Operations = []string{"create"}
	return d, e
}
func buildInput(v map[string]any) (contracts.AdminWebsiteBuildPathRequest, bool) {
	id, a := v["snapshot_id"].(string)
	rev, b := intValue(v["snapshot_revision"])
	path, c := v["path"].(string)
	locale, d := v["locale"].(string)
	content, e := intValue(v["content_revision"])
	canonical, err := contracts.NormalizePath(path)
	if !(a && b && c && d && e) || !validUUID(id) || rev < 1 || content < 1 || err != nil || canonical != path || !validLocale(locale) {
		return contracts.AdminWebsiteBuildPathRequest{}, false
	}
	return contracts.AdminWebsiteBuildPathRequest{SnapshotID: id, ExpectedSnapshotRevision: rev, Path: path, Locale: locale, ContentRevision: content}, true
}
func (h *Build) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "build"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := buildInput(v); !ok {
		return diagnostic("INVALID_BUILD", "")
	}
	return nil
}
func (h *Build) job(ctx context.Context, id string) (contracts.AdminWebsiteBuildJob, error) {
	if h == nil || h.Bus == nil || !validUUID(id) {
		return contracts.AdminWebsiteBuildJob{}, core.ErrConfigurationRejected
	}
	return contracts.Call(ctx, h.Bus, contracts.ConfigurationWebsiteBuildReadOperation(), contracts.AdminWebsiteIDRequest{ID: id})
}
func (h *Build) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	job, e := h.job(ctx, id)
	if e != nil {
		return core.ConfigurationActual{}, e
	}
	if !job.PathOnly || job.State != "ready" || job.ErrorCode != "" || job.ArtifactManifestFileID == "" || job.InputDigest == "" {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"snapshot_id": job.SnapshotID, "snapshot_revision": float64(job.SnapshotRevision), "path": job.RoutePath, "locale": job.Locale, "content_revision": float64(job.ContentRevision)}, Outputs: map[string]any{"id": job.ID, "input_digest": job.InputDigest, "artifact_manifest_file_id": job.ArtifactManifestFileID}}, nil
}
func (h *Build) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	req, ok := buildInput(c.Desired)
	if h == nil || h.Bus == nil || !ok || c.OperationID == "" || h.PollInterval <= 0 || h.WaitTimeout < h.PollInterval {
		return "", nil, core.ErrConfigurationRejected
	}
	job, e := contracts.Call(ctx, h.Bus, contracts.ConfigurationWebsiteBuildOperation(), contracts.ConfigurationWebsiteBuildRequest{Request: req, OperationID: c.OperationID})
	if e != nil {
		return "", nil, e
	}
	if job.ID == "" {
		return "", nil, contracts.ErrRecordUnavailable
	}
	wait, cancel := context.WithTimeout(ctx, h.WaitTimeout)
	defer cancel()
	ticker := time.NewTicker(h.PollInterval)
	defer ticker.Stop()
	for {
		if job.State == "failed" || job.ErrorCode != "" {
			return "", nil, fmt.Errorf("build failed (%s): %w", job.ErrorCode, contracts.ErrRecordUnavailable)
		}
		if job.State == "ready" {
			actual, e := h.ReadID(wait, job.ID)
			if e != nil {
				return "", nil, e
			}
			if !sameBuild(req, actual.Value) {
				return "", nil, contracts.ErrRecordUnavailable
			}
			return job.ID, actual.Outputs, nil
		}
		select {
		case <-wait.Done():
			return "", nil, wait.Err()
		case <-ticker.C:
		}
		job, e = h.job(wait, job.ID)
		if e != nil {
			return "", nil, e
		}
	}
}
func sameBuild(r contracts.AdminWebsiteBuildPathRequest, v map[string]any) bool {
	return v["snapshot_id"] == r.SnapshotID && v["snapshot_revision"] == float64(r.ExpectedSnapshotRevision) && v["path"] == r.Path && v["locale"] == r.Locale && v["content_revision"] == float64(r.ContentRevision)
}
func (*Build) Update(context.Context, string, core.ConfigurationChange) (map[string]any, error) {
	return nil, core.ErrConfigurationRejected
}

var _ BoundDriver = (*Build)(nil)
