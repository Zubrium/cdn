package productconfig

import (
	"context"
	"errors"

	"github.com/Zubrium/cdn/pkg/contracts"
	cshop "github.com/Zubrium/cdn/pkg/contracts/configurationshop"
	"github.com/Zubrium/cdn/pkg/contracts/shop"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type ShopSource struct{ Bus contracts.Dispatcher }
type ShopPolicy struct{ Bus contracts.Dispatcher }

func ShopSourceDescriptor() (core.ConfigurationDescriptor, error) {
	return descriptor("shop_source", "features", map[string]core.ConfigurationField{"owner": scalar("string", true), "repository": scalar("string", true), "enabled": scalar("boolean", true), "poll_interval_seconds": scalar("number", true)}, map[string]core.ConfigurationField{"id": scalar("string", true), "revision": scalar("number", true)})
}
func ShopPolicyDescriptor() (core.ConfigurationDescriptor, error) {
	return descriptor("shop_policy", "features", map[string]core.ConfigurationField{"key": scalar("string", true), "enabled": scalar("boolean", true), "channel": scalar("string", true), "min_inclusive": scalar("string", true), "max_exclusive": scalar("string", true)}, map[string]core.ConfigurationField{"key": scalar("string", true), "revision": scalar("number", true)})
}
func sourceInput(v map[string]any) (shop.SourceInput, bool, bool) {
	owner, a := v["owner"].(string)
	repo, b := v["repository"].(string)
	enabled, c := v["enabled"].(bool)
	interval, d := intValue(v["poll_interval_seconds"])
	return shop.SourceInput{Owner: owner, Repository: repo, PollIntervalSeconds: interval}, enabled, a && b && c && d && shopmanifest.ValidOwner(owner) && shopmanifest.ValidRepository(repo) && interval >= 60 && interval <= 31536000
}
func policyInput(v map[string]any) (shop.Policy, bool) {
	key, a := v["key"].(string)
	enabled, b := v["enabled"].(bool)
	channel, c := v["channel"].(string)
	min, d := v["min_inclusive"].(string)
	max, e := v["max_exclusive"].(string)
	p := shop.Policy{Key: key, Enabled: enabled, Channel: channel, MinInclusive: min, MaxExclusive: max}
	return p, a && b && c && d && e && shop.ValidatePolicy(p) == nil
}
func sourceActual(s shop.Source) core.ConfigurationActual {
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"owner": s.GitHub.Owner, "repository": s.GitHub.Repository, "enabled": s.Enabled, "poll_interval_seconds": float64(s.PollIntervalSeconds)}, Outputs: map[string]any{"id": s.ID, "revision": float64(s.Revision)}}
}
func policyActual(p shop.Policy) core.ConfigurationActual {
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"key": p.Key, "enabled": p.Enabled, "channel": p.Channel, "min_inclusive": p.MinInclusive, "max_exclusive": p.MaxExclusive}, Outputs: map[string]any{"key": p.Key, "revision": float64(p.Revision)}}
}
func (h *ShopSource) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	_, ok := addressName(address, "shop_source")
	_, _, valid := sourceInput(v)
	if !ok || !valid {
		return diagnostic("INVALID_SHOP_SOURCE", "")
	}
	return nil
}
func (h *ShopSource) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	r, e := contracts.Call(ctx, h.Bus, cshop.ConfigurationShopReadOperation(), cshop.ConfigurationShopRead{Kind: "source", ID: id})
	if e != nil {
		return core.ConfigurationActual{}, e
	}
	if r.Source == nil {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	return sourceActual(*r.Source), nil
}
func (h *ShopSource) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	in, enabled, ok := sourceInput(c.Desired)
	if !ok || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	s, e := contracts.Call(ctx, h.Bus, cshop.ConfigurationShopSourceCreateOperation(), cshop.ConfigurationShopSourceCreate{Input: in, Enabled: enabled, OperationID: c.OperationID})
	return s.ID, sourceActual(s).Outputs, e
}
func (h *ShopSource) Update(ctx context.Context, id string, c core.ConfigurationChange) (map[string]any, error) {
	in, enabled, ok := sourceInput(c.Desired)
	rev, valid := verifiedRevision(c.Actual)
	if !ok || !valid || c.Actual.Outputs["id"] != id {
		return nil, core.ErrConfigurationRejected
	}
	actual, e := h.ReadID(ctx, id)
	if e != nil {
		return nil, e
	}
	if actual.Outputs["revision"] != float64(rev) || actual.Value["owner"] != in.Owner || actual.Value["repository"] != in.Repository {
		return nil, core.ErrConfigurationRejected
	}
	s, e := contracts.Call(ctx, h.Bus, cshop.ConfigurationShopSourceUpdateOperation(), cshop.ConfigurationShopSourceUpdate{ID: id, Revision: rev, Interval: in.PollIntervalSeconds, Enabled: enabled})
	if errors.Is(e, shop.ErrConflict) {
		return nil, core.ErrConfigurationRejected
	}
	return sourceActual(s).Outputs, e
}
func (h *ShopPolicy) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	_, ok := addressName(address, "shop_policy")
	_, valid := policyInput(v)
	if !ok || !valid {
		return diagnostic("INVALID_SHOP_POLICY", "")
	}
	return nil
}
func (h *ShopPolicy) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	r, e := contracts.Call(ctx, h.Bus, cshop.ConfigurationShopReadOperation(), cshop.ConfigurationShopRead{Kind: "policy", ID: id})
	if e != nil {
		return core.ConfigurationActual{}, e
	}
	if r.Policy == nil {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	return policyActual(*r.Policy), nil
}
func (h *ShopPolicy) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	p, ok := policyInput(c.Desired)
	if !ok || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	r, e := contracts.Call(ctx, h.Bus, cshop.ConfigurationShopPolicyCreateOperation(), cshop.ConfigurationShopPolicyCreate{Policy: p, OperationID: c.OperationID})
	return r.Key, policyActual(r).Outputs, e
}
func (h *ShopPolicy) Update(ctx context.Context, id string, c core.ConfigurationChange) (map[string]any, error) {
	p, ok := policyInput(c.Desired)
	rev, valid := verifiedRevision(c.Actual)
	if !ok || !valid || p.Key != id || c.Actual.Outputs["key"] != id {
		return nil, core.ErrConfigurationRejected
	}
	r, e := contracts.Call(ctx, h.Bus, cshop.ConfigurationShopPolicyUpdateOperation(), cshop.ConfigurationShopPolicyUpdate{Policy: p, Revision: rev})
	if errors.Is(e, shop.ErrConflict) {
		return nil, core.ErrConfigurationRejected
	}
	return policyActual(r).Outputs, e
}
