package productconfig

import (
	"context"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"strings"
)

type Artifact struct{ Bus contracts.Dispatcher }

func ArtifactDescriptor() (core.ConfigurationDescriptor, error) {
	d, e := descriptor("artifact_publish", "features", map[string]core.ConfigurationField{"build_id": scalar("string", true)}, map[string]core.ConfigurationField{"file_id": scalar("string", true), "path": scalar("string", true), "locale": scalar("string", true), "input_digest": scalar("string", true)})
	d.Operations = []string{"create"}
	return d, e
}
func (h *Artifact) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	_, ok := addressName(address, "artifact_publish")
	id, valid := v["build_id"].(string)
	if !ok || !valid || !validUUID(id) {
		return diagnostic("INVALID_ARTIFACT", "build_id")
	}
	return nil
}
func artifactActual(a contracts.ConfigurationArtifact) core.ConfigurationActual {
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"build_id": a.BuildID}, Outputs: map[string]any{"file_id": a.FileID, "path": a.Path, "locale": a.Locale, "input_digest": a.InputDigest}}
}
func (h *Artifact) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	build, file, ok := strings.Cut(id, "/")
	if h == nil || h.Bus == nil || !ok || !validUUID(build) || !validUUID(file) {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	a, e := contracts.Call(ctx, h.Bus, contracts.ConfigurationArtifactReadOperation(), contracts.ConfigurationArtifactRef{BuildID: build, FileID: file})
	return artifactActual(a), e
}
func (h *Artifact) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	id, ok := c.Desired["build_id"].(string)
	if h == nil || h.Bus == nil || !ok || !validUUID(id) || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	a, e := contracts.Call(ctx, h.Bus, contracts.ConfigurationArtifactCreateOperation(), contracts.ConfigurationArtifactCreate{BuildID: id, OperationID: c.OperationID})
	return a.BuildID + "/" + a.FileID, artifactActual(a).Outputs, e
}
func (*Artifact) Update(context.Context, string, core.ConfigurationChange) (map[string]any, error) {
	return nil, core.ErrConfigurationRejected
}

var _ BoundDriver = (*Artifact)(nil)
