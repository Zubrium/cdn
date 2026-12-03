package application

import (
	"context"
	"errors"
	"strings"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
)

// RecoverQueuedBuilds replays durable build starts during trusted composition
// activation. It does not use caller authorization or rebuild mutable inputs;
// every workflow request comes from the immutable plan stored with the job.
func (s *Service) RecoverQueuedBuilds(ctx context.Context) error {
	if s == nil || ctx == nil || !validInterface(s.store) || !validInterface(s.config.BuildWorkflow) ||
		!identifierPattern.MatchString(s.config.BuildOperationID) || s.config.BuildContractVersion < 1 {
		return websiteapi.ErrUnavailable
	}
	pageSize := s.store.MaxPageSize()
	if pageSize < 1 {
		return websiteapi.ErrUnavailable
	}

	selectors := []recorddata.RecordSelector{
		{Field: "record_type", Operator: recorddata.RecordSelectorEqual, Values: []any{"build"}},
		{Field: "state", Operator: recorddata.RecordSelectorEqual, Values: []any{buildStateQueued}},
	}
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		keys, records, next, err := s.store.List(ctx, websiterepo.BuildNamespace, "job", websiterepo.BuildScopeID, after, selectors, pageSize)
		if err != nil {
			return mapCoreError(err)
		}
		if len(keys) != len(records) || len(keys) > pageSize {
			return websiteapi.ErrUnavailable
		}
		previous := after
		for _, key := range keys {
			if key.Namespace != websiterepo.BuildNamespace || key.ScopeType != "job" || key.ScopeID != websiterepo.BuildScopeID || key.RecordKey <= previous {
				return websiteapi.ErrUnavailable
			}
			previous = key.RecordKey
		}
		if next != "" && (len(keys) == 0 || next != keys[len(keys)-1].RecordKey || next <= after) {
			return websiteapi.ErrUnavailable
		}

		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return err
			}
			buildID, ok := strings.CutPrefix(key.RecordKey, "build/")
			if !ok || !snapshotIDPattern.MatchString(buildID) || key.RecordKey != "build/"+strings.ToLower(buildID) {
				return websiteapi.ErrUnavailable
			}
			current, err := s.loadBuildState(ctx, buildID)
			if errors.Is(err, websiteapi.ErrNotFound) {
				continue // A concurrent cleanup already removed the listed job.
			}
			if err != nil {
				return err
			}
			if current.record.State != buildStateQueued {
				continue // Another recovery or request already advanced this record.
			}

			snapshot, _, _, err := s.findSnapshot(ctx, current.record.SnapshotID)
			if errors.Is(err, websiteapi.ErrNotFound) {
				if err := s.failRecoveredBuild(ctx, current, "snapshot_missing"); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			if snapshot.State != "ready" {
				if err := s.failRecoveredBuild(ctx, current, "snapshot_not_ready"); err != nil {
					return err
				}
				continue
			}
			if snapshot.Payload == nil || snapshot.Revision != current.record.TrustedInput.SnapshotRevision ||
				snapshot.Digest != current.record.TrustedInput.SnapshotDigest {
				if err := s.failRecoveredBuild(ctx, current, "snapshot_changed"); err != nil {
					return err
				}
				continue
			}
			if _, err := s.startQueuedBuild(ctx, current, snapshot); err != nil {
				return err
			}
		}
		if next == "" {
			return nil
		}
		after = next
	}
}

func (s *Service) failRecoveredBuild(ctx context.Context, current buildState, code string) error {
	if _, err := s.failBuild(ctx, current, code); err == nil {
		return nil
	} else if !errors.Is(err, websiteapi.ErrConflict) {
		return err
	}
	latest, err := s.loadBuildState(ctx, current.record.ID)
	if errors.Is(err, websiteapi.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if latest.record.State != buildStateQueued {
		return nil
	}
	return websiteapi.ErrConflict
}
