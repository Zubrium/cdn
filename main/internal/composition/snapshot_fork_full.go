//go:build full && !devfixtures && !router

package composition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

type snapshotForkWorkflowStarter struct{ dispatcher contracts.Dispatcher }

func snapshotForkStageError(stage string, err error) error {
	if err == nil {
		return nil
	}
	if stage == "" {
		return err
	}
	return fmt.Errorf("website snapshot fork %s: %w", stage, err)
}

func (s snapshotForkWorkflowStarter) Start(ctx context.Context, request contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	if s.dispatcher == nil {
		return contracts.WorkflowStartReceipt{}, contracts.ErrInvalidOperation
	}
	return contracts.CallWorkflowStart(ctx, s.dispatcher, request)
}

type snapshotForkWebsiteFinalizerHandle struct{ component *coreComponent }

func (h snapshotForkWebsiteFinalizerHandle) WorkerHandler(ctx context.Context, task contracts.OperationTask) (contracts.OperationOutcome, error) {
	payload, err := contracts.DecodePayload[websiteworkflow.ForkFinalizePayload](task.Payload)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	if _, err := uuid.Parse(payload.SnapshotID); err != nil || payload.ExpectedRevision < 1 {
		return contracts.OperationOutcome{}, websiteworkflow.ErrInvalidPayload
	}
	snapshot, err := h.MarkSnapshotReady(ctx, payload.SnapshotID, payload.ExpectedRevision)
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	result, err := json.Marshal(websiteworkflow.ForkFinalizeResult{
		Format: websiteworkflow.ForkRootFormat, SnapshotID: payload.SnapshotID,
		Revision: snapshot.Revision,
	})
	if err != nil {
		return contracts.OperationOutcome{}, err
	}
	return contracts.OperationOutcome{Result: result}, nil
}

func (h snapshotForkWebsiteFinalizerHandle) MarkSnapshotReady(ctx context.Context, snapshotID string, expectedRevision int64) (websiteapi.Snapshot, error) {
	if h.component == nil {
		return websiteapi.Snapshot{}, snapshotForkStageError("resolve Core component", errors.New("website fork dependency is not initialized"))
	}
	website := h.component.websiteHandle.Load()
	if website == nil || website.service == nil {
		return websiteapi.Snapshot{}, snapshotForkStageError("resolve Website service", errors.New("website fork dependency is not initialized"))
	}
	credential := h.component.config.ContentAPI.ServiceCredential
	if credential == "" {
		return websiteapi.Snapshot{}, snapshotForkStageError("resolve Website credential", errors.New("website service credential is not configured"))
	}
	authCtx, err := website.service.Authenticate(ctx, credential)
	if err != nil {
		return websiteapi.Snapshot{}, snapshotForkStageError("authenticate Website service", err)
	}
	snapshot, err := website.service.MarkSnapshotReady(authCtx, snapshotID, expectedRevision)
	if err != nil {
		return websiteapi.Snapshot{}, snapshotForkStageError("mark child snapshot ready", err)
	}
	return snapshot, nil
}
