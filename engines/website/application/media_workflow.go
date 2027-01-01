package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	"github.com/google/uuid"
)

const (
	mediaPayloadVersion   = 1
	mediaStateQueued      = "queued"
	mediaStateRunning     = "running"
	mediaStateReady       = "ready"
	mediaStateRetryFailed = "retryable_failed"
	mediaStateRejected    = "rejected"
	mediaStateCancelled   = "cancelled"

	mediaRootFormat      = "website.media-root/v1"
	mediaWorkerResultVer = 2
	mediaWorkerComponent = "worker.media"
	mediaWorkerOperation = "derivative"
	mediaMaxTaskResults  = 16
)

var errMediaInvalidResult = errors.New("invalid media workflow result")

type mediaOutputRecord struct {
	FileID      string `json:"file_id"`
	Checksum    string `json:"checksum"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

type mediaJobRecord struct {
	ID                   string                       `json:"id"`
	InitiatorPrincipalID string                       `json:"initiator_principal_id,omitempty"`
	SnapshotID           string                       `json:"snapshot_id,omitempty"`
	PlacementID          string                       `json:"placement_id,omitempty"`
	FieldPath            string                       `json:"field_path"`
	SourceFileID         string                       `json:"source_file_id"`
	SourceSHA256         string                       `json:"source_sha256"`
	FeatureID            string                       `json:"feature_id"`
	Version              string                       `json:"version"`
	ProfileDigest        string                       `json:"profile_digest"`
	ProcessorVersion     string                       `json:"processor_version"`
	Profile              json.RawMessage              `json:"profile"`
	Outputs              []string                     `json:"outputs"`
	Fingerprint          string                       `json:"fingerprint"`
	State                string                       `json:"state"`
	WorkflowID           string                       `json:"workflow_id,omitempty"`
	RootTaskID           string                       `json:"root_task_id,omitempty"`
	TaskIDs              map[string]string            `json:"task_ids,omitempty"`
	ReadyOutputs         map[string]mediaOutputRecord `json:"ready_outputs,omitempty"`
	ErrorCode            string                       `json:"error_code,omitempty"`
	Revision             int64                        `json:"revision"`
	CreatedAt            time.Time                    `json:"created_at"`
	UpdatedAt            time.Time                    `json:"updated_at"`
}

type mediaState struct {
	record   mediaJobRecord
	key      recorddata.RecordKey
	revision int64
}

type mediaIndex struct {
	RecordType       string `json:"record_type"`
	State            string `json:"state"`
	SourceFileID     string `json:"source_file_id,omitempty"`
	ProfileDigest    string `json:"profile_digest,omitempty"`
	ProcessorVersion string `json:"processor_version,omitempty"`
	Revision         int64  `json:"revision"`
}

type mediaReceipt struct {
	RecordType       string `json:"record_type"`
	JobID            string `json:"job_id"`
	Fingerprint      string `json:"fingerprint"`
	ProfileDigest    string `json:"profile_digest,omitempty"`
	ProcessorVersion string `json:"processor_version,omitempty"`
	State            string `json:"state"`
}

type mediaPreparedRecord struct {
	RecordType       string                       `json:"record_type"`
	SourceFileID     string                       `json:"source_file_id"`
	SourceSHA256     string                       `json:"source_sha256"`
	ProfileDigest    string                       `json:"profile_digest"`
	ProcessorVersion string                       `json:"processor_version"`
	Outputs          map[string]mediaOutputRecord `json:"outputs"`
}

type mediaWorkflowPayload struct {
	Version          int             `json:"version"`
	JobID            string          `json:"job_id"`
	SnapshotID       string          `json:"snapshot_id,omitempty"`
	PlacementID      string          `json:"placement_id,omitempty"`
	FeatureKey       string          `json:"feature_key,omitempty"`
	FeatureVersion   string          `json:"feature_version,omitempty"`
	FieldPath        string          `json:"field_path"`
	SourceFileID     string          `json:"source_file_id"`
	SourceSHA256     string          `json:"source_sha256"`
	ProfileDigest    string          `json:"profile_digest"`
	ProcessorVersion string          `json:"processor_version"`
	Profile          json.RawMessage `json:"profile"`
	Outputs          []string        `json:"outputs"`
	InputDigest      string          `json:"input_digest"`
}

type mediaRootResult struct {
	Format           string            `json:"format"`
	JobID            string            `json:"job_id"`
	ProfileDigest    string            `json:"profile_digest"`
	ProcessorVersion string            `json:"processor_version"`
	InputDigest      string            `json:"input_digest"`
	OutputNames      []string          `json:"output_names"`
	EmissionKeys     map[string]string `json:"emission_keys"`
}

type mediaWorkerResult struct {
	Version          int    `json:"version"`
	Ready            bool   `json:"ready"`
	OutputName       string `json:"output_name"`
	FileID           string `json:"file_id"`
	Checksum         string `json:"checksum"`
	ContentType      string `json:"content_type"`
	Size             int64  `json:"size"`
	ProfileDigest    string `json:"profile_digest"`
	ProcessorVersion string `json:"processor_version"`
	Fingerprint      string `json:"fingerprint"`
}

// CreateMediaDerivative resolves x-media from a ready catalog build, addressed
// directly for an unsaved placement or pinned by a ready snapshot.
func (s *Service) CreateMediaDerivative(ctx context.Context, request websiteapi.CreateDerivativeRequest) (websiteapi.MediaJob, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return websiteapi.MediaJob{}, err
	}
	if err := s.requireCoordinatorWrite(ctx); err != nil {
		return websiteapi.MediaJob{}, err
	}
	if _, err := s.MediaSandbox(); err != nil {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}
	if !validInterface(s.config.MediaWorkflow) || !validInterface(s.config.MediaFiles) ||
		!identifierPattern.MatchString(s.config.MediaOperationID) || s.config.MediaContractVersion < 1 ||
		!identifierPattern.MatchString(s.config.MediaProcessorVersion) {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}

	snapshotID := strings.ToLower(strings.TrimSpace(request.SnapshotID))
	placementID := strings.ToLower(strings.TrimSpace(request.PlacementID))
	sourceID := strings.ToLower(strings.TrimSpace(request.SourceFileID))
	if !mediaprofile.ValidPreparationTarget(snapshotID, placementID, request.FeatureKey, request.FeatureVersion) ||
		(request.SchemaKind != "arguments" && request.SchemaKind != "dataInputs") || !validMediaFieldPath(request.FieldPath) || !snapshotIDPattern.MatchString(sourceID) ||
		!snapshotIdempotencyKeyPattern.MatchString(request.IdempotencyKey) {
		return websiteapi.MediaJob{}, websiteapi.ErrInvalid
	}
	featureID, version := request.FeatureKey, request.FeatureVersion
	if snapshotID != "" {
		var err error
		featureID, version, err = s.mediaPlacementFeature(ctx, snapshotID, placementID)
		if err != nil {
			return websiteapi.MediaJob{}, err
		}
	}
	featureRecord, err := s.store.Get(ctx, websiterepo.FeatureVersionKey(featureID, version))
	if err != nil {
		return websiteapi.MediaJob{}, mapCoreError(err)
	}
	var catalog featureVersionRecord
	if featureRecord.PayloadVersion != importPayloadVersion || json.Unmarshal(featureRecord.Payload, &catalog) != nil ||
		catalog.FeatureID != featureID || catalog.Version != version || catalog.State != importStateReady || len(catalog.Manifest) == 0 {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}
	files := make(map[string]struct{}, len(catalog.Files))
	for name := range catalog.Files {
		files[name] = struct{}{}
	}
	profile, err := featureruntime.ResolveMediaProfile(catalog.Manifest, files, request.SchemaKind, request.FieldPath)
	if err != nil {
		return websiteapi.MediaJob{}, websiteapi.ErrInvalid
	}
	profileDigest, err := mediaprofile.Digest(profile, s.config.MediaProcessorVersion)
	if err != nil || !sha256HexPattern.MatchString(profileDigest) {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}
	outputNames := mediaprofile.Outputs(profile)
	if len(outputNames) < 1 || len(outputNames) > mediaprofile.MaxRenditions+1 || len(outputNames) > mediaMaxTaskResults {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}
	profileJSON, err := json.Marshal(profile)
	if err != nil || len(profileJSON) == 0 {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}

	session, ok := importSession(ctx)
	if !ok {
		return websiteapi.MediaJob{}, websiteapi.ErrUnauthorized
	}
	source, err := s.config.MediaFiles.StatFile(ctx, session, sourceID)
	if err != nil {
		return websiteapi.MediaJob{}, mapCoreError(err)
	}
	if source.ID != sourceID || !sha256HexPattern.MatchString(source.SHA256) || source.Size <= 0 {
		return websiteapi.MediaJob{}, websiteapi.ErrInvalid
	}
	var fingerprint string
	if snapshotID == "" {
		fingerprint, err = mediaFingerprint("catalog", request.SchemaKind, sourceID, strings.ToLower(source.SHA256),
			featureID, version, request.FieldPath, profileDigest, s.config.MediaProcessorVersion)
	} else {
		fingerprint, err = mediaRequestFingerprint(request.SchemaKind, sourceID, strings.ToLower(source.SHA256),
			snapshotID, placementID, request.FieldPath, profileDigest, s.config.MediaProcessorVersion)
	}
	if err != nil {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}
	fingerprintKey := websiterepo.MediaIdempotencyKey("fingerprint/" + fingerprint)
	callerKey := websiterepo.MediaIdempotencyKey("caller/" + request.IdempotencyKey)
	if existingID, found, err := s.lookupMediaRequest(ctx, callerKey, fingerprintKey, fingerprint, profileDigest, s.config.MediaProcessorVersion); err != nil {
		return websiteapi.MediaJob{}, err
	} else if found {
		return s.loadMediaJob(ctx, existingID)
	}
	if s.store.MaxBatchSize() < 3 {
		return websiteapi.MediaJob{}, websiteapi.ErrTooLarge
	}

	jobID := uuid.NewString()
	now := time.Now().UTC()
	record := mediaJobRecord{
		ID: jobID, InitiatorPrincipalID: principalIDFromContext(ctx), SnapshotID: snapshotID, PlacementID: placementID, FieldPath: request.FieldPath,
		SourceFileID: sourceID, SourceSHA256: strings.ToLower(source.SHA256), FeatureID: featureID, Version: version,
		ProfileDigest: profileDigest, ProcessorVersion: s.config.MediaProcessorVersion, Profile: profileJSON,
		Outputs: outputNames, Fingerprint: fingerprint, State: mediaStateQueued, Revision: 1, CreatedAt: now, UpdatedAt: now,
	}
	jobKey := websiterepo.MediaJobKey(jobID)
	payload, index, err := mediaModuleDataValue(record, 1)
	if err != nil {
		return websiteapi.MediaJob{}, err
	}
	fingerprintReceipt, err := mediaReceiptValue(fingerprint, jobID, profileDigest, s.config.MediaProcessorVersion)
	if err != nil {
		return websiteapi.MediaJob{}, err
	}
	callerReceipt, err := mediaReceiptValue("", jobID, profileDigest, s.config.MediaProcessorVersion)
	if err != nil {
		return websiteapi.MediaJob{}, err
	}
	mutations := []recorddata.RecordMutation{
		{Key: jobKey, ExpectedRevision: 0, Value: &recorddata.RecordValue{Payload: payload, PayloadVersion: mediaPayloadVersion, IndexData: index}},
		{Key: fingerprintKey, ExpectedRevision: 0, Value: fingerprintReceipt},
		{Key: callerKey, ExpectedRevision: 0, Value: callerReceipt},
	}
	if err := s.store.Batch(ctx, mutations); err != nil {
		mapped := mapCoreError(err)
		if errors.Is(mapped, websiteapi.ErrConflict) {
			if existingID, found, readErr := s.lookupMediaRequest(ctx, callerKey, fingerprintKey, fingerprint, profileDigest, s.config.MediaProcessorVersion); readErr != nil {
				return websiteapi.MediaJob{}, readErr
			} else if found {
				return s.loadMediaJob(ctx, existingID)
			}
		}
		return websiteapi.MediaJob{}, mapped
	}
	// Core assigns an opaque revision to every committed record. The first CAS
	// after creation must use that revision, never the payload's initial value.
	stored, err := s.store.Get(ctx, jobKey)
	if err != nil || stored.Revision < 1 {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}
	revision := stored.Revision
	record.Revision = revision
	state := mediaState{record: record, key: jobKey, revision: revision}
	state, err = s.ensureMediaWorkflowStarted(ctx, state)
	if err != nil {
		return mediaJobFromRecord(state.record), err
	}
	return mediaJobFromRecord(state.record), nil
}

// ensureMediaWorkflowStarted replays Coordinator Start with the persisted
// idempotency key whenever a durable queued job has no acknowledged receipt.
// A transient Start error leaves the job queued so the next poll can recover a
// Coordinator commit whose response was lost.
func (s *Service) ensureMediaWorkflowStarted(ctx context.Context, state mediaState) (mediaState, error) {
	if state.record.State != mediaStateQueued {
		return state, nil
	}
	if state.record.WorkflowID != "" || state.record.RootTaskID != "" {
		if state.record.WorkflowID == "" || state.record.RootTaskID == "" {
			return state, websiteapi.ErrUnavailable
		}
		return state, nil
	}
	payload, err := mediaWorkflowPayloadForRecord(state.record)
	if err != nil {
		return state, websiteapi.ErrUnavailable
	}
	startPayload, err := json.Marshal(payload)
	if err != nil || len(startPayload) == 0 || len(startPayload) > s.store.MaxPayloadBytes() {
		return state, websiteapi.ErrUnavailable
	}
	receipt, err := s.config.MediaWorkflow.Start(ctx, platform.WorkflowStartRequest{
		OperationID: s.config.MediaOperationID, ContractVersion: s.config.MediaContractVersion,
		IdempotencyKey: "media/" + state.record.ID, Payload: startPayload,
	})
	if err != nil {
		return state, nil
	}
	if receipt.WorkflowID == uuid.Nil || receipt.RootTaskID == uuid.Nil {
		return state, websiteapi.ErrUnavailable
	}
	updated := state.record
	updated.State = mediaStateRunning
	updated.WorkflowID = receipt.WorkflowID.String()
	updated.RootTaskID = receipt.RootTaskID.String()
	updated.UpdatedAt = time.Now().UTC()
	if err := s.putMediaRecord(ctx, state.key, state.revision, updated); err != nil {
		current, loadErr := s.loadMediaState(ctx, state.record.ID)
		if loadErr != nil {
			return state, nil
		}
		if current.record.State == mediaStateRunning && current.record.WorkflowID == updated.WorkflowID &&
			current.record.RootTaskID == updated.RootTaskID {
			return current, nil
		}
		if current.record.State == mediaStateQueued && current.record.WorkflowID == "" && current.record.RootTaskID == "" {
			return current, nil
		}
		return current, websiteapi.ErrConflict
	}
	current, err := s.loadMediaState(ctx, state.record.ID)
	if err != nil {
		return mediaState{record: updated, key: state.key, revision: state.revision}, nil
	}
	if current.record.State != mediaStateRunning || current.record.WorkflowID != updated.WorkflowID ||
		current.record.RootTaskID != updated.RootTaskID {
		return current, websiteapi.ErrConflict
	}
	s.publishMediaStateChanged(ctx, current.record)
	return current, nil
}

func mediaWorkflowPayloadForRecord(record mediaJobRecord) (mediaWorkflowPayload, error) {
	profile, err := mediaprofile.ValidateProfile(record.Profile)
	if err != nil {
		return mediaWorkflowPayload{}, err
	}
	canonicalProfile, err := json.Marshal(profile)
	if err != nil {
		return mediaWorkflowPayload{}, err
	}
	featureKey, featureVersion := "", ""
	if record.SnapshotID == "" {
		featureKey, featureVersion = record.FeatureID, record.Version
	}
	return mediaWorkflowPayload{
		Version: mediaPayloadVersion, JobID: record.ID, SnapshotID: record.SnapshotID,
		PlacementID: record.PlacementID, FeatureKey: featureKey, FeatureVersion: featureVersion,
		FieldPath: record.FieldPath, SourceFileID: record.SourceFileID,
		SourceSHA256: record.SourceSHA256, ProfileDigest: record.ProfileDigest,
		ProcessorVersion: record.ProcessorVersion, Profile: canonicalProfile,
		Outputs: record.Outputs, InputDigest: record.Fingerprint,
	}, nil
}

func (s *Service) mediaPlacementFeature(ctx context.Context, snapshotID, placementID string) (string, string, error) {
	snapshot, err := s.GetSnapshot(ctx, snapshotID)
	if err != nil {
		return "", "", err
	}
	if snapshot.State != "ready" || snapshot.Payload == nil {
		return "", "", websiteapi.ErrConflict
	}
	page, err := snapshotPageFromConfig(snapshot.Payload.Config)
	if err != nil {
		return "", "", websiteapi.ErrUnavailable
	}
	for _, placement := range page.Placements {
		if !strings.EqualFold(placement.ID, placementID) {
			continue
		}
		if placement.Build == nil || !identifierPattern.MatchString(placement.Build.FeatureKey) ||
			!featureVersionPattern.MatchString(placement.Build.Version) {
			return "", "", websiteapi.ErrInvalid
		}
		key, version := placement.Build.FeatureKey, placement.Build.Version
		if snapshot.FeaturePins[key] != version {
			return "", "", websiteapi.ErrConflict
		}
		return key, version, nil
	}
	return "", "", websiteapi.ErrInvalid
}

// GetMediaJob reconciles one durable media job. Outputs are exposed only after
// every child task has been verified; transient coordinator reads never mutate
// the job or its previous field value.
func (s *Service) GetMediaJob(ctx context.Context, jobID string) (websiteapi.MediaJob, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelRead); err != nil {
		return websiteapi.MediaJob{}, err
	}
	if !validInterface(s.config.MediaWorkflow) || !validInterface(s.config.MediaFiles) {
		return websiteapi.MediaJob{}, websiteapi.ErrUnavailable
	}
	state, err := s.loadMediaState(ctx, jobID)
	if err != nil {
		return websiteapi.MediaJob{}, mediaReconciliationError("media_load", err)
	}
	switch state.record.State {
	case mediaStateReady:
		if err := s.ensurePreparedMedia(ctx, state); err != nil {
			return websiteapi.MediaJob{}, err
		}
		return mediaJobFromRecord(state.record), nil
	case mediaStateRejected, mediaStateCancelled, mediaStateRetryFailed:
		return mediaJobFromRecord(state.record), nil
	}
	if state.record.State == mediaStateQueued {
		state, err = s.ensureMediaWorkflowStarted(ctx, state)
		if err != nil {
			return websiteapi.MediaJob{}, err
		}
		if state.record.State == mediaStateQueued {
			return mediaJobFromRecord(state.record), nil
		}
	}
	workflowID, err := uuid.Parse(state.record.WorkflowID)
	if err != nil || workflowID == uuid.Nil {
		return s.failMedia(ctx, state, "invalid_workflow_identity")
	}
	rootID, err := uuid.Parse(state.record.RootTaskID)
	if err != nil || rootID == uuid.Nil {
		return s.failMedia(ctx, state, "invalid_task_identity")
	}
	workflow, err := s.config.MediaWorkflow.Get(ctx, workflowID)
	if err != nil {
		return websiteapi.MediaJob{}, mapCoreError(mediaReconciliationError("media_workflow", err))
	}
	if workflow.ID != uuid.Nil && workflow.ID != workflowID || workflow.RootTaskID != uuid.Nil && workflow.RootTaskID != rootID {
		return s.failMedia(ctx, state, "workflow_identity_mismatch")
	}
	switch workflow.State {
	case "queued", "running", "succeeded":
	case "failed":
		return s.failMedia(ctx, state, "media_workflow_failed")
	case "cancelled":
		updated := state.record
		updated.State = mediaStateCancelled
		updated.ErrorCode = "media_workflow_cancelled"
		updated.Revision = state.revision
		updated.UpdatedAt = time.Now().UTC()
		if err := s.putMediaRecord(ctx, state.key, state.revision, updated); err != nil {
			return mediaJobFromRecord(state.record), nil
		}
		s.publishMediaStateChanged(ctx, updated)
		return mediaJobFromRecord(updated), nil
	default:
		return s.failMedia(ctx, state, "invalid_workflow_state")
	}

	if len(state.record.TaskIDs) == 0 {
		rootResult := workflow.Result
		fromCompletedRootTask := false
		// The aggregate result belongs to the workflow and is populated only
		// when every task, including this finalizer, has completed. The JSON bus
		// represents a nil RawMessage as the non-empty literal `null`, so while
		// the workflow is queued/running always read the completed root task
		// directly instead of treating aggregate bytes as a readiness signal.
		if workflow.State != "succeeded" || len(rootResult) == 0 {
			result, resultErr := s.config.MediaWorkflow.GetTaskResult(ctx, workflowID, rootID)
			if resultErr != nil {
				if errors.Is(resultErr, platform.ErrTaskMissing) && workflow.State != "succeeded" {
					return mediaJobFromRecord(state.record), nil
				}
				if !errors.Is(resultErr, platform.ErrTaskMissing) {
					return websiteapi.MediaJob{}, mapCoreError(mediaReconciliationError("media_root", resultErr))
				}
				return s.failMedia(ctx, state, "media_root_missing")
			}
			if result.WorkflowID != uuid.Nil && result.WorkflowID != workflowID ||
				result.TaskID != uuid.Nil && result.TaskID != rootID {
				return s.failMedia(ctx, state, "workflow_identity_mismatch")
			}
			if result.State != "succeeded" {
				if workflow.State == "succeeded" {
					return s.failMedia(ctx, state, "invalid_root_result")
				}
				return mediaJobFromRecord(state.record), nil
			}
			rootResult = result.Result
			fromCompletedRootTask = true
		}
		selector, err := parseMediaRootResult(rootResult, state.record, s.store.MaxPayloadBytes())
		if err != nil {
			if errors.Is(err, errMediaInvalidResult) && workflow.State != "succeeded" && !fromCompletedRootTask {
				return mediaJobFromRecord(state.record), nil
			}
			return s.failMedia(ctx, state, "invalid_root_result")
		}
		taskIDs := make(map[string]string, len(selector.EmissionKeys))
		for _, name := range selector.OutputNames {
			emissionKey, ok := selector.EmissionKeys[name]
			if !ok || emissionKey == "" {
				return s.failMedia(ctx, state, "invalid_root_result")
			}
			taskID, err := s.config.MediaWorkflow.ResolveTaskID(ctx, workflowID, emissionKey)
			if err != nil {
				if errors.Is(err, platform.ErrTaskMissing) && workflow.State != "succeeded" {
					return mediaJobFromRecord(state.record), nil
				}
				if !errors.Is(err, platform.ErrTaskMissing) {
					return websiteapi.MediaJob{}, mapCoreError(mediaReconciliationError("media_resolve", err))
				}
				return s.failMedia(ctx, state, "media_task_missing")
			}
			if taskID == uuid.Nil {
				return s.failMedia(ctx, state, "invalid_task_identity")
			}
			taskIDs[name] = taskID.String()
		}
		updated := state.record
		updated.TaskIDs = taskIDs
		updated.State = mediaStateRunning
		updated.Revision = state.revision
		updated.UpdatedAt = time.Now().UTC()
		if err := s.putMediaRecord(ctx, state.key, state.revision, updated); err != nil {
			current, loadErr := s.loadMediaState(ctx, state.record.ID)
			if loadErr == nil {
				return mediaJobFromRecord(current.record), nil
			}
		} else {
			// Core assigns revisions from a database-wide sequence. Reload the
			// record before the next CAS instead of reusing the prior revision.
			state, err = s.loadMediaState(ctx, state.record.ID)
			if err != nil {
				return websiteapi.MediaJob{}, err
			}
		}
	}

	if len(state.record.TaskIDs) != len(state.record.Outputs) {
		return s.failMedia(ctx, state, "invalid_task_graph")
	}
	session, ok := importSession(ctx)
	if !ok {
		return websiteapi.MediaJob{}, websiteapi.ErrUnauthorized
	}
	ready := make(map[string]mediaOutputRecord, len(state.record.Outputs))
	for _, name := range state.record.Outputs {
		taskID, err := uuid.Parse(state.record.TaskIDs[name])
		if err != nil || taskID == uuid.Nil {
			return s.failMedia(ctx, state, "invalid_task_identity")
		}
		result, err := s.config.MediaWorkflow.GetTaskResult(ctx, workflowID, taskID)
		if err != nil {
			if errors.Is(err, platform.ErrTaskMissing) && workflow.State != "succeeded" {
				return mediaJobFromRecord(state.record), nil
			}
			if !errors.Is(err, platform.ErrTaskMissing) {
				return websiteapi.MediaJob{}, mapCoreError(mediaReconciliationError("media_child", err))
			}
			return s.failMedia(ctx, state, "media_result_missing")
		}
		decoded, err := parseMediaWorkerResult(result, state.record, name, workflowID, taskID, s.store.MaxPayloadBytes())
		if err != nil {
			if errors.Is(err, errMediaInvalidResult) && workflow.State != "succeeded" && result.State != "succeeded" {
				return mediaJobFromRecord(state.record), nil
			}
			return s.failMedia(ctx, state, "invalid_task_result")
		}
		file, err := s.config.MediaFiles.StatFile(ctx, session, decoded.FileID)
		if err != nil {
			return websiteapi.MediaJob{}, mapCoreError(mediaReconciliationError("media_stat", err))
		}
		if file.ID != decoded.FileID || !strings.EqualFold(file.SHA256, decoded.Checksum) ||
			file.ContentType != decoded.ContentType || file.Size != decoded.Size {
			return s.failMedia(ctx, state, "invalid_output_file")
		}
		ready[name] = mediaOutputRecord{FileID: decoded.FileID, Checksum: strings.ToLower(decoded.Checksum),
			ContentType: decoded.ContentType, Size: decoded.Size}
	}
	updated := state.record
	updated.State = mediaStateReady
	updated.ReadyOutputs = ready
	updated.ErrorCode = ""
	updated.Revision = state.revision
	updated.UpdatedAt = time.Now().UTC()
	if err := s.publishPreparedMedia(ctx, state, updated); err != nil {
		current, loadErr := s.loadMediaState(ctx, state.record.ID)
		if loadErr == nil {
			return mediaJobFromRecord(current.record), nil
		}
		return websiteapi.MediaJob{}, err
	}
	s.publishMediaStateChanged(ctx, updated)
	return mediaJobFromRecord(updated), nil
}

// Log only bounded categories. Storage errors can contain credentials or paths.
func mediaReconciliationError(stage string, err error) error {
	reason := "failed"
	switch {
	case errors.Is(err, context.Canceled):
		reason = "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "deadline"
	case errors.Is(err, platform.ErrTaskMissing):
		reason = "not_found"
	case errors.Is(err, platform.ErrTaskNotOwned), errors.Is(err, platform.ErrForbidden):
		reason = "forbidden"
	case errors.Is(err, recorddata.ErrRecordConflict):
		reason = "conflict"
	case errors.Is(err, platform.ErrUnavailable), errors.Is(err, recorddata.ErrRecordUnavailable), errors.Is(err, websiteapi.ErrUnavailable):
		reason = "record_unavailable"
	}
	slog.Warn("media reconciliation failed", "stage", stage, "reason", reason)
	return err
}

func (s *Service) ensurePreparedMedia(ctx context.Context, state mediaState) error {
	session, ok := importSession(ctx)
	if !ok {
		return websiteapi.ErrUnauthorized
	}
	source, err := s.config.MediaFiles.StatFile(ctx, session, state.record.SourceFileID)
	if err != nil {
		return mapCoreError(err)
	}
	if source.ID != state.record.SourceFileID || !strings.EqualFold(source.SHA256, state.record.SourceSHA256) {
		return websiteapi.ErrUnavailable
	}
	for _, output := range state.record.ReadyOutputs {
		file, statErr := s.config.MediaFiles.StatFile(ctx, session, output.FileID)
		if statErr != nil {
			return mapCoreError(statErr)
		}
		if file.ID != output.FileID || !strings.EqualFold(file.SHA256, output.Checksum) ||
			file.ContentType != output.ContentType || file.Size != output.Size {
			return websiteapi.ErrUnavailable
		}
	}
	key, err := mediaPreparedKey(state.record.SourceFileID, state.record.SourceSHA256,
		state.record.ProfileDigest, state.record.ProcessorVersion)
	if err != nil {
		return websiteapi.ErrUnavailable
	}
	if _, found, readErr := s.readPreparedMedia(ctx, key, state.record); readErr != nil || found {
		return readErr
	}
	prepared := preparedFromJob(state.record)
	value, index, err := mediaPreparedDataValue(prepared)
	if err != nil {
		return err
	}
	if err := s.store.Batch(ctx, []recorddata.RecordMutation{{Key: key, ExpectedRevision: 0,
		Value: &recorddata.RecordValue{Payload: value, PayloadVersion: mediaPayloadVersion, IndexData: index}}}); err != nil {
		if errors.Is(err, recorddata.ErrRecordConflict) {
			_, found, readErr := s.readPreparedMedia(ctx, key, state.record)
			if readErr != nil {
				return readErr
			}
			if found {
				return nil
			}
		}
		return mapCoreError(err)
	}
	return nil
}

func (s *Service) publishPreparedMedia(ctx context.Context, state mediaState, updated mediaJobRecord) error {
	key, err := mediaPreparedKey(updated.SourceFileID, updated.SourceSHA256, updated.ProfileDigest, updated.ProcessorVersion)
	if err != nil {
		return websiteapi.ErrUnavailable
	}
	if prepared, found, readErr := s.readPreparedMedia(ctx, key, updated); readErr != nil {
		return readErr
	} else if found {
		updated.ReadyOutputs = prepared.Outputs
		return s.putMediaRecord(ctx, state.key, state.revision, updated)
	}
	jobPayload, jobIndex, err := mediaModuleDataValue(updated, updated.Revision)
	if err != nil {
		return err
	}
	preparedPayload, preparedIndex, err := mediaPreparedDataValue(preparedFromJob(updated))
	if err != nil {
		return err
	}
	mutations := []recorddata.RecordMutation{
		{Key: state.key, ExpectedRevision: state.revision, Value: &recorddata.RecordValue{
			Payload: jobPayload, PayloadVersion: mediaPayloadVersion, IndexData: jobIndex,
		}},
		{Key: key, ExpectedRevision: 0, Value: &recorddata.RecordValue{
			Payload: preparedPayload, PayloadVersion: mediaPayloadVersion, IndexData: preparedIndex,
		}},
	}
	if err := s.store.Batch(ctx, mutations); err == nil {
		return nil
	} else if !errors.Is(err, recorddata.ErrRecordConflict) {
		return mapCoreError(err)
	}
	prepared, found, readErr := s.readPreparedMedia(ctx, key, updated)
	if readErr != nil || !found {
		if readErr != nil {
			return readErr
		}
		return websiteapi.ErrConflict
	}
	updated.ReadyOutputs = prepared.Outputs
	return s.putMediaRecord(ctx, state.key, state.revision, updated)
}

func (s *Service) readPreparedMedia(ctx context.Context, key recorddata.RecordKey, expected mediaJobRecord) (mediaPreparedRecord, bool, error) {
	record, err := s.store.Get(ctx, key)
	if errors.Is(err, recorddata.ErrRecordNotFound) {
		return mediaPreparedRecord{}, false, nil
	}
	if err != nil {
		return mediaPreparedRecord{}, false, mapCoreError(err)
	}
	var prepared mediaPreparedRecord
	if record.PayloadVersion != mediaPayloadVersion || decodeStrictMediaRecord(record.Payload, &prepared) != nil ||
		prepared.RecordType != "media_prepared" || prepared.SourceFileID != expected.SourceFileID ||
		prepared.SourceSHA256 != expected.SourceSHA256 || prepared.ProfileDigest != expected.ProfileDigest ||
		prepared.ProcessorVersion != expected.ProcessorVersion || len(prepared.Outputs) != len(expected.Outputs) {
		return mediaPreparedRecord{}, false, websiteapi.ErrUnavailable
	}
	for name := range expected.ReadyOutputs {
		if _, exists := prepared.Outputs[name]; !exists {
			return mediaPreparedRecord{}, false, websiteapi.ErrUnavailable
		}
	}
	for name, output := range prepared.Outputs {
		if name == "" || !snapshotIDPattern.MatchString(output.FileID) || !sha256HexPattern.MatchString(output.Checksum) ||
			output.ContentType == "" || output.Size <= 0 {
			return mediaPreparedRecord{}, false, websiteapi.ErrUnavailable
		}
	}
	return prepared, true, nil
}

func decodeStrictMediaRecord(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errMediaInvalidResult
	}
	return nil
}

func preparedFromJob(record mediaJobRecord) mediaPreparedRecord {
	outputs := make(map[string]mediaOutputRecord, len(record.ReadyOutputs))
	for name, output := range record.ReadyOutputs {
		outputs[name] = output
	}
	return mediaPreparedRecord{RecordType: "media_prepared", SourceFileID: record.SourceFileID,
		SourceSHA256: record.SourceSHA256, ProfileDigest: record.ProfileDigest,
		ProcessorVersion: record.ProcessorVersion, Outputs: outputs}
}

func mediaPreparedKey(sourceID, sourceSHA256, profileDigest, processorVersion string) (recorddata.RecordKey, error) {
	identity, err := mediaFingerprint(sourceID, strings.ToLower(sourceSHA256), profileDigest, processorVersion)
	if err != nil || !sha256HexPattern.MatchString(profileDigest) || !sha256HexPattern.MatchString(sourceSHA256) {
		return recorddata.RecordKey{}, websiteapi.ErrInvalid
	}
	return websiterepo.MediaPreparedKey(identity), nil
}

func mediaPreparedDataValue(prepared mediaPreparedRecord) ([]byte, []byte, error) {
	payload, err := json.Marshal(prepared)
	if err != nil {
		return nil, nil, websiteapi.ErrUnavailable
	}
	index, err := json.Marshal(map[string]string{"record_type": prepared.RecordType,
		"source_file_id": prepared.SourceFileID, "profile_digest": prepared.ProfileDigest,
		"processor_version": prepared.ProcessorVersion})
	if err != nil || len(payload) > 1<<20 || len(index) > 1<<16 {
		return nil, nil, websiteapi.ErrTooLarge
	}
	return payload, index, nil
}

// validMediaFieldPath applies common size limits; the manifest resolver
// validates schema-specific path syntax and verifies every declaration.
func validMediaFieldPath(path string) bool {
	if path == "" || len(path) > 512 || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(segments) < 1 || len(segments) > 128 {
		return false
	}
	for _, segment := range segments {
		if segment == "" || len(segment) > 128 {
			return false
		}
	}
	return true
}

// Data input jobs retain the established receipt identity. Argument jobs use
// a distinct identity so equal paths in the two manifest areas cannot collide.
func mediaRequestFingerprint(schemaKind string, values ...string) (string, error) {
	if len(values) != 7 {
		return "", websiteapi.ErrInvalid
	}
	switch schemaKind {
	case "dataInputs":
		return mediaFingerprint(values...)
	case "arguments":
		scoped := append([]string(nil), values[:4]...)
		scoped = append(scoped, schemaKind)
		scoped = append(scoped, values[4:]...)
		return mediaFingerprint(scoped...)
	default:
		return "", websiteapi.ErrInvalid
	}
}

func mediaFingerprint(values ...string) (string, error) {
	for _, value := range values {
		if value == "" || strings.ContainsAny(value, "\x00\r\n") {
			return "", websiteapi.ErrInvalid
		}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func parseMediaRootResult(raw []byte, record mediaJobRecord, limit int) (mediaRootResult, error) {
	if len(raw) == 0 || limit <= 0 || len(raw) > limit {
		return mediaRootResult{}, errMediaInvalidResult
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var result mediaRootResult
	if err := decoder.Decode(&result); err != nil {
		return mediaRootResult{}, errMediaInvalidResult
	}
	var trailing any
	if !errors.Is(decoder.Decode(&trailing), io.EOF) {
		return mediaRootResult{}, errMediaInvalidResult
	}
	if result.Format != mediaRootFormat || result.JobID != record.ID || result.ProfileDigest != record.ProfileDigest ||
		result.ProcessorVersion != record.ProcessorVersion || result.InputDigest != record.Fingerprint ||
		len(result.OutputNames) != len(record.Outputs) || len(result.EmissionKeys) != len(record.Outputs) {
		return mediaRootResult{}, errMediaInvalidResult
	}
	for i, name := range result.OutputNames {
		if name != record.Outputs[i] || !identifierPattern.MatchString(name) {
			return mediaRootResult{}, errMediaInvalidResult
		}
	}
	return result, nil
}

func parseMediaWorkerResult(result platform.TaskResult, record mediaJobRecord, outputName string, workflowID, taskID uuid.UUID, limit int) (mediaWorkerResult, error) {
	if result.WorkflowID != uuid.Nil && result.WorkflowID != workflowID ||
		result.TaskID != uuid.Nil && result.TaskID != taskID ||
		result.State != "" && result.State != "succeeded" ||
		result.Operation != nil && (result.Operation.ClassID != mediaWorkerComponent ||
			result.Operation.ID != mediaWorkerOperation || result.Operation.Version != mediaprofile.WorkContractVersion) ||
		len(result.Result) == 0 || len(result.Result) > limit {
		return mediaWorkerResult{}, errMediaInvalidResult
	}
	decoder := json.NewDecoder(bytes.NewReader(result.Result))
	decoder.DisallowUnknownFields()
	var decoded mediaWorkerResult
	if err := decoder.Decode(&decoded); err != nil {
		return mediaWorkerResult{}, errMediaInvalidResult
	}
	var trailing any
	if !errors.Is(decoder.Decode(&trailing), io.EOF) {
		return mediaWorkerResult{}, errMediaInvalidResult
	}
	if decoded.Version != mediaWorkerResultVer || !decoded.Ready || decoded.OutputName != outputName ||
		!snapshotIDPattern.MatchString(decoded.FileID) || !sha256HexPattern.MatchString(decoded.Checksum) ||
		decoded.ContentType == "" || decoded.Size <= 0 || decoded.ProfileDigest != record.ProfileDigest ||
		decoded.ProcessorVersion != record.ProcessorVersion || decoded.Fingerprint != record.Fingerprint {
		return mediaWorkerResult{}, errMediaInvalidResult
	}
	return decoded, nil
}

func (s *Service) failMedia(ctx context.Context, state mediaState, code string) (websiteapi.MediaJob, error) {
	if state.record.State == mediaStateRetryFailed || state.record.State == mediaStateRejected || state.record.State == mediaStateCancelled {
		return mediaJobFromRecord(state.record), nil
	}
	updated := state.record
	updated.State = mediaStateRetryFailed
	updated.ErrorCode = code
	updated.Revision = state.revision
	updated.UpdatedAt = time.Now().UTC()
	if err := s.putMediaRecord(ctx, state.key, state.revision, updated); err != nil {
		return mediaJobFromRecord(state.record), err
	}
	s.publishMediaStateChanged(ctx, updated)
	return mediaJobFromRecord(updated), nil
}

func (s *Service) publishMediaStateChanged(ctx context.Context, record mediaJobRecord) {
	s.publishNotification(ctx, record.InitiatorPrincipalID, platform.AdminNotificationEvent{
		Type:    platform.AdminNotificationMediaRenditionStateChanged,
		MediaID: record.ID, ProfileDigest: record.ProfileDigest,
		State: record.State, ErrorCode: record.ErrorCode,
	})
}

// lookupMediaRequest first validates the caller key, then binds a new key to
// any already-existing matching job. Caller receipts from earlier versions
// omit the fingerprint; the immutable job record is authoritative for both.
func (s *Service) lookupMediaRequest(ctx context.Context, callerKey, fingerprintKey recorddata.RecordKey, fingerprint, profileDigest, processorVersion string) (string, bool, error) {
	id, found, err := s.lookupMediaCaller(ctx, callerKey, fingerprint, profileDigest, processorVersion)
	if err != nil || found {
		return id, found, err
	}
	id, found, err = s.readMediaReceipt(ctx, fingerprintKey, fingerprint, profileDigest, processorVersion)
	if err != nil || !found {
		return "", false, err
	}
	state, err := s.loadMediaState(ctx, id)
	if err != nil {
		return "", false, err
	}
	if state.record.Fingerprint != fingerprint || state.record.ProfileDigest != profileDigest || state.record.ProcessorVersion != processorVersion {
		return "", false, websiteapi.ErrUnavailable
	}
	receipt, err := mediaReceiptValue(fingerprint, id, profileDigest, processorVersion)
	if err != nil {
		return "", false, err
	}
	if err := s.store.Batch(ctx, []recorddata.RecordMutation{{Key: callerKey, ExpectedRevision: 0, Value: receipt}}); err != nil {
		if errors.Is(err, recorddata.ErrRecordConflict) {
			id, found, lookupErr := s.lookupMediaCaller(ctx, callerKey, fingerprint, profileDigest, processorVersion)
			if lookupErr != nil || found {
				return id, found, lookupErr
			}
			return "", false, websiteapi.ErrUnavailable
		}
		return "", false, mapCoreError(err)
	}
	return id, true, nil
}

func (s *Service) lookupMediaCaller(ctx context.Context, key recorddata.RecordKey, fingerprint, profileDigest, processorVersion string) (string, bool, error) {
	id, found, err := s.readMediaReceipt(ctx, key, "", profileDigest, processorVersion)
	if err != nil || !found {
		return "", found, err
	}
	state, err := s.loadMediaState(ctx, id)
	if err != nil {
		return "", false, err
	}
	if state.record.Fingerprint != fingerprint || state.record.ProfileDigest != profileDigest || state.record.ProcessorVersion != processorVersion {
		return "", false, websiteapi.ErrConflict
	}
	return id, true, nil
}

func (s *Service) readMediaReceipt(ctx context.Context, key recorddata.RecordKey, fingerprint, profileDigest, processorVersion string) (string, bool, error) {
	record, err := s.store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, mapCoreError(err)
	}
	if record.PayloadVersion != mediaPayloadVersion || record.Revision < 1 {
		return "", false, websiteapi.ErrUnavailable
	}
	var receipt mediaReceipt
	if json.Unmarshal(record.Payload, &receipt) != nil || receipt.RecordType != "media_job_idempotency" ||
		!snapshotIDPattern.MatchString(receipt.JobID) || !sha256HexPattern.MatchString(receipt.ProfileDigest) ||
		receipt.ProcessorVersion == "" {
		return "", false, websiteapi.ErrUnavailable
	}
	if receipt.ProfileDigest != profileDigest || receipt.ProcessorVersion != processorVersion {
		return "", false, websiteapi.ErrConflict
	}
	if fingerprint != "" && receipt.Fingerprint != fingerprint {
		return "", false, websiteapi.ErrConflict
	}
	return receipt.JobID, true, nil
}

func (s *Service) loadMediaState(ctx context.Context, jobID string) (mediaState, error) {
	id := strings.ToLower(strings.TrimSpace(jobID))
	if !snapshotIDPattern.MatchString(id) {
		return mediaState{}, websiteapi.ErrInvalid
	}
	key := websiterepo.MediaJobKey(id)
	record, err := s.store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return mediaState{}, websiteapi.ErrNotFound
		}
		return mediaState{}, mapCoreError(err)
	}
	if record.PayloadVersion != mediaPayloadVersion || record.Revision < 1 {
		return mediaState{}, websiteapi.ErrUnavailable
	}
	var stored mediaJobRecord
	var index mediaIndex
	if json.Unmarshal(record.Payload, &stored) != nil || json.Unmarshal(record.IndexData, &index) != nil ||
		index.RecordType != "media_job" || index.Revision < 1 || index.State != stored.State ||
		index.SourceFileID != stored.SourceFileID || index.ProfileDigest != stored.ProfileDigest ||
		stored.ID != id || !sha256HexPattern.MatchString(stored.Fingerprint) ||
		!sha256HexPattern.MatchString(stored.ProfileDigest) || stored.ProcessorVersion == "" || len(stored.Outputs) == 0 {
		return mediaState{}, websiteapi.ErrUnavailable
	}
	if stored.InitiatorPrincipalID != "" && !validPrincipalUUID(stored.InitiatorPrincipalID) {
		return mediaState{}, websiteapi.ErrUnavailable
	}
	stored.Revision = record.Revision
	return mediaState{record: stored, key: key, revision: record.Revision}, nil
}

func (s *Service) loadMediaJob(ctx context.Context, jobID string) (websiteapi.MediaJob, error) {
	state, err := s.loadMediaState(ctx, jobID)
	if err != nil {
		return websiteapi.MediaJob{}, err
	}
	return mediaJobFromRecord(state.record), nil
}

func mediaJobFromRecord(record mediaJobRecord) websiteapi.MediaJob {
	outputs := make(map[string]string, len(record.ReadyOutputs))
	if record.State == mediaStateReady {
		for name, output := range record.ReadyOutputs {
			outputs[name] = output.FileID
		}
	}
	return websiteapi.MediaJob{
		ID: record.ID, SourceFileID: record.SourceFileID, ProfileDigest: record.ProfileDigest,
		ProcessorVersion: record.ProcessorVersion, State: record.State, Outputs: outputs,
		ErrorCode: record.ErrorCode, CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt,
	}
}

func mediaModuleDataValue(record mediaJobRecord, revision int64) ([]byte, []byte, error) {
	payload, err := json.Marshal(record)
	if err != nil {
		return nil, nil, websiteapi.ErrUnavailable
	}
	index, err := json.Marshal(mediaIndex{RecordType: "media_job", State: record.State,
		SourceFileID: record.SourceFileID, ProfileDigest: record.ProfileDigest,
		ProcessorVersion: record.ProcessorVersion, Revision: revision})
	if err != nil {
		return nil, nil, websiteapi.ErrUnavailable
	}
	if len(payload) > 1<<20 || len(index) > 1<<16 {
		return nil, nil, websiteapi.ErrTooLarge
	}
	return payload, index, nil
}

func mediaReceiptValue(fingerprint, jobID, profileDigest, processorVersion string) (*recorddata.RecordValue, error) {
	payload, err := json.Marshal(mediaReceipt{RecordType: "media_job_idempotency", JobID: jobID,
		Fingerprint: fingerprint, ProfileDigest: profileDigest, ProcessorVersion: processorVersion, State: "accepted"})
	if err != nil {
		return nil, err
	}
	return &recorddata.RecordValue{Payload: payload, PayloadVersion: mediaPayloadVersion,
		IndexData: json.RawMessage(`{}`)}, nil
}

func (s *Service) putMediaRecord(ctx context.Context, key recorddata.RecordKey, expected int64, record mediaJobRecord) error {
	payload, index, err := mediaModuleDataValue(record, record.Revision)
	if err != nil {
		return err
	}
	return s.store.Batch(ctx, []recorddata.RecordMutation{{
		Key:              key,
		ExpectedRevision: expected,
		Value:            &recorddata.RecordValue{Payload: payload, PayloadVersion: mediaPayloadVersion, IndexData: index},
	}})
}
