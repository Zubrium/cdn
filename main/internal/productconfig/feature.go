package productconfig

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type FeatureAPI interface {
	BeginFeatureImport(context.Context, contracts.AdminWebsiteImportFeatureRequest) (contracts.AdminWebsiteFeatureImport, error)
	GetFeatureImport(context.Context, string) (contracts.AdminWebsiteFeatureImport, error)
	GetFeatureVersion(context.Context, string, string) (contracts.AdminWebsiteFeatureVersion, error)
}
type Feature struct {
	API                       FeatureAPI
	PollInterval, WaitTimeout time.Duration
}

func FeatureDescriptor() (core.ConfigurationDescriptor, error) {
	d, err := descriptor("feature", "features", map[string]core.ConfigurationField{
		"source_file_id": scalar("string", true), "source_sha256": scalar("string", true), "consume_source": scalar("boolean", true),
	}, map[string]core.ConfigurationField{"id": scalar("string", true), "feature_key": scalar("string", true),
		"version": scalar("string", true), "digest": scalar("string", true)})
	d.Operations = []string{"create"}
	return d, err
}
func featureInput(v map[string]any) (contracts.AdminWebsiteImportFeatureRequest, bool) {
	id, a := v["source_file_id"].(string)
	digest, b := v["source_sha256"].(string)
	consume, c := v["consume_source"].(bool)
	raw, err := hex.DecodeString(digest)
	if !(a && b && c) || !consume || id == "" || len(raw) != 32 || err != nil || digest != strings.ToLower(digest) {
		return contracts.AdminWebsiteImportFeatureRequest{}, false
	}
	return contracts.AdminWebsiteImportFeatureRequest{SourceFileID: id, ExpectedSHA256: digest}, true
}
func (f *Feature) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "feature"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := featureInput(v); !ok {
		return diagnostic("INVALID_FEATURE_SOURCE", "source_file_id")
	}
	return nil
}
func (f *Feature) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	if f == nil || f.API == nil || id == "" {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	job, err := f.API.GetFeatureImport(ctx, id)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	if job.State != "ready" || !job.SourceDeleted || job.FeatureID == "" || job.Version == "" {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	version, err := f.API.GetFeatureVersion(ctx, job.FeatureID, job.Version)
	if err != nil || version.State != "ready" || version.Digest == "" {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"source_file_id": job.SourceFileID,
		"source_sha256": version.Digest, "consume_source": true}, Outputs: map[string]any{"id": job.ID,
		"feature_key": job.FeatureID, "version": job.Version, "digest": version.Digest}}, nil
}
func (f *Feature) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	req, ok := featureInput(c.Desired)
	if f == nil || f.API == nil || !ok || c.OperationID == "" || f.PollInterval <= 0 || f.WaitTimeout < f.PollInterval {
		return "", nil, core.ErrConfigurationRejected
	}
	req.IdempotencyKey = c.OperationID
	job, err := f.API.BeginFeatureImport(ctx, req)
	if err != nil {
		return "", nil, err
	}
	if job.ID == "" || job.SourceFileID != req.SourceFileID {
		return "", nil, contracts.ErrRecordUnavailable
	}
	wait, cancel := context.WithTimeout(ctx, f.WaitTimeout)
	defer cancel()
	ticker := time.NewTicker(f.PollInterval)
	defer ticker.Stop()
	for {
		switch job.State {
		case "ready":
			actual, err := f.ReadID(wait, job.ID)
			if err != nil {
				return "", nil, err
			}
			if actual.Value["source_sha256"] != req.ExpectedSHA256 {
				return "", nil, contracts.ErrRecordUnavailable
			}
			return job.ID, actual.Outputs, nil
		case "failed":
			return "", nil, errors.New("feature import failed")
		}
		select {
		case <-wait.Done():
			return "", nil, wait.Err()
		case <-ticker.C:
		}
		job, err = f.API.GetFeatureImport(wait, job.ID)
		if err != nil {
			return "", nil, err
		}
	}
}
func (*Feature) Update(context.Context, string, core.ConfigurationChange) (map[string]any, error) {
	return nil, core.ErrConfigurationRejected
}

var _ BoundDriver = (*Feature)(nil)
