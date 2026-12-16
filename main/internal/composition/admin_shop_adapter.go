package composition

import (
	"context"

	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	shop "github.com/Zubrium/cdn/pkg/contracts/shop"
)

type adminShopAdapter struct {
	shop   contracts.Dispatcher
	access contracts.CoreAccess
}

func newAdminShopAdapter(c *coreComponent) (*adminShopAdapter, error) {
	access, e := contracts.NewCoreAccessClient(bus.NewModuleDispatcher(c.dispatcher, "admin.shop"))
	if e != nil {
		return nil, e
	}
	return &adminShopAdapter{shop: bus.NewModuleDispatcher(c.shopBus, "admin.shop"), access: access}, nil
}
func (a *adminShopAdapter) Authenticate(ctx context.Context, credential string, session bool) (context.Context, error) {
	var err error
	subject := contracts.AuthorizationSubject{}
	if session {
		_, err = a.access.AuthenticateSession(ctx, credential)
		subject.SessionToken = credential
	} else {
		_, err = a.access.Authenticate(ctx, credential)
		subject.Credential = credential
	}
	if err != nil {
		return nil, err
	}
	return contracts.WithAdminSubject(ctx, subject), nil
}
func shopAdminCall[A, B any](ctx context.Context, a *adminShopAdapter, op contracts.Operation[A, B], build func(contracts.AuthorizationSubject) A) (B, error) {
	subject, ok := contracts.AdminSubjectFromContext(ctx)
	if !ok {
		var zero B
		return zero, contracts.ErrAccessUnauthorized
	}
	return contracts.Call(ctx, a.shop, op, build(subject))
}
func (a *adminShopAdapter) Register(ctx context.Context, in shop.SourceInput, key string) (shop.Source, error) {
	return shopAdminCall(ctx, a, shop.RegisterOperation(), func(s contracts.AuthorizationSubject) shop.RegisterRequest {
		return shop.RegisterRequest{Subject: s, Input: in, IdempotencyKey: key}
	})
}
func (a *adminShopAdapter) List(ctx context.Context, kind, source, cursor string, limit int) (shop.ListResult, error) {
	return shopAdminCall(ctx, a, shop.ListOperation(), func(s contracts.AuthorizationSubject) shop.ListRequest {
		return shop.ListRequest{Subject: s, Kind: kind, SourceID: source, Cursor: cursor, Limit: limit}
	})
}
func (a *adminShopAdapter) SetEnabled(ctx context.Context, id string, revision int64, enabled bool) (shop.Source, error) {
	return shopAdminCall(ctx, a, shop.EnableOperation(), func(s contracts.AuthorizationSubject) shop.EnableRequest {
		return shop.EnableRequest{Subject: s, ID: id, Revision: revision, Enabled: enabled}
	})
}
func (a *adminShopAdapter) SetPolicy(ctx context.Context, p shop.Policy, revision int64) (shop.Policy, error) {
	return shopAdminCall(ctx, a, shop.PolicyOperation(), func(s contracts.AuthorizationSubject) shop.PolicyRequest {
		return shop.PolicyRequest{Subject: s, Policy: p, Revision: revision}
	})
}
func (a *adminShopAdapter) Transfer(ctx context.Context, r shop.TransferRequest) error {
	_, e := shopAdminCall(ctx, a, shop.TransferOperation(), func(s contracts.AuthorizationSubject) shop.TransferRequest { r.Subject = s; return r })
	return e
}
func (a *adminShopAdapter) Start(ctx context.Context, r shop.StartRequest) (shop.StartResult, error) {
	return shopAdminCall(ctx, a, shop.StartOperation(), func(s contracts.AuthorizationSubject) shop.StartRequest { r.Subject = s; return r })
}

func (a *adminShopAdapter) Draft(ctx context.Context, r shop.ProposalDraftRequest) (shop.ProposalDraftResult, error) {
	return shopAdminCall(ctx, a, shop.DraftOperation(), func(s contracts.AuthorizationSubject) shop.ProposalDraftRequest { r.Subject = s; return r })
}
