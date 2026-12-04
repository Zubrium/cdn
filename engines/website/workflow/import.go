package workflow

import (
	"encoding/json"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

const (
	FeatureImportFinalizeOperationID = "feature-import.finalize"
	FeatureImportFinalizeVersion     = 1
	FeatureImportFinalizeResult      = "website.feature-import-finalize/v1"
)

type FeatureImportFinalizePayload struct {
	JobID string `json:"job_id"`
}

type FeatureImportFinalizeOutcome struct {
	Format string `json:"format"`
	JobID  string `json:"job_id"`
	State  string `json:"state"`
}

func NewFeatureImportFinalizeChild(jobID string, maxAttempts int) (contracts.OperationTaskChild, error) {
	parsed, err := uuid.Parse(jobID)
	if err != nil || parsed == uuid.Nil || maxAttempts < 1 || maxAttempts > 100 {
		return contracts.OperationTaskChild{}, ErrInvalidPayload
	}
	emissionKey := "feature-import:finalize:" + parsed.String()
	payload, err := json.Marshal(FeatureImportFinalizePayload{JobID: parsed.String()})
	if err != nil {
		return contracts.OperationTaskChild{}, ErrInvalidPayload
	}
	return contracts.OperationTaskChild{
		OperationID: FeatureImportFinalizeOperationID,
		Version:     FeatureImportFinalizeVersion,
		EmissionKey: emissionKey,
		Payload:     payload,
		MaxAttempts: maxAttempts,
	}, nil
}
