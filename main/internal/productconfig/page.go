package productconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type PageAPI interface {
	GetPage(context.Context, string) (contracts.AdminWebsitePage, error)
	GetSnapshot(context.Context, string) (contracts.AdminWebsiteSnapshot, error)
	CreatePage(context.Context, contracts.AdminWebsiteCreatePageRequest) (contracts.AdminWebsitePage, error)
}
type Page struct {
	API                       PageAPI
	Validator                 contracts.Dispatcher
	PollInterval, WaitTimeout time.Duration
}

func PageDescriptor() (core.ConfigurationDescriptor, error) {
	d, err := descriptor("page", "features", map[string]core.ConfigurationField{
		"name": scalar("string", true), "template_enabled": scalar("boolean", true), "tree": treeField(),
	}, map[string]core.ConfigurationField{"id": scalar("string", true), "root_snapshot_id": scalar("string", true),
		"root_snapshot_revision": scalar("number", true), "placement_ids_json": scalar("string", true), "dependency_lock_json": scalar("string", true)})
	d.Operations = []string{"create"}
	return d, err
}

// Local placement IDs are symbolic p0, p1, ... until Website allocates
// persistent IDs. Inherited IDs remain pinned to their parent snapshot.
func localPlacements(cfg *featuretree.PageConfig) []string {
	ids := []string{}
	if cfg.Inheritance != nil {
		for _, insert := range cfg.Inheritance.Edits.Inserts {
			ids = append(ids, insert.Placement.ID)
		}
	} else {
		for _, p := range cfg.Tree.Placements {
			ids = append(ids, p.ID)
		}
	}
	return ids
}
func pageInput(v map[string]any) (contracts.AdminWebsiteCreatePageRequest, bool) {
	name, a := v["name"].(string)
	enabled, b := v["template_enabled"].(bool)
	tree, c := v["tree"]
	if !(a && b && c) || strings.TrimSpace(name) == "" {
		return contracts.AdminWebsiteCreatePageRequest{}, false
	}
	cfg, ok := treeInput(tree, "", name)
	if !ok {
		return contracts.AdminWebsiteCreatePageRequest{}, false
	}
	for i, id := range localPlacements(&cfg) {
		if id != fmt.Sprintf("p%d", i) {
			return contracts.AdminWebsiteCreatePageRequest{}, false
		}
	}
	return contracts.AdminWebsiteCreatePageRequest{Name: name, TemplateEnabled: enabled, FeatureConfig: &cfg}, true
}
func (h *Page) Validate(ctx context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "page"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	req, ok := pageInput(v)
	if !ok {
		return diagnostic("INVALID_PAGE", "tree")
	}
	if h == nil || h.Validator == nil {
		return diagnostic("VALIDATION_UNAVAILABLE", "tree")
	}
	if _, err := contracts.Call(ctx, h.Validator, contracts.ConfigurationWebsiteValidateOperation(), *req.FeatureConfig); err != nil {
		return diagnostic("INVALID_PAGE_COMPOSITION", "tree")
	}
	return nil
}
func projectPage(page contracts.AdminWebsitePage, snapshot contracts.AdminWebsiteSnapshot) (core.ConfigurationActual, error) {
	if snapshot.PageID != page.ID || snapshot.Sequence != 1 || snapshot.Payload == nil {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	var cfg featuretree.PageConfig
	if json.Unmarshal(snapshot.Payload.Config, &cfg) != nil || cfg.Page.ID != page.ID {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	ids := localPlacements(&cfg)
	mapping := map[string]string{}
	reverse := map[string]string{}
	for i, id := range ids {
		symbol := fmt.Sprintf("p%d", i)
		mapping[symbol] = id
		reverse[id] = symbol
	}
	replace := func(id string) string {
		if v, ok := reverse[id]; ok {
			return v
		}
		return id
	}
	for i := range cfg.Tree.Placements {
		p := &cfg.Tree.Placements[i]
		p.ID = replace(p.ID)
		p.ParentID = replace(p.ParentID)
	}
	if cfg.Inheritance != nil {
		for i := range cfg.Inheritance.Edits.Inserts {
			x := &cfg.Inheritance.Edits.Inserts[i]
			x.Placement.ID = replace(x.Placement.ID)
			x.Placement.ParentID = replace(x.Placement.ParentID)
			x.BeforeID = replace(x.BeforeID)
		}
		for i := range cfg.Inheritance.Edits.Overrides {
			x := &cfg.Inheritance.Edits.Overrides[i]
			x.PlacementID = replace(x.PlacementID)
		}
	}
	locks, err := json.Marshal(cfg.DependencyLock)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	lockJSON, err := canonicalJSON(locks)
	if err != nil {
		return core.ConfigurationActual{}, err
	}

	m, err := json.Marshal(mapping)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"name": page.Name, "template_enabled": page.TemplateEnabled, "tree": treeValue(cfg)},
		Outputs: map[string]any{"id": page.ID, "root_snapshot_id": snapshot.ID, "root_snapshot_revision": float64(snapshot.Revision),
			"placement_ids_json": string(m), "dependency_lock_json": lockJSON}}, nil
}
func (h *Page) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	pageID, rootID, ok := strings.Cut(id, "/")
	if h == nil || h.API == nil || !ok || pageID == "" || rootID == "" {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	page, err := h.API.GetPage(ctx, pageID)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	root, err := h.API.GetSnapshot(ctx, rootID)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	return projectPage(page, root)
}
func (h *Page) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	req, ok := pageInput(c.Desired)
	if h == nil || h.API == nil || !ok || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	req.IdempotencyKey = c.OperationID
	page, err := h.API.CreatePage(ctx, req)
	if err != nil {
		return "", nil, err
	}
	id := page.ID + "/" + page.LatestSnapshotID
	if _, err := waitSnapshot(ctx, h.API, page.LatestSnapshotID, h.PollInterval, h.WaitTimeout); err != nil {
		return "", nil, err
	}
	actual, err := h.ReadID(ctx, id)
	return id, actual.Outputs, err
}
func (h *Page) Update(context.Context, string, core.ConfigurationChange) (map[string]any, error) {
	return nil, core.ErrConfigurationRejected
}

var _ BoundDriver = (*Page)(nil)
