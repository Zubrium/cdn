package contracts

import "github.com/Zubrium/cdn/pkg/contracts/featuretree"

func ConfigurationWebsiteValidateOperation() Operation[featuretree.PageConfig, struct{}] {
	return Operation[featuretree.PageConfig, struct{}]{Key: Key{ID: "configuration.website.validate", Version: 1}}
}

// ConfigurationWebsiteBuildRequest carries the operation identity across the
// serialized DataBus boundary. The native HTTP-oriented request excludes its
// idempotency key from JSON.
type ConfigurationWebsiteBuildRequest struct {
	Request     AdminWebsiteBuildPathRequest `json:"request"`
	OperationID string                       `json:"operation_id"`
}

func ConfigurationWebsiteBuildOperation() Operation[ConfigurationWebsiteBuildRequest, AdminWebsiteBuildJob] {
	return Operation[ConfigurationWebsiteBuildRequest, AdminWebsiteBuildJob]{Key: Key{ID: "configuration.website.build", Version: 1}}
}
func ConfigurationWebsiteBuildReadOperation() Operation[AdminWebsiteIDRequest, AdminWebsiteBuildJob] {
	return Operation[AdminWebsiteIDRequest, AdminWebsiteBuildJob]{Key: Key{ID: "configuration.website.build.read", Version: 1}}
}

type ConfigurationArtifactRef struct {
	BuildID string `json:"build_id"`
	FileID  string `json:"file_id"`
}
type ConfigurationArtifactCreate struct {
	BuildID     string `json:"build_id"`
	OperationID string `json:"operation_id"`
}
type ConfigurationArtifact struct {
	BuildID     string `json:"build_id"`
	FileID      string `json:"file_id"`
	Path        string `json:"path"`
	Locale      string `json:"locale"`
	InputDigest string `json:"input_digest"`
}

func ConfigurationArtifactReadOperation() Operation[ConfigurationArtifactRef, ConfigurationArtifact] {
	return Operation[ConfigurationArtifactRef, ConfigurationArtifact]{Key: Key{ID: "configuration.artifact.read", Version: 1}}
}
func ConfigurationArtifactCreateOperation() Operation[ConfigurationArtifactCreate, ConfigurationArtifact] {
	return Operation[ConfigurationArtifactCreate, ConfigurationArtifact]{Key: Key{ID: "configuration.artifact.create", Version: 1}}
}

func ConfigurationArtifactLookupOperation() Operation[ConfigurationRouteID, ConfigurationArtifact] {
	return Operation[ConfigurationRouteID, ConfigurationArtifact]{Key: Key{ID: "configuration.artifact.lookup", Version: 1}}
}
