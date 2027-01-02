package productconfig

import (
	"context"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type SiteRoute struct {
	Router    RouteAPI
	Artifacts contracts.Dispatcher
}

func SiteRouteDescriptor() (core.ConfigurationDescriptor, error) {
	row := object(map[string]core.ConfigurationField{"locale": scalar("string", true), "file_id": scalar("string", true)}, false)
	d, e := descriptor("site_route", "router_routes", map[string]core.ConfigurationField{"path": scalar("string", true), "match": scalar("string", true), "default_locale": scalar("string", true), "artifacts": list(row, false)}, map[string]core.ConfigurationField{"id": scalar("string", true), "revision": scalar("number", true)})
	d.Operations = []string{"create", "update"}
	return d, e
}
func siteRouteInput(v map[string]any) (contracts.ConfigurationRouteCreate, bool) {
	path, a := v["path"].(string)
	match, m := v["match"].(string)
	locale, b := v["default_locale"].(string)
	rows, c := v["artifacts"].([]any)
	p, e := contracts.NormalizePath(path)
	if !(a && b && c && m) || (match != contracts.MatchExact && match != contracts.MatchPrefix) || e != nil || p != path || !validLocale(locale) || len(rows) == 0 {
		return contracts.ConfigurationRouteCreate{}, false
	}
	slots := make([]contracts.LocaleArtifactTarget, 0, len(rows))
	last := ""
	found := false
	for _, raw := range rows {
		m, ok := raw.(map[string]any)
		if !ok {
			return contracts.ConfigurationRouteCreate{}, false
		}
		l, a := m["locale"].(string)
		id, b := m["file_id"].(string)
		if !(a && b) || !validLocale(l) || !validUUID(id) || l <= last {
			return contracts.ConfigurationRouteCreate{}, false
		}
		last = l
		found = found || l == locale
		slots = append(slots, contracts.LocaleArtifactTarget{Locale: l, ArtifactManifestFileID: id})
	}
	target, e := contracts.NewStaticArtifactTarget(locale, slots)
	if e != nil || !found {
		return contracts.ConfigurationRouteCreate{}, false
	}
	return contracts.ConfigurationRouteCreate{Path: path, Match: match, Target: target}, true
}
func (h *SiteRoute) checked(ctx context.Context, v map[string]any) (contracts.ConfigurationRouteCreate, bool) {
	req, ok := siteRouteInput(v)
	if !ok || h == nil || h.Artifacts == nil || h.Router == nil {
		return req, false
	}
	for _, slot := range req.Target.LocaleTargets {
		a, e := contracts.Call(ctx, h.Artifacts, contracts.ConfigurationArtifactLookupOperation(), contracts.ConfigurationRouteID{ID: slot.ArtifactManifestFileID})
		if e != nil || a.Path != req.Path || a.Locale != slot.Locale {
			return req, false
		}
	}
	return req, true
}
func (h *SiteRoute) Validate(ctx context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "site_route"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := h.checked(ctx, v); !ok {
		return diagnostic("INVALID_SITE_ARTIFACT", "artifacts")
	}
	return nil
}
func siteRouteActual(r contracts.Route) (core.ConfigurationActual, error) {
	if (r.Match != contracts.MatchExact && r.Match != contracts.MatchPrefix) || r.Target.Kind != contracts.TargetStaticSiteArtifact {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	rows := make([]any, 0, len(r.Target.LocaleTargets))
	last := ""
	for _, s := range r.Target.LocaleTargets {
		if s.Locale <= last {
			return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
		}
		last = s.Locale
		rows = append(rows, map[string]any{"locale": s.Locale, "file_id": s.ArtifactManifestFileID})
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"path": r.Path, "match": r.Match, "default_locale": r.Target.DefaultLocale, "artifacts": rows}, Outputs: map[string]any{"id": r.ID, "revision": float64(r.Revision)}}, nil
}
func (h *SiteRoute) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	if h == nil || h.Router == nil || !validUUID(id) {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	r, e := h.Router.Get(ctx, id)
	if e != nil {
		return core.ConfigurationActual{}, e
	}
	return siteRouteActual(r)
}
func (h *SiteRoute) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	req, ok := h.checked(ctx, c.Desired)
	if !ok || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	req.OperationID = c.OperationID
	r, e := h.Router.Create(ctx, req)
	if e != nil {
		return "", nil, routeMutationError(e)
	}
	a, e := siteRouteActual(r)
	return r.ID, a.Outputs, e
}
func (h *SiteRoute) Update(ctx context.Context, id string, c core.ConfigurationChange) (map[string]any, error) {
	req, ok := h.checked(ctx, c.Desired)
	rev, valid := verifiedRevision(c.Actual)
	actualID, _ := c.Actual.Outputs["id"].(string)
	if !ok || !valid || id != actualID {
		return nil, core.ErrConfigurationRejected
	}
	r, e := h.Router.Get(ctx, id)
	if e != nil {
		return nil, e
	}
	if r.Revision != rev || r.Path != req.Path || r.Match != req.Match {
		return nil, core.ErrConfigurationRejected
	}
	r, e = h.Router.Update(ctx, contracts.ConfigurationRouteUpdate{ID: id, Revision: rev, Target: req.Target})
	if e != nil {
		return nil, e
	}
	a, e := siteRouteActual(r)
	return a.Outputs, e
}

var _ BoundDriver = (*SiteRoute)(nil)
