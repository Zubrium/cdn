package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	contracts "github.com/Zubrium/cdn/pkg/contracts"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"io"
	"strings"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/google/uuid"
)

const (
	buildPayloadVersion        = 2
	buildReceiptPayloadVersion = 1
	workflowPayloadVersion     = prerendercontract.BuildPayloadVersion
	buildStateQueued           = "queued"
	buildStateResolving        = "resolving"
	buildStatePrerender        = "prerendering"
	buildStatePackaging        = "packaging"
	buildStateVerifying        = "verifying"
	buildStateReady            = "ready"
	buildStateFailed           = "failed"
	buildRootFormat            = "website.build-root/v3"
	buildManifestType          = prerendercontract.ArtifactMediaType
	buildPrerenderWorker       = "worker.prerender"
	buildPrerenderOp           = prerendercontract.WorkerOperationID
)

var (
	errBuildInvalidResult = errors.New("invalid build workflow result")
	errBuildStaleInput    = errors.New("stale build input digest")
)

// buildRecord is the versioned Website-owned job payload. Workflow identities
// are pinned as strings; the public BuildJob intentionally does not expose them.
type buildRecord struct {
	ID                      string                         `json:"id"`
	SnapshotID              string                         `json:"snapshot_id"`
	Locale                  string                         `json:"locale"`
	LocaleCatalogRevision   int64                          `json:"locale_catalog_revision"`
	ExpectedContentRevision int64                          `json:"expected_content_revision,omitempty"`
	InputDigest             string                         `json:"input_digest"`
	TrustedInput            prerendercontract.TrustedInput `json:"trusted_input"`
	// Store plan bytes as a JSON string so PostgreSQL JSONB preserves their digest.
	Plan                   []byte    `json:"plan,omitempty"`
	PlanDigest             string    `json:"plan_digest,omitempty"`
	State                  string    `json:"state"`
	WorkflowID             string    `json:"workflow_id"`
	RootTaskID             string    `json:"root_task_id"`
	PrerenderTaskID        string    `json:"prerender_task_id"`
	ArtifactManifestFileID string    `json:"artifact_manifest_file_id"`
	ErrorCode              string    `json:"error_code"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type buildState struct {
	record   buildRecord
	key      recorddata.RecordKey
	revision int64
}

type buildReceipt struct {
	RecordType  string `json:"record_type"`
	BuildID     string `json:"build_id"`
	InputDigest string `json:"input_digest"`
	State       string `json:"state"`
}

type buildIndex struct {
	RecordType string `json:"record_type"`
	State      string `json:"state"`
	SnapshotID string `json:"snapshot_id"`
	Revision   int64  `json:"revision"`
}

// buildWorkflowPayload contains only immutable, pinned build inputs. Operation
// selection belongs to Config and is passed as a typed Core start field.
type buildWorkflowPayload struct {
	Version     int                                 `json:"version"`
	BuildID     string                              `json:"build_id"`
	Input       prerendercontract.TrustedInput      `json:"input"`
	Page        prerendercontract.PagePlan          `json:"page"`
	Features    []prerendercontract.FeaturePackage  `json:"features"`
	Content     prerendercontract.ContentProjection `json:"content"`
	Assets      []prerendercontract.InputAsset      `json:"assets"`
	InputDigest string                              `json:"input_digest"`
}

type buildRootResult struct {
	Format               string `json:"format"`
	BuildID              string `json:"build_id"`
	PrerenderTaskID      string `json:"prerender_task_id"`
	PrerenderEmissionKey string `json:"prerender_emission_key"`
	InputDigest          string `json:"input_digest"`
}

type buildTaskResult struct {
	Format      string            `json:"format"`
	InputDigest string            `json:"input_digest"`
	Manifest    buildManifestFile `json:"manifest"`
}

type buildManifestFile struct {
	FileID      string `json:"file_id"`
	Checksum    string `json:"checksum"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

// BuildSnapshot pins one immutable render input and starts the registered
// composition-owned workflow. All durable writes use Core's scoped engine-data
// batch with CAS create/update; no HTTP request can select an operation, owner,
// route, URL, record value or storage path.
func (s *Service) BuildSnapshot(ctx context.Context, request websiteapi.BuildSnapshotRequest) (websiteapi.BuildJob, error) {
	return s.buildSnapshot(ctx, request, "")
}

// BuildSnapshotAtPath starts a durable build without creating a live route.
func (s *Service) BuildSnapshotAtPath(ctx context.Context, r contracts.AdminWebsiteBuildPathRequest) (websiteapi.BuildJob, error) {
	path, err := contracts.NormalizePath(r.Path)
	if err != nil || path != r.Path || r.ContentRevision < 1 {
		return websiteapi.BuildJob{}, websiteapi.ErrInvalid
	}
	return s.buildSnapshot(ctx, websiteapi.BuildSnapshotRequest{SnapshotID: r.SnapshotID, ExpectedSnapshotRevision: r.ExpectedSnapshotRevision, Locale: r.Locale, IdempotencyKey: r.IdempotencyKey, ExpectedContentRevision: r.ContentRevision}, path)
}

func (s *Service) buildSnapshot(ctx context.Context, request websiteapi.BuildSnapshotRequest, path string) (websiteapi.BuildJob, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return websiteapi.BuildJob{}, err
	}
	snapshot, err := s.GetSnapshot(ctx, request.SnapshotID)
	if err != nil {
		return websiteapi.BuildJob{}, err
	}
	if snapshot.State != "ready" {
		return websiteapi.BuildJob{}, websiteapi.ErrConflict
	}
	if err := s.requireCoordinatorWrite(ctx); err != nil {
		return websiteapi.BuildJob{}, err
	}
	if !validBuildLocale(request.Locale) || !snapshotIdempotencyKeyPattern.MatchString(request.IdempotencyKey) ||
		(path == "" && !snapshotIDPattern.MatchString(request.RouteID)) || (path != "" && request.RouteID != "") || request.ExpectedSnapshotRevision < 1 {
		return websiteapi.BuildJob{}, websiteapi.ErrInvalid
	}
	if snapshot.Revision != request.ExpectedSnapshotRevision {
		return websiteapi.BuildJob{}, websiteapi.ErrConflict
	}
	if !validInterface(s.config.BuildWorkflow) || !validInterface(s.config.LocaleCatalog) ||
		!validInterface(s.config.BuildInputResolver) || !validInterface(s.config.BuildPlanResolver) || !validInterface(s.config.BuildFiles) ||
		!identifierPattern.MatchString(s.config.BuildOperationID) || s.config.BuildContractVersion < 1 {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}

	callerKey := websiterepo.BuildIdempotencyKey("caller/" + request.IdempotencyKey)
	if existingID, found, err := s.readBuildReceipt(ctx, callerKey, ""); err != nil {
		return websiteapi.BuildJob{}, err
	} else if found {
		current, err := s.loadBuildState(ctx, existingID)
		if err != nil {
			return websiteapi.BuildJob{}, err
		}
		if current.record.SnapshotID != snapshot.ID || current.record.Locale != request.Locale ||
			current.record.TrustedInput.RouteID != request.RouteID || current.record.TrustedInput.PathOnly != (path != "") ||
			(path != "" && current.record.TrustedInput.RoutePath != path) ||
			current.record.TrustedInput.SnapshotRevision != request.ExpectedSnapshotRevision ||
			current.record.ExpectedContentRevision != request.ExpectedContentRevision {
			return websiteapi.BuildJob{}, websiteapi.ErrConflict
		}
		if current.record.State == buildStateQueued && current.record.WorkflowID == "" {
			return s.startQueuedBuild(ctx, current, snapshot)
		}
		return buildJobFromRecord(current.record), nil
	}

	catalogRevision, err := s.config.LocaleCatalog.LocaleCatalogRevision(ctx, request.Locale)
	if err != nil || catalogRevision < 0 {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	var trustedInput prerendercontract.TrustedInput
	if path != "" {
		resolver, ok := s.config.BuildInputResolver.(interface {
			ResolveBuildInputAtPath(context.Context, websiteapi.Snapshot, string, string, int64, int64) (prerendercontract.TrustedInput, error)
		})
		if !ok {
			return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
		}
		trustedInput, err = resolver.ResolveBuildInputAtPath(ctx, snapshot, path, request.Locale, catalogRevision, request.ExpectedContentRevision)
	} else if request.ExpectedContentRevision > 0 {
		pinned, ok := s.config.BuildInputResolver.(PinnedBuildInputResolver)
		if !ok {
			return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
		}
		trustedInput, err = pinned.ResolveBuildInputPinned(ctx, snapshot, request.RouteID, request.Locale, catalogRevision, request.ExpectedContentRevision)
	} else {
		trustedInput, err = s.config.BuildInputResolver.ResolveBuildInput(ctx, snapshot, request.RouteID, request.Locale, catalogRevision)
	}
	if err != nil {
		return websiteapi.BuildJob{}, fmt.Errorf("resolve trusted build input: %w", err)
	}
	inputDigest, err := prerendercontract.InputDigest(trustedInput)
	if err != nil {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	normalizedKey := strings.Join([]string{snapshot.ID, request.RouteID, request.Locale, inputDigest, request.IdempotencyKey}, "\x00")
	combinedKey := websiterepo.BuildIdempotencyKey(normalizedKey)
	if existingBuildID, found, err := s.readBuildReceipt(ctx, combinedKey, inputDigest); err != nil {
		return websiteapi.BuildJob{}, err
	} else if found {
		current, err := s.loadBuildState(ctx, existingBuildID)
		if err != nil {
			return websiteapi.BuildJob{}, err
		}
		if current.record.TrustedInput.RouteID != request.RouteID || current.record.TrustedInput.PathOnly != (path != "") || (path != "" && current.record.TrustedInput.RoutePath != path) || current.record.TrustedInput.SnapshotRevision != request.ExpectedSnapshotRevision {
			return websiteapi.BuildJob{}, websiteapi.ErrConflict
		}
		if current.record.State == buildStateQueued && current.record.WorkflowID == "" {
			return s.startQueuedBuild(ctx, current, snapshot)
		}
		return buildJobFromRecord(current.record), nil
	}
	if _, found, err := s.readBuildReceipt(ctx, callerKey, inputDigest); err != nil {
		return websiteapi.BuildJob{}, err
	} else if found {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	if s.store.MaxBatchSize() < 3 {
		return websiteapi.BuildJob{}, websiteapi.ErrTooLarge
	}

	buildID, err := randomUUID()
	if err != nil {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	plan, err := s.resolveBuildPlan(ctx, snapshot, trustedInput)
	if err != nil {
		return websiteapi.BuildJob{}, fmt.Errorf("resolve build plan: %w", err)
	}
	startPayload, err := json.Marshal(buildWorkflowPayloadFromPlan(buildID, plan))
	if err != nil || len(startPayload) > s.store.MaxPayloadBytes() {
		return websiteapi.BuildJob{}, websiteapi.ErrTooLarge
	}
	planJSON, err := prerendercontract.MarshalPlan(plan)
	if err != nil || len(planJSON) == 0 || len(planJSON) > s.store.MaxPayloadBytes() {
		return websiteapi.BuildJob{}, websiteapi.ErrTooLarge
	}
	now := time.Now().UTC()
	record := buildRecord{
		ID: buildID, SnapshotID: snapshot.ID, Locale: request.Locale,
		LocaleCatalogRevision: catalogRevision, ExpectedContentRevision: request.ExpectedContentRevision, InputDigest: inputDigest, TrustedInput: trustedInput,
		Plan: planJSON, PlanDigest: prerendercontract.HexDigest(planJSON),
		State: buildStateQueued, CreatedAt: now, UpdatedAt: now,
	}
	buildKey := websiterepo.BuildKey(buildID)
	payload, index, err := buildModuleDataValue(record, 1)
	if err != nil {
		return websiteapi.BuildJob{}, err
	}
	combinedReceipt, err := buildReceiptValue(inputDigest, buildID, snapshot.ID)
	if err != nil {
		return websiteapi.BuildJob{}, err
	}
	callerReceipt, err := buildReceiptValue(inputDigest, buildID, snapshot.ID)
	if err != nil {
		return websiteapi.BuildJob{}, err
	}
	mutations := []recorddata.RecordMutation{
		{Key: buildKey, ExpectedRevision: 0, Value: &recorddata.RecordValue{Payload: payload, PayloadVersion: buildPayloadVersion, IndexData: index}},
		{Key: combinedKey, ExpectedRevision: 0, Value: combinedReceipt},
		{Key: callerKey, ExpectedRevision: 0, Value: callerReceipt},
	}
	if err := s.store.Batch(ctx, mutations); err != nil {
		mapped := mapCoreError(err)
		if errors.Is(mapped, websiteapi.ErrConflict) {
			if existingBuildID, found, readErr := s.readBuildReceipt(ctx, combinedKey, inputDigest); readErr == nil && found {
				current, loadErr := s.loadBuildState(ctx, existingBuildID)
				if loadErr != nil {
					return websiteapi.BuildJob{}, loadErr
				}
				if current.record.State == buildStateQueued && current.record.WorkflowID == "" {
					return s.startQueuedBuild(ctx, current, snapshot)
				}
				return buildJobFromRecord(current.record), nil
			}
		}
		return websiteapi.BuildJob{}, mapped
	}
	// Core revisions come from a database-wide sequence, not a per-record
	// counter. Read the authoritative revision before any CAS update.
	current, err := s.loadBuildState(ctx, buildID)
	if err != nil {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}

	return s.startQueuedBuild(ctx, current, snapshot)
}

// startQueuedBuild replays the same Coordinator start after a crash or a lost
// acknowledgement. The full plan was pinned in the durable build record before
// the first start attempt, so current mutable projections are never re-read.
func (s *Service) startQueuedBuild(ctx context.Context, current buildState, snapshot websiteapi.Snapshot) (websiteapi.BuildJob, error) {
	record := current.record
	digest, err := prerendercontract.InputDigest(record.TrustedInput)
	if err != nil || digest != record.InputDigest || snapshot.State != "ready" || snapshot.Payload == nil || snapshot.ID != record.SnapshotID ||
		snapshot.Digest != record.TrustedInput.SnapshotDigest || snapshot.Revision != record.TrustedInput.SnapshotRevision {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	plan, err := parsePersistedBuildPlan(record)
	if err != nil {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	startPayload, err := json.Marshal(buildWorkflowPayloadFromPlan(record.ID, plan))
	if err != nil || len(startPayload) > s.store.MaxPayloadBytes() {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	receipt, err := s.config.BuildWorkflow.Start(ctx, platform.WorkflowStartRequest{
		OperationID: s.config.BuildOperationID, ContractVersion: s.config.BuildContractVersion,
		IdempotencyKey: "build/" + record.ID, Payload: startPayload,
	})
	if err != nil {
		return buildJobFromRecord(record), websiteapi.ErrUnavailable
	}
	if receipt.WorkflowID == uuid.Nil || receipt.RootTaskID == uuid.Nil {
		return buildJobFromRecord(record), websiteapi.ErrUnavailable
	}

	record.State = buildStateResolving
	record.WorkflowID = receipt.WorkflowID.String()
	record.RootTaskID = receipt.RootTaskID.String()
	record.UpdatedAt = time.Now().UTC()
	if err := s.putBuildRecord(ctx, current.key, current.revision, record); err != nil {
		if errors.Is(err, websiteapi.ErrConflict) {
			latest, loadErr := s.loadBuildState(ctx, record.ID)
			if loadErr == nil && latest.record.WorkflowID == record.WorkflowID && latest.record.RootTaskID == record.RootTaskID {
				return buildJobFromRecord(latest.record), nil
			}
		}
		return buildJobFromRecord(current.record), websiteapi.ErrUnavailable
	}
	return buildJobFromRecord(record), nil
}

func parsePersistedBuildPlan(record buildRecord) (prerendercontract.Plan, error) {
	if len(record.Plan) == 0 || len(record.PlanDigest) != sha256.Size*2 ||
		prerendercontract.HexDigest(record.Plan) != record.PlanDigest {
		return prerendercontract.Plan{}, websiteapi.ErrUnavailable
	}
	var plan prerendercontract.Plan
	decoder := json.NewDecoder(bytes.NewReader(record.Plan))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if decoder.Decode(&plan) != nil || prerendercontract.ValidatePlan(plan) != nil || plan.Input != record.TrustedInput || plan.InputDigest != record.InputDigest {
		return prerendercontract.Plan{}, websiteapi.ErrUnavailable
	}
	var trailing any
	if !errors.Is(decoder.Decode(&trailing), io.EOF) {
		return prerendercontract.Plan{}, websiteapi.ErrUnavailable
	}
	return plan, nil
}

func (s *Service) resolveBuildPlan(ctx context.Context, snapshot websiteapi.Snapshot, input prerendercontract.TrustedInput) (prerendercontract.Plan, error) {
	if s == nil || !validInterface(s.config.BuildPlanResolver) {
		return prerendercontract.Plan{}, websiteapi.ErrUnavailable
	}
	plan, err := s.config.BuildPlanResolver.ResolveBuildPlan(ctx, snapshot, input)
	if err != nil {
		return prerendercontract.Plan{}, fmt.Errorf("resolve plan: %w", err)
	}
	if plan.Input != input {
		return prerendercontract.Plan{}, fmt.Errorf("plan input mismatch: %w", websiteapi.ErrUnavailable)
	}
	if err := prerendercontract.ValidatePlan(plan); err != nil {
		return prerendercontract.Plan{}, fmt.Errorf("validate plan: %w", err)
	}
	digest, err := prerendercontract.InputDigest(input)
	if err != nil || digest != plan.InputDigest {
		return prerendercontract.Plan{}, websiteapi.ErrUnavailable
	}
	return plan, nil
}

func buildWorkflowPayloadFromPlan(buildID string, plan prerendercontract.Plan) buildWorkflowPayload {
	return buildWorkflowPayload{
		Version: workflowPayloadVersion, BuildID: buildID, Input: plan.Input,
		Page: plan.Page, Features: plan.Features, Content: plan.Content, Assets: plan.Assets,
		InputDigest: plan.InputDigest,
	}
}

// GetBuild reconciles one durable build. Terminal jobs are returned as stored;
// active jobs advance one recorded transition at a time. A child task result is
// activated only after its neutral envelope and pinned input are verified.
func (s *Service) GetBuild(ctx context.Context, buildID string) (websiteapi.BuildJob, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelRead); err != nil {
		return websiteapi.BuildJob{}, err
	}
	if !validInterface(s.config.BuildWorkflow) {
		return websiteapi.BuildJob{}, websiteapi.ErrUnavailable
	}
	if !snapshotIDPattern.MatchString(buildID) {
		return websiteapi.BuildJob{}, websiteapi.ErrInvalid
	}
	current, err := s.loadBuildState(ctx, buildID)
	if err != nil {
		return websiteapi.BuildJob{}, err
	}
	if current.record.State == buildStateReady || current.record.State == buildStateFailed ||
		current.record.WorkflowID == "" || current.record.RootTaskID == "" {
		return buildJobFromRecord(current.record), nil
	}

	workflowID, err := uuid.Parse(current.record.WorkflowID)
	if err != nil || workflowID == uuid.Nil {
		return s.failBuild(ctx, current, "invalid_workflow_identity")
	}
	rootID, err := uuid.Parse(current.record.RootTaskID)
	if err != nil || rootID == uuid.Nil {
		return s.failBuild(ctx, current, "invalid_workflow_identity")
	}
	workflow, err := s.config.BuildWorkflow.Get(ctx, workflowID)
	if err != nil {
		if transientBuildReadError(err) {
			return buildJobFromRecord(current.record), websiteapi.ErrUnavailable
		}
		return s.failBuild(ctx, current, buildWorkflowErrorCode(err))
	}
	if workflow.ID != uuid.Nil && workflow.ID != workflowID ||
		workflow.RootTaskID != uuid.Nil && workflow.RootTaskID != rootID {
		return s.failBuild(ctx, current, "workflow_identity_mismatch")
	}
	switch workflow.State {
	case "queued", "running", "succeeded":
	case "failed":
		return s.failBuild(ctx, current, "workflow_failed")
	case "cancelled":
		return s.failBuild(ctx, current, "workflow_cancelled")
	default:
		return s.failBuild(ctx, current, "invalid_workflow_state")
	}

	if current.record.PrerenderTaskID == "" {
		selector, err := parseBuildRootResult(workflow.Result, current.record.ID, current.record.InputDigest, s.store.MaxPayloadBytes())
		if err != nil {
			if errors.Is(err, errBuildStaleInput) || workflow.State == "succeeded" {
				code := "invalid_root_result"
				if errors.Is(err, errBuildStaleInput) {
					code = "stale_input_digest"
				}
				return s.failBuild(ctx, current, code)
			}
			return buildJobFromRecord(current.record), nil
		}
		prerenderTaskID, err := s.resolvePrerenderTask(ctx, workflowID, selector)
		if err != nil {
			if transientBuildReadError(err) {
				return buildJobFromRecord(current.record), websiteapi.ErrUnavailable
			}
			if errors.Is(err, platform.ErrTaskMissing) && workflow.State != "succeeded" {
				return buildJobFromRecord(current.record), nil
			}
			return s.failBuild(ctx, current, buildTaskErrorCode(err))
		}
		if current.record.State == buildStateQueued || current.record.State == "" {
			current, err = s.advanceBuild(ctx, current, buildStateResolving, nil)
			if err != nil {
				return buildJobFromRecord(current.record), err
			}
		}
		current, err = s.advanceBuild(ctx, current, buildStatePrerender, func(record *buildRecord) {
			record.PrerenderTaskID = prerenderTaskID.String()
		})
		if err != nil {
			return buildJobFromRecord(current.record), err
		}
		return buildJobFromRecord(current.record), nil
	}

	prerenderTaskID, err := uuid.Parse(current.record.PrerenderTaskID)
	if err != nil || prerenderTaskID == uuid.Nil {
		return s.failBuild(ctx, current, "invalid_prerender_task_identity")
	}
	taskResult, err := s.config.BuildWorkflow.GetTaskResult(ctx, workflowID, prerenderTaskID)
	if err != nil {
		if transientBuildReadError(err) {
			return buildJobFromRecord(current.record), websiteapi.ErrUnavailable
		}
		if errors.Is(err, platform.ErrTaskMissing) && workflow.State != "succeeded" {
			return buildJobFromRecord(current.record), nil
		}
		return s.failBuild(ctx, current, buildTaskErrorCode(err))
	}
	if taskResult.WorkflowID != uuid.Nil && taskResult.WorkflowID != workflowID ||
		taskResult.TaskID != uuid.Nil && taskResult.TaskID != prerenderTaskID ||
		taskResult.Operation != nil && (taskResult.Operation.ClassID != buildPrerenderWorker ||
			taskResult.Operation.ID != buildPrerenderOp || taskResult.Operation.Version != prerendercontract.WorkerContractVersion) {
		return s.failBuild(ctx, current, "invalid_task_result")
	}
	// The owner-scoped task read returns its state even before a result exists.
	// Polling must not turn a queued or running child into a failed build.
	switch taskResult.State {
	case "queued", "running":
		return buildJobFromRecord(current.record), nil
	case "succeeded":
	case "failed", "cancelled", "skipped":
		return s.failBuild(ctx, current, "render_task_failed")
	default:
		return s.failBuild(ctx, current, "invalid_task_result")
	}
	manifestFileID, err := s.parseBuildTaskResult(ctx, taskResult.Result, current.record)
	if err != nil {
		code := "invalid_task_result"
		if errors.Is(err, errBuildStaleInput) {
			code = "stale_input_digest"
		}
		return s.failBuild(ctx, current, code)
	}

	if current.record.State == buildStateResolving {
		current, err = s.advanceBuild(ctx, current, buildStatePrerender, nil)
		if err != nil {
			return buildJobFromRecord(current.record), err
		}
	}
	for _, next := range []string{buildStatePackaging, buildStateVerifying} {
		current, err = s.advanceBuild(ctx, current, next, nil)
		if err != nil {
			return buildJobFromRecord(current.record), err
		}
	}
	current, err = s.advanceBuild(ctx, current, buildStateReady, func(record *buildRecord) {
		record.ArtifactManifestFileID = manifestFileID
		record.ErrorCode = ""
	})
	if err != nil {
		return buildJobFromRecord(current.record), err
	}
	return buildJobFromRecord(current.record), nil
}

func transientBuildReadError(err error) bool {
	return errors.Is(err, platform.ErrUnavailable) || errors.Is(err, recorddata.ErrRecordUnavailable) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// resolvePrerenderTask accepts either a pinned task ID from an older root
// envelope or the stable emission key emitted by the composition-owned root
// handler. Core creates child task IDs only when the root result commits, so
// the emission key is the authoritative selector for new workflows.
func (s *Service) resolvePrerenderTask(ctx context.Context, workflowID uuid.UUID, selector string) (uuid.UUID, error) {
	if taskID, err := uuid.Parse(selector); err == nil && taskID != uuid.Nil {
		return taskID, nil
	}
	if s == nil || !validInterface(s.config.BuildWorkflow) {
		return uuid.Nil, platform.ErrUnavailable
	}
	taskID, err := s.config.BuildWorkflow.ResolveTaskID(ctx, workflowID, selector)
	if err != nil || taskID == uuid.Nil {
		if err == nil {
			err = platform.ErrTaskMissing
		}
		return uuid.Nil, err
	}
	return taskID, nil
}

func buildModuleDataValue(record buildRecord, revision int64) ([]byte, []byte, error) {
	payload, err := json.Marshal(record)
	if err != nil {
		return nil, nil, websiteapi.ErrUnavailable
	}
	index, err := json.Marshal(buildIndex{RecordType: "build", State: record.State, SnapshotID: record.SnapshotID, Revision: revision})
	if err != nil {
		return nil, nil, websiteapi.ErrUnavailable
	}
	return payload, index, nil
}

func buildReceiptValue(inputDigest, buildID, snapshotID string) (*recorddata.RecordValue, error) {
	receipt := buildReceipt{RecordType: "build_idempotency", BuildID: buildID, InputDigest: inputDigest, State: "created"}
	payload, err := json.Marshal(receipt)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	index, err := json.Marshal(buildIndex{RecordType: "build_idempotency", State: "created", SnapshotID: snapshotID, Revision: 1})
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	return &recorddata.RecordValue{Payload: payload, PayloadVersion: buildReceiptPayloadVersion, IndexData: index}, nil
}

func (s *Service) readBuildReceipt(ctx context.Context, key recorddata.RecordKey, inputDigest string) (string, bool, error) {
	record, err := s.store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, mapCoreError(err)
	}
	if record.PayloadVersion != buildReceiptPayloadVersion || record.Revision < 1 {
		return "", false, websiteapi.ErrUnavailable
	}
	var receipt buildReceipt
	var index buildIndex
	if json.Unmarshal(record.Payload, &receipt) != nil || json.Unmarshal(record.IndexData, &index) != nil ||
		receipt.RecordType != "build_idempotency" || index.RecordType != "build_idempotency" ||
		index.State != "created" || index.Revision < 1 ||
		!snapshotIDPattern.MatchString(receipt.BuildID) || len(receipt.InputDigest) != sha256.Size*2 {
		return "", false, websiteapi.ErrUnavailable
	}
	if inputDigest != "" && receipt.InputDigest != inputDigest {
		return "", false, websiteapi.ErrConflict
	}
	return receipt.BuildID, true, nil
}

func (s *Service) putBuildRecord(ctx context.Context, key recorddata.RecordKey, expectedRevision int64, record buildRecord) error {
	payload, index, err := buildModuleDataValue(record, expectedRevision+1)
	if err != nil {
		return err
	}
	if len(payload) > s.store.MaxPayloadBytes() {
		return websiteapi.ErrTooLarge
	}
	return mapCoreError(s.store.Batch(ctx, []recorddata.RecordMutation{{
		Key: key, ExpectedRevision: expectedRevision,
		Value: &recorddata.RecordValue{Payload: payload, PayloadVersion: buildPayloadVersion, IndexData: index},
	}}))
}

func (s *Service) loadBuildState(ctx context.Context, buildID string) (buildState, error) {
	key := websiterepo.BuildKey(buildID)
	record, err := s.store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return buildState{}, websiteapi.ErrNotFound
		}
		return buildState{}, mapCoreError(err)
	}
	if (record.PayloadVersion != buildPayloadVersion && record.PayloadVersion != 1) || record.Revision < 1 {
		return buildState{}, websiteapi.ErrUnavailable
	}
	var stored buildRecord
	var index buildIndex
	if json.Unmarshal(record.Payload, &stored) != nil || json.Unmarshal(record.IndexData, &index) != nil ||
		index.RecordType != "build" || index.Revision < 1 || index.State != stored.State ||
		index.SnapshotID != stored.SnapshotID || stored.ID != strings.ToLower(buildID) ||
		!snapshotIDPattern.MatchString(stored.SnapshotID) || !validBuildLocale(stored.Locale) ||
		len(stored.InputDigest) != sha256.Size*2 || !validBuildState(stored.State) {
		return buildState{}, websiteapi.ErrUnavailable
	}
	trustedDigest, err := prerendercontract.InputDigest(stored.TrustedInput)
	if err != nil || trustedDigest != stored.InputDigest || stored.TrustedInput.SnapshotID != stored.SnapshotID ||
		stored.TrustedInput.Locale != stored.Locale {
		return buildState{}, websiteapi.ErrUnavailable
	}
	if len(stored.Plan) > 0 {
		if _, err := parsePersistedBuildPlan(stored); err != nil {
			return buildState{}, websiteapi.ErrUnavailable
		}
	} else if stored.State == buildStateQueued {
		// A legacy queued build cannot be replayed safely: its complete plan was
		// not persisted, and current mutable projections cannot reconstruct it.
		return buildState{}, websiteapi.ErrUnavailable
	}
	return buildState{record: stored, key: key, revision: record.Revision}, nil
}

func (s *Service) loadBuildJob(ctx context.Context, buildID string) (websiteapi.BuildJob, error) {
	state, err := s.loadBuildState(ctx, buildID)
	if err != nil {
		return websiteapi.BuildJob{}, err
	}
	return buildJobFromRecord(state.record), nil
}

func buildJobFromRecord(record buildRecord) websiteapi.BuildJob {
	return websiteapi.BuildJob{
		ID: record.ID, SnapshotID: record.SnapshotID, RouteID: record.TrustedInput.RouteID,
		RoutePath: record.TrustedInput.RoutePath, PathOnly: record.TrustedInput.PathOnly,
		SnapshotRevision: record.TrustedInput.SnapshotRevision, ContentRevision: record.TrustedInput.ContentPublicationRevision,
		RouteRevision: record.TrustedInput.RouteRevision, Locale: record.Locale,
		LocaleCatalogRevision: record.LocaleCatalogRevision, InputDigest: record.InputDigest,
		State: record.State, ArtifactManifestFileID: record.ArtifactManifestFileID,
		ErrorCode: record.ErrorCode, CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt,
	}
}

func (s *Service) advanceBuild(ctx context.Context, current buildState, next string, mutate func(*buildRecord)) (buildState, error) {
	if current.record.State == next {
		return current, nil
	}
	if !validBuildTransition(current.record.State, next) {
		return current, websiteapi.ErrConflict
	}
	updated := current.record
	if mutate != nil {
		mutate(&updated)
	}
	updated.State = next
	updated.UpdatedAt = time.Now().UTC()
	if err := s.putBuildRecord(ctx, current.key, current.revision, updated); err != nil {
		return current, err
	}
	// Core assigns revisions from a database-wide sequence. Re-read the
	// authoritative revision after the CAS instead of assuming the record's
	// next revision equals its previous revision plus one.
	refreshed, err := s.loadBuildState(ctx, current.record.ID)
	if err != nil {
		return current, err
	}
	return refreshed, nil
}

func (s *Service) failBuild(ctx context.Context, current buildState, code string) (websiteapi.BuildJob, error) {
	if current.record.State == buildStateFailed {
		return buildJobFromRecord(current.record), nil
	}
	updated := current.record
	updated.State = buildStateFailed
	updated.ErrorCode = code
	updated.ArtifactManifestFileID = ""
	updated.UpdatedAt = time.Now().UTC()
	if err := s.putBuildRecord(ctx, current.key, current.revision, updated); err != nil {
		return buildJobFromRecord(current.record), err
	}
	return buildJobFromRecord(updated), nil
}

func validBuildState(state string) bool {
	switch state {
	case buildStateQueued, buildStateResolving, buildStatePrerender, buildStatePackaging,
		buildStateVerifying, buildStateReady, buildStateFailed:
		return true
	default:
		return false
	}
}

func validBuildTransition(from, to string) bool {
	if to == buildStateFailed {
		return from != buildStateFailed
	}
	switch from {
	case buildStateQueued:
		return to == buildStateResolving
	case buildStateResolving:
		return to == buildStatePrerender
	case buildStatePrerender:
		return to == buildStatePackaging
	case buildStatePackaging:
		return to == buildStateVerifying
	case buildStateVerifying:
		return to == buildStateReady
	default:
		return false
	}
}

func parseBuildRootResult(raw json.RawMessage, expectedBuildID, expectedDigest string, maxBytes int) (string, error) {
	if len(raw) == 0 || len(raw) > maxBytes {
		return "", errBuildInvalidResult
	}
	var result buildRootResult
	if err := decodeStrictBuildJSON(raw, &result); err != nil {
		return "", errBuildInvalidResult
	}
	if result.Format != buildRootFormat || result.BuildID != strings.ToLower(expectedBuildID) {
		return "", errBuildInvalidResult
	}
	if result.InputDigest != expectedDigest {
		return "", errBuildStaleInput
	}
	if result.PrerenderTaskID != "" && result.PrerenderEmissionKey != "" {
		return "", errBuildInvalidResult
	}
	if result.PrerenderTaskID != "" {
		taskID, err := uuid.Parse(result.PrerenderTaskID)
		if err != nil || taskID == uuid.Nil {
			return "", errBuildInvalidResult
		}
		return taskID.String(), nil
	}
	if result.PrerenderEmissionKey == "" || len(result.PrerenderEmissionKey) > 256 ||
		strings.TrimSpace(result.PrerenderEmissionKey) != result.PrerenderEmissionKey ||
		strings.ContainsAny(result.PrerenderEmissionKey, "\x00\r\n") {
		return "", errBuildInvalidResult
	}
	return result.PrerenderEmissionKey, nil
}

func (s *Service) parseBuildTaskResult(ctx context.Context, raw json.RawMessage, record buildRecord) (string, error) {
	maxBytes := s.store.MaxPayloadBytes()
	if len(raw) == 0 || len(raw) > maxBytes {
		return "", errBuildInvalidResult
	}
	result := struct {
		Format      string              `json:"format"`
		InputDigest string              `json:"input_digest"`
		Manifest    buildManifestFile   `json:"manifest"`
		Artifacts   []buildManifestFile `json:"artifacts"`
	}{}
	if err := decodeStrictBuildJSON(raw, &result); err != nil {
		return "", errBuildInvalidResult
	}
	if result.Format != prerendercontract.BuildResultFormat {
		return "", errBuildInvalidResult
	}
	if result.InputDigest != record.InputDigest || prerendercontract.ValidateTrustedInput(record.TrustedInput) != nil {
		return "", errBuildStaleInput
	}
	expected, err := prerendercontract.InputDigest(record.TrustedInput)
	if err != nil || expected != record.InputDigest {
		return "", errBuildStaleInput
	}
	if !snapshotIDPattern.MatchString(result.Manifest.FileID) || !sha256HexPattern.MatchString(result.Manifest.Checksum) ||
		result.Manifest.ContentType != buildManifestType || result.Manifest.Size < 1 || result.Manifest.Size > int64(maxBytes) {
		return "", errBuildInvalidResult
	}
	session, ok := buildActorSession(ctx)
	if !ok || !validInterface(s.config.BuildFiles) {
		return "", errBuildInvalidResult
	}
	reader, _, err := s.config.BuildFiles.ReadFile(ctx, session, result.Manifest.FileID)
	if err != nil {
		return "", errBuildInvalidResult
	}
	defer reader.Close()
	manifestBytes, err := io.ReadAll(io.LimitReader(reader, int64(maxBytes)+1))
	if err != nil || int64(len(manifestBytes)) > int64(maxBytes) || len(manifestBytes) != int(result.Manifest.Size) ||
		prerendercontract.HexDigest(manifestBytes) != result.Manifest.Checksum {
		return "", errBuildInvalidResult
	}
	manifest, err := prerendercontract.VerifyManifest(manifestBytes, record.InputDigest)
	if err != nil || manifest.Locale != record.Locale || manifest.Render.Locale != record.Locale {
		return "", errBuildInvalidResult
	}
	return strings.ToLower(result.Manifest.FileID), nil
}

func buildActorSession(ctx context.Context) (platform.Session, bool) {
	if ctx == nil {
		return platform.Session{}, false
	}
	actor, ok := ctx.Value(actorContextKey{}).(actor)
	return actor.session, ok
}

func decodeStrictBuildJSON(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errBuildInvalidResult
	}
	return nil
}

func buildWorkflowErrorCode(err error) string {
	switch {
	case errors.Is(err, platform.ErrTaskMissing), errors.Is(err, recorddata.ErrRecordNotFound):
		return "workflow_not_found"
	case errors.Is(err, platform.ErrUnauthorized), errors.Is(err, platform.ErrForbidden), errors.Is(err, platform.ErrTaskNotOwned):
		return "workflow_access_denied"
	default:
		return "workflow_unavailable"
	}
}

func buildTaskErrorCode(err error) string {
	switch {
	case errors.Is(err, platform.ErrTaskMissing), errors.Is(err, recorddata.ErrRecordNotFound):
		return "task_result_missing"
	case errors.Is(err, platform.ErrUnauthorized), errors.Is(err, platform.ErrForbidden), errors.Is(err, platform.ErrTaskNotOwned):
		return "task_result_access_denied"
	default:
		return "task_result_unavailable"
	}
}
