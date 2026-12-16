package publication

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	workflow "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

// Publish creates a durable run from the trusted registry and starts the
// class-scoped workflow. Successful targets stay activated when another target
// fails; no engine is called by this package.
func (s *Service) Publish(ctx context.Context, trigger Trigger) (Result, error) {
	if s == nil || ctx == nil {
		return Result{}, ErrUnavailable
	}
	if trigger.Kind == "" {
		trigger.Kind = TriggerContent
	}
	locale, err := validateTrigger(trigger)
	if err != nil {
		return Result{}, err
	}
	runID, err := deterministicRunID(trigger, locale)
	if err != nil {
		return Result{}, err
	}
	if _, _, existing, err := s.loadRun(ctx, runID); err == nil {
		return s.resumePublishedRun(ctx, existing, trigger, locale)
	} else if !errors.Is(err, workflow.ErrRecordNotFound) {
		return Result{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	run := runRecord{
		Kind: recordTypeRun, TriggerKind: trigger.Kind, RunID: runID, Locale: locale,
		ContentPublicationRevision: trigger.ContentPublicationRevision, SystemModelRevision: trigger.SystemModelRevision,
		DocumentShellRevision: trigger.DocumentShellRevision, DocumentShellDigest: trigger.DocumentShellDigest,
		IdempotencyKey: trigger.IdempotencyKey, State: stateStarting, CreatedAt: now, UpdatedAt: now,
	}
	mutations := make([]workflow.RecordMutation, 0, maxTargets+1)
	runValue, err := encodeModuleData(run, runIndex(run))
	if err != nil {
		return Result{}, err
	}
	mutations = append(mutations, workflow.RecordMutation{
		Key: runDataKey(runID), ExpectedRevision: 0, Value: runValue,
	})
	for _, target := range s.target {
		if target.Locale != locale {
			continue
		}
		record := targetRecord{
			Kind: recordTypeTarget, RunID: runID, RouteID: target.RouteID,
			PageSnapshotID: target.PageSnapshotID, Locale: locale,
			ContentPublicationRevision: trigger.ContentPublicationRevision, SystemModelRevision: trigger.SystemModelRevision,
			DocumentShellRevision: trigger.DocumentShellRevision, DocumentShellDigest: trigger.DocumentShellDigest,
			State: statePending, Revision: 1, CreatedAt: now, UpdatedAt: now,
		}
		value, err := encodeModuleData(record, targetIndex(record))
		if err != nil {
			return Result{}, err
		}
		key := targetDataKey(runID, target.RouteID, locale)
		run.TargetKeys = append(run.TargetKeys, key.RecordKey)
		mutations = append(mutations, workflow.RecordMutation{Key: key, ExpectedRevision: 0, Value: value})
	}
	if len(run.TargetKeys) == 0 {
		return Result{}, fmt.Errorf("%w: no trusted target for locale %s", ErrInvalid, locale)
	}
	runValue, err = encodeModuleData(run, runIndex(run))
	if err != nil {
		return Result{}, err
	}
	mutations[0].Value = runValue
	if err := s.config.Store.Batch(ctx, mutations); err != nil {
		if errors.Is(err, workflow.ErrRecordConflict) {
			_, _, existing, readErr := s.loadRun(ctx, runID)
			if readErr == nil {
				return s.resumePublishedRun(ctx, existing, trigger, locale)
			}
			if !errors.Is(readErr, workflow.ErrRecordNotFound) {
				return Result{}, readErr
			}
		}
		return Result{}, mapStoreError(err)
	}
	if err := s.startWorkflow(ctx, run); err != nil {
		return Result{}, err
	}
	_, _, current, err := s.loadRun(ctx, run.RunID)
	if err != nil {
		return Result{}, err
	}
	return s.result(ctx, current)
}

func (s *Service) PublishDocumentShell(ctx context.Context, locale string, contentRevision, systemRevision, shellRevision int64, shellDigest, idempotencyKey string) (Result, error) {
	if !keyPartPattern.MatchString(idempotencyKey) {
		return Result{}, ErrInvalid
	}
	return s.Publish(ctx, Trigger{Kind: TriggerDocumentShell, Locale: locale,
		ContentPublicationRevision: contentRevision, SystemModelRevision: systemRevision,
		DocumentShellRevision: shellRevision, DocumentShellDigest: shellDigest,
		IdempotencyKey: documentShellIdempotencyKey(idempotencyKey, locale)})
}

func (s *Service) ListDocumentShellPublications(ctx context.Context, revision int64, digest string) ([]Result, error) {
	if s == nil || ctx == nil || revision < 1 || !runDigestPattern.MatchString(digest) {
		return nil, ErrInvalid
	}
	locales := make(map[string]struct{})
	for _, target := range s.target {
		locales[target.Locale] = struct{}{}
	}
	ordered := make([]string, 0, len(locales))
	for locale := range locales {
		ordered = append(ordered, locale)
	}
	sort.Strings(ordered)
	results := make([]Result, 0, len(ordered))
	for _, locale := range ordered {
		trigger := Trigger{Kind: TriggerDocumentShell, Locale: locale, DocumentShellRevision: revision,
			DocumentShellDigest: digest, IdempotencyKey: documentShellIdempotencyKey(fmt.Sprintf("status:%d", revision), locale)}
		runID, err := deterministicRunID(trigger, locale)
		if err != nil {
			return nil, err
		}
		_, _, run, err := s.loadRun(ctx, runID)
		if errors.Is(err, workflow.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if run.TriggerKind != TriggerDocumentShell || run.DocumentShellRevision != revision || run.DocumentShellDigest != digest || run.Locale != locale {
			return nil, ErrStale
		}
		result, err := s.result(ctx, run)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func documentShellIdempotencyKey(idempotencyKey, locale string) string {
	digest := sha256.Sum256([]byte(idempotencyKey + "\x00" + locale))
	return "document-shell-publish:" + hex.EncodeToString(digest[:])
}

func (s *Service) resumePublishedRun(ctx context.Context, run runRecord, trigger Trigger, locale string) (Result, error) {
	if run.Locale != locale || run.DocumentShellRevision != trigger.DocumentShellRevision ||
		run.DocumentShellDigest != trigger.DocumentShellDigest || run.TriggerKind != trigger.Kind ||
		trigger.Kind != TriggerDocumentShell && (run.ContentPublicationRevision != trigger.ContentPublicationRevision ||
			run.SystemModelRevision != trigger.SystemModelRevision || run.IdempotencyKey != trigger.IdempotencyKey) {
		return Result{}, ErrConflict
	}
	if run.State == stateStarting || (run.State == stateFailed && run.ErrorCode == "workflow_start_failed") {
		return s.restart(ctx, run)
	}
	return s.result(ctx, run)
}

// Retry resumes an unconfirmed start or prepares a new attempt for failed
// targets. The attempt and target resets are committed as one CAS batch.
func (s *Service) Retry(ctx context.Context, runID string) (Result, error) {
	return s.retry(ctx, runID, "")
}

func (s *Service) RetryDocumentShell(ctx context.Context, runID string, revision int64, digest, idempotencyKey string) (Result, error) {
	if s == nil || ctx == nil || !runKeyPattern.MatchString(runID) || revision < 1 ||
		!runDigestPattern.MatchString(digest) || !keyPartPattern.MatchString(idempotencyKey) {
		return Result{}, ErrInvalid
	}
	_, _, run, err := s.loadRun(ctx, runID)
	if err != nil {
		return Result{}, err
	}
	if run.TriggerKind != TriggerDocumentShell || run.DocumentShellRevision != revision || run.DocumentShellDigest != digest {
		return Result{}, ErrStale
	}
	if run.LastRetryKey == idempotencyKey || run.State != stateFailed {
		return s.result(ctx, run)
	}
	return s.retry(ctx, runID, idempotencyKey)
}

func (s *Service) retry(ctx context.Context, runID, retryKey string) (Result, error) {
	if s == nil || ctx == nil || !runKeyPattern.MatchString(runID) {
		return Result{}, ErrInvalid
	}
	for retry := 0; retry < 8; retry++ {
		key, record, run, err := s.loadRun(ctx, runID)
		if err != nil {
			return Result{}, err
		}
		if run.State == stateSuccess {
			return s.result(ctx, run)
		}
		if run.State != stateFailed || (retryKey == "" && run.ErrorCode == "workflow_start_failed") {
			return s.restart(ctx, run)
		}
		if retryKey != "" && run.LastRetryKey == retryKey {
			return s.result(ctx, run)
		}
		run, err = s.prepareRetry(ctx, key, record.Revision, run, retryKey)
		if !errors.Is(err, ErrConflict) {
			if err != nil {
				return Result{}, err
			}
			return s.restart(ctx, run)
		}
	}
	return Result{}, ErrConflict
}

func (s *Service) prepareRetry(ctx context.Context, key workflow.RecordKey, revision int64, run runRecord, retryKey string) (runRecord, error) {
	run.Attempt++
	run.AttemptTargets = nil
	run.LastRetryKey = retryKey
	run.State, run.ErrorCode = stateStarting, ""
	run.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	mutations := make([]workflow.RecordMutation, 0, len(run.TargetKeys)+1)
	for _, recordKey := range run.TargetKeys {
		targetKey := workflow.RecordKey{Namespace: namespace, ScopeType: scopeType, ScopeID: scopeID, RecordKey: recordKey}
		record, target, err := s.loadTarget(ctx, targetKey, run.RunID)
		if err != nil {
			return runRecord{}, err
		}
		if target.State == stateSuccess {
			continue
		}
		target.Attempt = run.Attempt
		target.State = statePending
		if target.ArtifactManifestFileID != "" {
			target.State = stateBuilt
		}
		if target.ErrorCode == "router_cas_conflict" && target.State == stateBuilt {
			target.CASAttempt = run.Attempt
			target.ActivationExpectedRevision = 0
		}
		target.ErrorCode, target.UpdatedAt = "", run.UpdatedAt
		target.Revision++
		run.AttemptTargets = append(run.AttemptTargets, workflow.PublicationWorkflowTarget{
			RouteID: target.RouteID, PageSnapshotID: target.PageSnapshotID, Locale: target.Locale,
			SkipBuild: target.State == stateBuilt, CASAttempt: target.CASAttempt,
		})
		value, err := encodeModuleData(target, targetIndex(target))
		if err != nil {
			return runRecord{}, err
		}
		mutations = append(mutations, workflow.RecordMutation{Key: targetKey, ExpectedRevision: record.Revision, Value: value})
	}
	if len(run.AttemptTargets) == 0 {
		return runRecord{}, ErrInvalid
	}
	value, err := encodeModuleData(run, runIndex(run))
	if err != nil {
		return runRecord{}, err
	}
	mutations = append(mutations, workflow.RecordMutation{Key: key, ExpectedRevision: revision, Value: value})
	if err := s.config.Store.Batch(ctx, mutations); err != nil {
		return runRecord{}, mapStoreError(err)
	}
	return run, nil
}

func (s *Service) restart(ctx context.Context, run runRecord) (Result, error) {
	if err := s.startWorkflow(ctx, run); err != nil {
		return Result{}, err
	}
	_, _, current, err := s.loadRun(ctx, run.RunID)
	if err != nil {
		return Result{}, err
	}
	return s.result(ctx, current)
}

func (s *Service) startWorkflow(ctx context.Context, run runRecord) error {
	if s.config.Starter == nil {
		return ErrUnavailable
	}
	trigger := Trigger{Locale: run.Locale, ContentPublicationRevision: run.ContentPublicationRevision,
		SystemModelRevision: run.SystemModelRevision, DocumentShellRevision: run.DocumentShellRevision,
		DocumentShellDigest: run.DocumentShellDigest, IdempotencyKey: run.IdempotencyKey}
	targets := run.AttemptTargets
	if run.Attempt == 0 {
		targets = make([]workflow.PublicationWorkflowTarget, 0, len(run.TargetKeys))
		for _, recordKey := range run.TargetKeys {
			key := workflow.RecordKey{Namespace: namespace, ScopeType: scopeType, ScopeID: scopeID, RecordKey: recordKey}
			_, target, err := s.loadTarget(ctx, key, run.RunID)
			if err != nil {
				return err
			}
			targets = append(targets, workflow.PublicationWorkflowTarget{
				RouteID: target.RouteID, PageSnapshotID: target.PageSnapshotID, Locale: target.Locale,
			})
		}
	}
	input := workflowStartInput(trigger, run.Locale, run.RunID, targets)
	if run.Attempt > 0 {
		payload, err := workflow.DecodePayload[workflow.PublicationWorkflowPayload](input.Payload)
		if err != nil {
			return err
		}
		payload.Attempt = run.Attempt
		input.Payload, err = json.Marshal(payload)
		if err != nil {
			return err
		}
		input.IdempotencyKey += ":attempt:" + strconv.FormatUint(run.Attempt, 10)
	}

	key, record, current, err := s.loadRun(ctx, run.RunID)
	if err != nil {
		return err
	}
	if current.State == stateSuccess || current.State != run.State || current.Attempt != run.Attempt {
		return nil
	}
	if _, err := s.config.Starter.Start(ctx, input); err != nil {
		_ = s.markStartOutcome(ctx, key, record.Revision, current, stateFailed, "workflow_start_failed")
		return err
	}
	return s.markStartOutcome(ctx, key, record.Revision, current, stateRunning, "")
}

// A worker may finish before Start returns. The start response must not
// overwrite a state written after the pre-start revision was read.
func (s *Service) markStartOutcome(ctx context.Context, key workflow.RecordKey, revision int64, run runRecord, state, code string) error {
	if run.State == state && run.ErrorCode == code {
		return nil
	}
	run.State, run.ErrorCode = state, code
	run.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.putRun(ctx, key, revision, run); err != nil {
		if errors.Is(err, ErrConflict) {
			_, _, _, readErr := s.loadRun(ctx, run.RunID)
			return readErr
		}
		return err
	}
	return nil
}

func workflowStartInput(trigger Trigger, locale, runID string, targets []workflow.PublicationWorkflowTarget) workflow.WorkflowStartInput {
	payload, _ := json.Marshal(workflow.PublicationWorkflowPayload{
		RunID: runID, Locale: locale,
		ContentPublicationRevision: trigger.ContentPublicationRevision, SystemModelRevision: trigger.SystemModelRevision,
		DocumentShellRevision: trigger.DocumentShellRevision, DocumentShellDigest: trigger.DocumentShellDigest,
		IdempotencyKey: trigger.IdempotencyKey, Targets: targets,
	})
	return workflow.WorkflowStartInput{
		OperationID:     workflow.PublicationStartOperationID,
		ContractVersion: workflow.PublicationStartContractVersion,
		IdempotencyKey:  "publication:" + runID + ":" + trigger.IdempotencyKey,
		Payload:         payload,
	}
}

// ShouldRunTarget fences stale and settled work before a task calls engines.
func (s *Service) ShouldRunTarget(ctx context.Context, runID, routeID, locale string, attempt uint64) (bool, error) {
	_, target, err := s.loadTarget(ctx, targetDataKey(runID, routeID, locale), runID)
	if err != nil {
		return false, err
	}
	return target.Attempt == attempt && target.State != stateFailed && target.State != stateSuccess, nil
}

// BeginBuild reserves one target for an isolated Website build. The child
// payload is checked against the durable target record before any engine work.
func (s *Service) BeginBuild(ctx context.Context, payload workflow.PublicationBuildPayload) error {
	if err := workflow.ValidatePublicationBuildPayload(payload); err != nil {
		return err
	}
	key := targetDataKey(payload.RunID, payload.RouteID, payload.Locale)
	current, target, err := s.loadTarget(ctx, key, payload.RunID)
	if err != nil {
		return err
	}
	if target.Attempt != payload.Attempt || target.PageSnapshotID != payload.PageSnapshotID || target.Locale != payload.Locale ||
		target.ContentPublicationRevision != payload.ContentPublicationRevision ||
		target.SystemModelRevision != payload.SystemModelRevision || target.DocumentShellRevision != payload.DocumentShellRevision ||
		target.DocumentShellDigest != payload.DocumentShellDigest {
		return fmt.Errorf("%w: build payload does not match durable target", ErrInvalid)
	}
	target.State = stateRunning
	target.Revision++
	target.ErrorCode = ""
	target.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return s.putTarget(ctx, key, current.Revision, target)
}

// FinishBuild stores the verified artifact identity and the digest it was
// built from. The artifact record is the only channel activation may read.
func (s *Service) FinishBuild(ctx context.Context, payload workflow.PublicationBuildPayload, result workflow.PublicationBuildResult) error {
	if err := workflow.ValidatePublicationBuildPayload(payload); err != nil {
		return err
	}
	if result.Format != workflow.PublicationBuildResultFormat || result.RunID != payload.RunID ||
		result.RouteID != payload.RouteID || result.Locale != payload.Locale ||
		result.SnapshotID != payload.PageSnapshotID || result.InputDigest == "" || result.RouteRevision < 1 ||
		result.ArtifactManifestFileID == "" || !runKeyPattern.MatchString(result.ArtifactManifestFileID) {
		return fmt.Errorf("%w: invalid build result", ErrInvalid)
	}
	canonicalPath, pathErr := workflow.NormalizePath(result.RoutePath)
	if pathErr != nil || canonicalPath != result.RoutePath {
		return fmt.Errorf("%w: invalid build route path", ErrInvalid)
	}
	key := targetDataKey(payload.RunID, payload.RouteID, payload.Locale)
	current, target, err := s.loadTarget(ctx, key, payload.RunID)
	if err != nil {
		return err
	}
	if target.Attempt != payload.Attempt || target.PageSnapshotID != payload.PageSnapshotID || target.Locale != payload.Locale ||
		target.ContentPublicationRevision != payload.ContentPublicationRevision || target.SystemModelRevision != payload.SystemModelRevision ||
		target.DocumentShellRevision != payload.DocumentShellRevision || target.DocumentShellDigest != payload.DocumentShellDigest {
		return fmt.Errorf("%w: build payload does not match durable target", ErrInvalid)
	}
	if target.InputDigest != "" && target.InputDigest != result.InputDigest {
		return ErrStale
	}
	artifact := artifactRecord{
		Kind: recordTypeArtifact, RunID: payload.RunID, RouteID: payload.RouteID, Locale: payload.Locale,
		SnapshotID: payload.PageSnapshotID, InputDigest: result.InputDigest, ArtifactManifestFileID: result.ArtifactManifestFileID,
	}
	existing, err := s.loadArtifact(ctx, payload.RunID, payload.RouteID, payload.Locale)
	if err == nil && existing != artifact {
		return ErrStale
	}
	if err != nil && !errors.Is(err, workflow.ErrRecordNotFound) {
		return err
	}
	artifactExists := err == nil
	target.State = stateBuilt
	target.Revision++
	target.InputDigest = result.InputDigest
	target.RoutePath = result.RoutePath
	target.RouteRevision = result.RouteRevision
	target.BuildID = workflow.PublicationBuildIdempotencyKey(payload)
	target.ArtifactManifestFileID = result.ArtifactManifestFileID
	target.ErrorCode = ""
	target.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if artifactExists {
		return s.putTarget(ctx, key, current.Revision, target)
	}
	targetValue, err := encodeModuleData(target, targetIndex(target))
	if err != nil {
		return err
	}
	artifactValue, err := encodeModuleData(artifact, artifactIndex(artifact))
	if err != nil {
		return err
	}
	return mapStoreError(s.config.Store.Batch(ctx, []workflow.RecordMutation{
		{Key: key, ExpectedRevision: current.Revision, Value: targetValue},
		{Key: artifactDataKey(artifact.RunID, artifact.RouteID, artifact.Locale), ExpectedRevision: 0, Value: artifactValue},
	}))
}

// TargetContentRevision returns the server-owned snapshot and publication
// revision bound to one run slot. The Router activation adapter uses both only
// to recompute the trusted input digest from the same publication the build
// used.
func (s *Service) TargetContentRevision(ctx context.Context, runID, routeID, locale string) (string, int64, int64, string, error) {
	if !runKeyPattern.MatchString(runID) || !runKeyPattern.MatchString(routeID) || workflow.ValidateWorkflowLocale(locale) != nil {
		return "", 0, 0, "", ErrInvalid
	}
	key := targetDataKey(runID, routeID, locale)
	_, target, err := s.loadTarget(ctx, key, runID)
	if err != nil {
		return "", 0, 0, "", err
	}
	return target.PageSnapshotID, target.ContentPublicationRevision, target.DocumentShellRevision, target.DocumentShellDigest, nil
}

// BuiltArtifactFileID returns the Core-issued manifest file ID recorded by the
// completed build. The workflow root carries only a deterministic Core upload
// request key; activation must use the issued file ID and never that key.
func (s *Service) BuiltArtifactFileID(ctx context.Context, runID, routeID, locale string) (string, error) {
	if !runKeyPattern.MatchString(runID) || !runKeyPattern.MatchString(routeID) || workflow.ValidateWorkflowLocale(locale) != nil {
		return "", ErrInvalid
	}
	_, target, err := s.loadTarget(ctx, targetDataKey(runID, routeID, locale), runID)
	if err != nil {
		return "", err
	}
	if target.ArtifactManifestFileID == "" ||
		(target.State != stateBuilt && target.State != stateRunning && target.State != stateFailed && target.State != stateSuccess) {
		return "", ErrStale
	}
	return target.ArtifactManifestFileID, nil
}

// ArtifactDigest returns the input digest pinned when the verified build was
// stored. The Router activation adapter recomputes the current trusted digest
// and rejects the activation if it no longer matches.
func (s *Service) ArtifactDigest(ctx context.Context, runID, routeID, locale string) (string, error) {
	if !runKeyPattern.MatchString(runID) || !runKeyPattern.MatchString(routeID) || workflow.ValidateWorkflowLocale(locale) != nil {
		return "", ErrInvalid
	}
	artifact, err := s.loadArtifact(ctx, runID, routeID, locale)
	if err != nil {
		return "", err
	}
	return artifact.InputDigest, nil
}

// ArtifactRouteProjection returns the route identity pinned into the durable
// build result. Older workflow records without this projection cannot activate.
func (s *Service) ArtifactRouteProjection(ctx context.Context, runID, routeID, locale string) (string, int64, error) {
	if !runKeyPattern.MatchString(runID) || !runKeyPattern.MatchString(routeID) || workflow.ValidateWorkflowLocale(locale) != nil {
		return "", 0, ErrInvalid
	}
	_, target, err := s.loadTarget(ctx, targetDataKey(runID, routeID, locale), runID)
	if err != nil {
		return "", 0, err
	}
	canonicalPath, pathErr := workflow.NormalizePath(target.RoutePath)
	if pathErr != nil || canonicalPath != target.RoutePath || target.RouteRevision < 1 || target.InputDigest == "" {
		return "", 0, ErrStale
	}
	return target.RoutePath, target.RouteRevision, nil
}

// ReserveActivationRevision pins the Router CAS precondition before the
// external operation. Retries must use the same precondition and key.
func (s *Service) ReserveActivationRevision(ctx context.Context, payload workflow.PublicationActivatePayload, observed int64) (int64, error) {
	if workflow.ValidatePublicationActivatePayload(payload) != nil || observed < 1 {
		return 0, ErrInvalid
	}
	key := targetDataKey(payload.RunID, payload.RouteID, payload.Locale)
	current, target, err := s.loadTarget(ctx, key, payload.RunID)
	if err != nil {
		return 0, err
	}
	if target.Attempt != payload.Attempt || target.CASAttempt != payload.CASAttempt ||
		target.ArtifactManifestFileID != payload.ArtifactManifestFileID ||
		(target.State != stateBuilt && target.State != stateRunning && target.State != stateFailed && target.State != stateSuccess) {
		return 0, ErrStale
	}
	if target.ActivationExpectedRevision > 0 {
		return target.ActivationExpectedRevision, nil
	}
	target.ActivationExpectedRevision = observed
	target.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.putTarget(ctx, key, current.Revision, target); err != nil {
		return 0, err
	}
	return observed, nil
}

// BeginActivation checks that the artifact belongs to the exact server-owned
// slot before Router is allowed to switch its locale target.
func (s *Service) BeginActivation(ctx context.Context, payload workflow.PublicationActivatePayload) error {
	if err := workflow.ValidatePublicationActivatePayload(payload); err != nil {
		return err
	}
	artifact, err := s.loadArtifact(ctx, payload.RunID, payload.RouteID, payload.Locale)
	if err != nil {
		return err
	}
	if artifact.ArtifactManifestFileID != payload.ArtifactManifestFileID {
		return fmt.Errorf("%w: activation artifact substitution", ErrInvalid)
	}
	key := targetDataKey(payload.RunID, payload.RouteID, payload.Locale)
	current, target, err := s.loadTarget(ctx, key, payload.RunID)
	if err != nil {
		return err
	}
	if target.Attempt != payload.Attempt || target.CASAttempt != payload.CASAttempt ||
		(target.State != stateBuilt && target.State != stateRunning && target.State != stateSuccess && target.State != stateFailed) ||
		target.ArtifactManifestFileID != artifact.ArtifactManifestFileID || target.RoutePath == "" || target.RouteRevision < 1 {
		return fmt.Errorf("%w: target is not built for this artifact", ErrStale)
	}
	target.State = stateRunning
	target.Revision++
	target.ErrorCode = ""
	target.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return s.putTarget(ctx, key, current.Revision, target)
}

// FinishActivation records a successful Router CAS. The run state is computed
// only by FinalizeRun after every activation emission has settled.
func (s *Service) FinishActivation(ctx context.Context, payload workflow.PublicationActivatePayload, result workflow.PublicationActivateResult) error {
	if err := workflow.ValidatePublicationActivatePayload(payload); err != nil {
		return err
	}
	if result.Format != workflow.PublicationActivateResultFormat || result.RunID != payload.RunID ||
		result.RouteID != payload.RouteID || result.Locale != payload.Locale ||
		result.ArtifactManifestFileID != payload.ArtifactManifestFileID || result.Revision < 1 {
		return fmt.Errorf("%w: invalid activation result", ErrInvalid)
	}
	return s.updateTarget(ctx, payload.RunID, payload.RouteID, payload.Locale, func(target *targetRecord) {
		target.State = stateSuccess
		target.Revision++
		target.ErrorCode = ""
	})
}

// FailTarget records a bounded failure code without discarding a ready build.
func (s *Service) FailTarget(ctx context.Context, runID, routeID, locale string, attempt uint64, err error) error {
	if !runKeyPattern.MatchString(runID) || !runKeyPattern.MatchString(routeID) || workflow.ValidateWorkflowLocale(locale) != nil {
		return ErrInvalid
	}
	key := targetDataKey(runID, routeID, locale)
	current, target, loadErr := s.loadTarget(ctx, key, runID)
	if loadErr != nil {
		return loadErr
	}
	if target.Attempt != attempt || target.State == stateSuccess {
		return nil
	}
	target.State = stateFailed
	target.Revision++
	target.ErrorCode = errorCode(err)
	target.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return s.putTarget(ctx, key, current.Revision, target)
}

func (s *Service) updateTarget(ctx context.Context, runID, routeID, locale string, mutate func(*targetRecord)) error {
	key := targetDataKey(runID, routeID, locale)
	current, target, err := s.loadTarget(ctx, key, runID)
	if err != nil {
		return err
	}
	mutate(&target)
	target.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return s.putTarget(ctx, key, current.Revision, target)
}

// FinalizeRun computes the durable run state from per-target outcomes. It is
// the only task allowed to close a run and never re-runs engine work.
func (s *Service) FinalizeRun(ctx context.Context, runID string, attempt uint64) (Result, error) {
	if s == nil || ctx == nil || !runKeyPattern.MatchString(runID) {
		return Result{}, ErrInvalid
	}
	key, record, run, err := s.loadRun(ctx, runID)
	if err != nil {
		return Result{}, err
	}
	if run.Attempt != attempt {
		return s.result(ctx, run)
	}
	state := stateSuccess
	for _, recordKey := range run.TargetKeys {
		key := workflow.RecordKey{Namespace: namespace, ScopeType: scopeType, ScopeID: scopeID, RecordKey: recordKey}
		_, target, err := s.loadTarget(ctx, key, runID)
		if err != nil {
			return Result{}, err
		}
		if target.State != stateSuccess {
			state = stateFailed
		}
	}
	for retry := 0; retry < 8; retry++ {
		if run.Attempt != attempt || (run.State == state && run.ErrorCode == "") {
			return s.result(ctx, run)
		}
		run.State, run.ErrorCode = state, ""
		run.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if err := s.putRun(ctx, key, record.Revision, run); !errors.Is(err, ErrConflict) {
			if err != nil {
				return Result{}, err
			}
			return s.result(ctx, run)
		}
		key, record, run, err = s.loadRun(ctx, runID)
		if err != nil {
			return Result{}, err
		}
	}
	return Result{}, ErrConflict
}

func (s *Service) result(ctx context.Context, run runRecord) (Result, error) {
	result := Result{
		RunID: run.RunID, Kind: run.TriggerKind, Locale: run.Locale,
		DocumentShellRevision: run.DocumentShellRevision, DocumentShellDigest: run.DocumentShellDigest,
		State: run.State, ErrorCode: run.ErrorCode, Targets: make([]TargetResult, 0, len(run.TargetKeys)),
		WorkflowStarted: run.State == stateRunning || run.State == stateSuccess || (run.State == stateFailed && run.ErrorCode == ""),
	}
	for _, recordKey := range run.TargetKeys {
		key := workflow.RecordKey{Namespace: namespace, ScopeType: scopeType, ScopeID: scopeID, RecordKey: recordKey}
		_, target, err := s.loadTarget(ctx, key, run.RunID)
		if err != nil {
			return Result{}, err
		}
		result.Targets = append(result.Targets, TargetResult{
			RouteID: target.RouteID, Locale: target.Locale, State: target.State,
			BuildID: target.BuildID, ArtifactManifestFileID: target.ArtifactManifestFileID, ErrorCode: target.ErrorCode,
		})
	}
	return result, nil
}

func deterministicRunID(trigger Trigger, locale string) (string, error) {
	if trigger.Kind == TriggerDocumentShell {
		encoded, err := json.Marshal(struct {
			Kind        string `json:"kind"`
			Locale      string `json:"locale"`
			Shell       int64  `json:"document_shell_revision"`
			ShellDigest string `json:"document_shell_digest"`
		}{trigger.Kind, locale, trigger.DocumentShellRevision, trigger.DocumentShellDigest})
		if err != nil {
			return "", ErrInvalid
		}
		return uuid.NewSHA1(uuid.NameSpaceURL, encoded).String(), nil
	}
	encoded, err := json.Marshal(struct {
		Locale      string `json:"locale"`
		Content     int64  `json:"content_revision"`
		System      int64  `json:"system_revision"`
		Shell       int64  `json:"document_shell_revision"`
		ShellDigest string `json:"document_shell_digest"`
		Idempotency string `json:"idempotency_key"`
	}{locale, trigger.ContentPublicationRevision, trigger.SystemModelRevision, trigger.DocumentShellRevision, trigger.DocumentShellDigest, trigger.IdempotencyKey})
	if err != nil {
		return "", ErrInvalid
	}
	return uuid.NewSHA1(uuid.NameSpaceURL, encoded).String(), nil
}

// StageFailure records a bounded operation boundary without persisting raw
// dependency errors, which can contain credentials or storage paths.
type StageFailure struct {
	Stage string
	Err   error
}

func (failure *StageFailure) Error() string { return failure.Stage + ": " + failure.Err.Error() }
func (failure *StageFailure) Unwrap() error { return failure.Err }

func errorCode(err error) string {
	var failure *StageFailure
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrStale):
		return "stale_build_input"
	case errors.Is(err, ErrConflict):
		return "router_cas_conflict"
	case errors.Is(err, ErrInvalid):
		return "invalid_target"
	case errors.As(err, &failure):
		switch failure.Stage {
		case "build_input", "build_start", "build_wait", "build_result", "artifact_package", "activate":
			return failure.Stage + "_failed"
		default:
			return "publication_failed"
		}
	default:
		return "publication_failed"
	}
}
