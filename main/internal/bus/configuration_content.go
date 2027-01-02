package bus

import (
	"context"
	"github.com/Zubrium/cdn/pkg/contracts"
)

type ConfigurationContentEngine interface {
	Authenticate(context.Context, string) (context.Context, error)
	ReadExistingWorkspace(context.Context, contracts.AdminContentProjections) (contracts.AdminContentWorkspace, error)
	ListHistory(context.Context, contracts.AdminContentProjections, string, int) (contracts.AdminContentHistoryPage, error)
	SaveWorkspaceDraft(context.Context, contracts.AdminContentProjections, contracts.AdminContentSaveWorkspaceDraftRequest) (contracts.AdminContentWorkspace, error)
	SavePageSelections(context.Context, contracts.AdminContentProjections, contracts.AdminContentSavePageSelectionsRequest) (contracts.AdminContentWorkspace, error)
	PublishWorkspace(context.Context, contracts.AdminContentProjections, contracts.AdminContentPublishWorkspaceRequest) (contracts.AdminContentWorkspace, error)
}
type ConfigurationContentProjections interface {
	GetContentProjectionsForLocale(context.Context, string, string) (contracts.AdminContentProjections, error)
	GetContentProjectionsForPage(context.Context, string, string) (contracts.AdminContentProjections, error)
}

func NewConfigurationContentBus(limits ConcurrencyLimits, engine ConfigurationContentEngine, projections ConfigurationContentProjections, credential string) (contracts.Dispatcher, error) {
	if engine == nil || projections == nil || credential == "" {
		return nil, contracts.ErrInvalidOperation
	}
	d, err := NewAllowlisted(limits, contracts.ConfigurationContentHistoryOperation().Key, contracts.ConfigurationContentReadOperation().Key, contracts.ConfigurationContentRecordsOperation().Key, contracts.ConfigurationContentSelectionsOperation().Key, contracts.ConfigurationContentPublishOperation().Key)
	if err != nil {
		return nil, err
	}
	resolve := func(ctx context.Context, s contracts.ConfigurationContentScope) (context.Context, contracts.AdminContentProjections, error) {
		ctx, err := engine.Authenticate(ctx, credential)
		if err != nil {
			return nil, contracts.AdminContentProjections{}, err
		}
		var p contracts.AdminContentProjections
		if s.PageID == "" {
			p, err = projections.GetContentProjectionsForLocale(ctx, "", s.Locale)
		} else {
			p, err = projections.GetContentProjectionsForPage(ctx, s.PageID, s.Locale)
		}
		if err != nil {
			return nil, contracts.AdminContentProjections{}, err
		}
		if p.Locale != s.Locale || p.Page.PageID != s.PageID || !p.VerifyScope(p.Page.PageSnapshotID) {
			return nil, contracts.AdminContentProjections{}, contracts.ErrAdminContentInvalid
		}
		return ctx, p, nil
	}
	if err = Register(d, contracts.ConfigurationContentHistoryOperation(), func(ctx context.Context, r contracts.ConfigurationContentScope) (contracts.AdminContentHistoryPage, error) {
		ctx, p, err := resolve(ctx, r)
		if err != nil {
			return contracts.AdminContentHistoryPage{}, err
		}
		return engine.ListHistory(ctx, p, "", 1)
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationContentReadOperation(), func(ctx context.Context, r contracts.ConfigurationContentScope) (contracts.AdminContentWorkspace, error) {
		ctx, p, err := resolve(ctx, r)
		if err != nil {
			return contracts.AdminContentWorkspace{}, err
		}
		return engine.ReadExistingWorkspace(ctx, p)
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationContentRecordsOperation(), func(ctx context.Context, r contracts.ConfigurationContentRecords) (contracts.AdminContentWorkspace, error) {
		if r.Scope.PageID != "" || r.OperationID == "" {
			return contracts.AdminContentWorkspace{}, contracts.ErrAdminContentInvalid
		}
		ctx, p, err := resolve(ctx, r.Scope)
		if err != nil {
			return contracts.AdminContentWorkspace{}, err
		}
		r.Request.SnapshotID = ""
		r.Request.IdempotencyKey = r.OperationID
		return engine.SaveWorkspaceDraft(ctx, p, r.Request)
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationContentSelectionsOperation(), func(ctx context.Context, r contracts.ConfigurationContentSelections) (contracts.AdminContentWorkspace, error) {
		if r.Scope.PageID == "" || r.OperationID == "" {
			return contracts.AdminContentWorkspace{}, contracts.ErrAdminContentInvalid
		}
		ctx, p, err := resolve(ctx, r.Scope)
		if err != nil {
			return contracts.AdminContentWorkspace{}, err
		}
		r.Request.SnapshotID = p.Page.PageSnapshotID
		r.Request.IdempotencyKey = r.OperationID
		return engine.SavePageSelections(ctx, p, r.Request)
	}); err != nil {
		return nil, err
	}
	if err = Register(d, contracts.ConfigurationContentPublishOperation(), func(ctx context.Context, r contracts.ConfigurationContentPublish) (contracts.AdminContentWorkspace, error) {
		if r.Scope.PageID != "" || r.OperationID == "" {
			return contracts.AdminContentWorkspace{}, contracts.ErrAdminContentInvalid
		}
		ctx, p, err := resolve(ctx, r.Scope)
		if err != nil {
			return contracts.AdminContentWorkspace{}, err
		}
		r.Request.SnapshotID = ""
		r.Request.IdempotencyKey = r.OperationID
		return engine.PublishWorkspace(ctx, p, r.Request)
	}); err != nil {
		return nil, err
	}
	if err = d.Seal(); err != nil {
		return nil, err
	}
	return d, nil
}
