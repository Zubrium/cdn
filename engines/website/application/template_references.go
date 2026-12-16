package application

import (
	"context"
	"math"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

// templateParentFence serializes new references with disabling or retiring
// their parent. It shares the same Core batch as the child snapshot write.
func (s *Service) templateParentFence(ctx context.Context, config wire.PageConfig) (*recorddata.RecordMutation, error) {
	if config.Inheritance == nil {
		return nil, nil
	}
	page, record, err := s.loadPage(ctx, config.Inheritance.Parent.PageID)
	if err != nil {
		return nil, err
	}
	if !page.TemplateEnabled || page.LifecycleState != "active" {
		return nil, websiteapi.ErrConflict
	}
	if record.Revision == math.MaxInt64 {
		return nil, websiteapi.ErrUnavailable
	}
	page.Revision = record.Revision + 1
	value, err := pageModuleDataValue(page, page.Revision)
	if err != nil {
		return nil, err
	}
	return &recorddata.RecordMutation{Key: websiterepo.PageKey(page.ID), ExpectedRevision: record.Revision, Value: value}, nil
}

// hasTemplateChildren checks current page heads. Concurrent reference creation
// advances the parent revision, so the caller's subsequent CAS also detects it.
func (s *Service) hasTemplateChildren(ctx context.Context, parentID string) (bool, error) {
	cursor := ""
	seen := map[string]bool{}
	for {
		pages, err := s.ListPages(ctx, cursor, s.store.MaxPageSize())
		if err != nil {
			return false, err
		}
		for _, page := range pages.Items {
			if page.ID == parentID || page.LifecycleState == "retired" {
				continue
			}
			snapshot, _, err := s.snapshotInPage(ctx, page.ID, page.LatestSnapshotID)
			if err != nil || snapshot.Payload == nil {
				return false, websiteapi.ErrUnavailable
			}
			config, tree, err := decodeFeaturePage(snapshot.Payload.Config)
			if err != nil {
				return false, err
			}
			if tree && config.Inheritance != nil && config.Inheritance.Parent.PageID == parentID {
				return true, nil
			}
		}
		if pages.NextCursor == "" {
			return false, nil
		}
		if seen[pages.NextCursor] {
			return false, websiteapi.ErrUnavailable
		}
		seen[pages.NextCursor] = true
		cursor = pages.NextCursor
	}
}
