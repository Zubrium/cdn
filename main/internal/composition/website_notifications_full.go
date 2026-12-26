//go:build full && !devfixtures && !router

package composition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/workers/archive"
	"github.com/google/uuid"
)

func withFeatureImportFinalize(handler bus.TaskOperationHandler, maxAttempts int) bus.TaskOperationHandler {
	return func(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
		request, err := contracts.DecodePayload[archive.ImportRequest](task.Payload)
		if err != nil {
			return contracts.OperationOutcome{}, err
		}
		child, err := websiteworkflow.NewFeatureImportFinalizeChild(request.CorrelationID, maxAttempts)
		if err != nil {
			return contracts.OperationOutcome{}, err
		}
		outcome, err := handler(ctx, task)
		if err != nil {
			return contracts.OperationOutcome{}, err
		}
		outcome.Children = append(outcome.Children, child)
		return outcome, nil
	}
}

type featureImportFinalizeHandle struct{ component *coreComponent }

func (h featureImportFinalizeHandle) WorkerHandler(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
	payload, err := contracts.DecodePayload[websiteworkflow.FeatureImportFinalizePayload](task.Payload)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	if id, err := uuid.Parse(payload.JobID); err != nil || id == uuid.Nil {
		return contracts.OperationOutcome{}, contracts.ErrInvalidOperation
	}
	website, err := h.website()
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	authCtx, err := website.service.Authenticate(ctx, h.component.config.WebsiteAPI.ServiceCredential)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	job, err := website.service.GetFeatureImport(authCtx, payload.JobID)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	if job.State != "ready" && job.State != "failed" {
		return contracts.OperationOutcome{}, errors.New("feature import did not reach a terminal state")
	}
	result, err := json.Marshal(websiteworkflow.FeatureImportFinalizeOutcome{
		Format: websiteworkflow.FeatureImportFinalizeResult, JobID: job.ID, State: job.State,
	})
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	return contracts.OperationOutcome{Result: result}, nil
}

type mediaFinalizeHandle struct{ component *coreComponent }

func (h mediaFinalizeHandle) WorkerHandler(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
	payload, err := contracts.DecodePayload[websiteworkflow.MediaFinalizePayload](task.Payload)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	if id, err := uuid.Parse(payload.JobID); err != nil || id == uuid.Nil {
		return contracts.OperationOutcome{}, contracts.ErrInvalidOperation
	}
	website, err := h.website()
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	authCtx, err := website.service.Authenticate(ctx, h.component.config.WebsiteAPI.ServiceCredential)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	job, err := website.service.GetMediaJob(authCtx, payload.JobID)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	switch job.State {
	case "ready", "retryable_failed", "rejected", "cancelled":
	default:
		return contracts.OperationOutcome{}, errors.New("media job did not reach a terminal state")
	}
	result, err := json.Marshal(websiteworkflow.MediaFinalizeOutcome{
		Format: websiteworkflow.MediaFinalizeResult, JobID: job.ID, State: job.State,
	})
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	return contracts.OperationOutcome{Result: result}, nil
}

func (h featureImportFinalizeHandle) website() (*websiteEngineComponent, error) {
	if h.component == nil {
		return nil, errors.New("feature import finalizer is not initialized")
	}
	website := h.component.websiteHandle.Load()
	if website == nil || website.service == nil || h.component.config.WebsiteAPI.ServiceCredential == "" {
		return nil, fmt.Errorf("feature import finalizer: %w", contracts.ErrDispatcherUnavailable)
	}
	return website, nil
}

func (h mediaFinalizeHandle) website() (*websiteEngineComponent, error) {
	if h.component == nil {
		return nil, errors.New("media finalizer is not initialized")
	}
	website := h.component.websiteHandle.Load()
	if website == nil || website.service == nil || h.component.config.WebsiteAPI.ServiceCredential == "" {
		return nil, fmt.Errorf("media finalizer: %w", contracts.ErrDispatcherUnavailable)
	}
	return website, nil
}
