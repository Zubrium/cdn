package contracts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
)

var ErrInvalidPublicationRequest = errors.New("invalid publication fan-out request")

var publicationDigestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// ContentPublicationTriggerKey preserves previously accepted keys while
// deriving a stable workflow key from shorter Content HTTP keys.
func ContentPublicationTriggerKey(key string) string {
	valid := len(key) >= 16 && len(key) <= 128
	for _, char := range key {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '.' || char == '_' || char == ':' || char == '-') {
			valid = false
			break
		}
	}
	if valid {
		return key
	}
	digest := sha256.Sum256([]byte(key))
	return "content-publish:" + hex.EncodeToString(digest[:])
}

// PublicationPublishRequest is the process-local trigger consumed by the
// trusted composition root. It carries no route, page, snapshot, artifact or
// operation identity; all of those remain server-owned.
type PublicationPublishRequest struct {
	Locale                     string `json:"locale"`
	ContentPublicationRevision int64  `json:"content_publication_revision"`
	SystemModelRevision        int64  `json:"system_model_revision,omitempty"`
	IdempotencyKey             string `json:"idempotency_key"`
}

type PublicationTargetResult struct {
	RouteID                string `json:"route_id"`
	Locale                 string `json:"locale"`
	State                  string `json:"state"`
	BuildID                string `json:"build_id,omitempty"`
	ArtifactManifestFileID string `json:"artifact_manifest_file_id,omitempty"`
	ErrorCode              string `json:"error_code,omitempty"`
}

type PublicationPublishResponse struct {
	RunID           string                    `json:"run_id"`
	WorkflowStarted bool                      `json:"workflow_started"`
	State           string                    `json:"state"`
	Targets         []PublicationTargetResult `json:"targets"`
}

type DocumentShellPublicationRequest struct {
	Revision       int64  `json:"revision"`
	Digest         string `json:"digest"`
	IdempotencyKey string `json:"idempotency_key"`
}

type DocumentShellPublicationStatusRequest struct {
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
}

type DocumentShellPublicationRetryRequest struct {
	Revision       int64  `json:"revision"`
	Digest         string `json:"digest"`
	RunID          string `json:"run_id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type DocumentShellPublicationRun struct {
	Revision        int64                     `json:"revision"`
	Digest          string                    `json:"digest"`
	Locale          string                    `json:"locale"`
	RunID           string                    `json:"run_id"`
	WorkflowStarted bool                      `json:"workflow_started"`
	State           string                    `json:"state"`
	ErrorCode       string                    `json:"error_code,omitempty"`
	Targets         []PublicationTargetResult `json:"targets"`
}

type DocumentShellPublicationResponse struct {
	Revision int64                         `json:"revision"`
	Digest   string                        `json:"digest"`
	Runs     []DocumentShellPublicationRun `json:"runs"`
}

type DocumentShellPublicationRunResponse struct {
	Run DocumentShellPublicationRun `json:"run"`
}

func DocumentShellPublicationOperation() Operation[DocumentShellPublicationRequest, DocumentShellPublicationResponse] {
	return Operation[DocumentShellPublicationRequest, DocumentShellPublicationResponse]{
		Key: Key{ID: "main.publication.document-shell.publish", Version: 1},
		Validate: func(request DocumentShellPublicationRequest) error {
			if request.Revision < 1 || !publicationDigestPattern.MatchString(request.Digest) || len(request.IdempotencyKey) < 16 || len(request.IdempotencyKey) > 128 {
				return ErrInvalidPublicationRequest
			}
			return nil
		},
	}
}

func DocumentShellPublicationStatusOperation() Operation[DocumentShellPublicationStatusRequest, DocumentShellPublicationResponse] {
	return Operation[DocumentShellPublicationStatusRequest, DocumentShellPublicationResponse]{
		Key: Key{ID: "main.publication.document-shell.status", Version: 1},
		Validate: func(request DocumentShellPublicationStatusRequest) error {
			if request.Revision < 1 || !publicationDigestPattern.MatchString(request.Digest) {
				return ErrInvalidPublicationRequest
			}
			return nil
		},
	}
}

func DocumentShellPublicationRetryOperation() Operation[DocumentShellPublicationRetryRequest, DocumentShellPublicationRunResponse] {
	return Operation[DocumentShellPublicationRetryRequest, DocumentShellPublicationRunResponse]{
		Key: Key{ID: "main.publication.document-shell.retry", Version: 1},
		Validate: func(request DocumentShellPublicationRetryRequest) error {
			if request.Revision < 1 || !publicationDigestPattern.MatchString(request.Digest) || !ValidWorkflowID(request.RunID) ||
				len(request.IdempotencyKey) < 16 || len(request.IdempotencyKey) > 128 {
				return ErrInvalidPublicationRequest
			}
			return nil
		},
	}
}

func PublicationPublishOperation() Operation[PublicationPublishRequest, PublicationPublishResponse] {
	return Operation[PublicationPublishRequest, PublicationPublishResponse]{
		Key: Key{ID: "main.publication.publish", Version: 1},
		Validate: func(request PublicationPublishRequest) error {
			if request.Locale == "" || len(request.Locale) > 64 || request.ContentPublicationRevision < 0 ||
				request.SystemModelRevision < 0 || len(request.IdempotencyKey) < 16 || len(request.IdempotencyKey) > 128 {
				return ErrInvalidPublicationRequest
			}
			return nil
		},
	}
}
