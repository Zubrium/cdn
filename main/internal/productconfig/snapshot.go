package productconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type SnapshotAPI interface {
	GetSnapshot(context.Context, string) (contracts.AdminWebsiteSnapshot, error)
	CreateSnapshot(context.Context, contracts.AdminWebsiteCreateSnapshotRequest) (contracts.AdminWebsiteSnapshot, error)
}
type Snapshot struct {
	API                       SnapshotAPI
	Validator                 contracts.Dispatcher
	PollInterval, WaitTimeout time.Duration
}

func SnapshotDescriptor() (core.ConfigurationDescriptor, error) {
	d, err := descriptor("snapshot", "features", map[string]core.ConfigurationField{
		"page_id": scalar("string", true), "parent_id": scalar("string", true), "parent_revision": scalar("number", true),
		"name": scalar("string", true), "tree": treeField(), "metadata_json": scalar("string", true),
		"design_json": scalar("string", true), "detach_from_template": scalar("boolean", true),
	}, map[string]core.ConfigurationField{"id": scalar("string", true), "revision": scalar("number", true),
		"placement_ids_json": scalar("string", true), "dependency_lock_json": scalar("string", true)})
	d.Operations = []string{"create"}
	return d, err
}

func strictJSON(raw string, dst any, max int) bool {
	if len(raw) == 0 || len(raw) > max {
		return false
	}
	canonical, err := canonicalJSON([]byte(raw))
	if err != nil || canonical != raw {
		return false
	}
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil {
		return false
	}
	encoded, err := json.Marshal(dst)
	if err != nil {
		return false
	}
	normalized, err := canonicalJSON(encoded)
	return err == nil && normalized == raw
}
func snapshotInput(v map[string]any) (contracts.AdminWebsiteCreateSnapshotRequest, bool) {
	page, a := v["page_id"].(string)
	parent, b := v["parent_id"].(string)
	revision, c := positiveRevision(v["parent_revision"])
	name, d := v["name"].(string)
	tree, e := v["tree"]
	metadata, f := v["metadata_json"].(string)
	design, g := v["design_json"].(string)
	detach, h := v["detach_from_template"].(bool)
	if !(a && b && c && d && e && f && g && h) || page == "" || parent == "" || name == "" {
		return contracts.AdminWebsiteCreateSnapshotRequest{}, false
	}
	cfg, ok := treeInput(tree, page, name)
	var theme designtokens.Theme
	var meta map[string]json.RawMessage
	if !ok || !strictJSON(design, &theme, 1<<20) || !strictJSON(metadata, &meta, 1<<20) || meta == nil {
		return contracts.AdminWebsiteCreateSnapshotRequest{}, false
	}
	for i, id := range localPlacements(&cfg) {
		if len(id) > 0 && id[0] == 'p' && id != fmt.Sprintf("p%d", i) {
			return contracts.AdminWebsiteCreateSnapshotRequest{}, false
		}
	}
	config, err := json.Marshal(cfg)
	if err != nil {
		return contracts.AdminWebsiteCreateSnapshotRequest{}, false
	}
	return contracts.AdminWebsiteCreateSnapshotRequest{PageID: page, ParentID: parent, ExpectedRevision: revision, Name: name,
		DetachFromTemplate: detach, Payload: contracts.AdminWebsiteSnapshotPayload{Config: config, Metadata: json.RawMessage(metadata), DesignSystem: &theme}}, true
}
func (s *Snapshot) Validate(ctx context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "snapshot"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	req, ok := snapshotInput(v)
	if !ok {
		return diagnostic("INVALID_SNAPSHOT", "tree")
	}
	var cfg featuretree.PageConfig
	if s == nil || s.Validator == nil || json.Unmarshal(req.Payload.Config, &cfg) != nil {
		return diagnostic("VALIDATION_UNAVAILABLE", "tree")
	}
	if _, err := contracts.Call(ctx, s.Validator, contracts.ConfigurationWebsiteValidateOperation(), cfg); err != nil {
		return diagnostic("INVALID_PAGE_COMPOSITION", "tree")
	}
	return nil
}
func (s *Snapshot) ReadID(ctx context.Context, id string) (core.ConfigurationActual, error) {
	if s == nil || s.API == nil || id == "" {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	current, err := s.API.GetSnapshot(ctx, id)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	if current.ParentID == "" || current.Payload == nil || current.Payload.DesignSystem == nil {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	parent, err := s.API.GetSnapshot(ctx, current.ParentID)
	if err != nil || parent.Payload == nil {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	var cfg, previous featuretree.PageConfig
	if json.Unmarshal(current.Payload.Config, &cfg) != nil || json.Unmarshal(parent.Payload.Config, &previous) != nil {
		return core.ConfigurationActual{}, contracts.ErrRecordUnavailable
	}
	existing := map[string]bool{}
	for _, p := range previous.Tree.Placements {
		existing[p.ID] = true
	}
	mapping, reverse := map[string]string{}, map[string]string{}
	for _, id := range localPlacements(&cfg) {
		if existing[id] {
			continue
		}
		symbol := fmt.Sprintf("p%d", len(mapping))
		mapping[symbol] = id
		reverse[id] = symbol
	}
	replace := func(id string) string {
		if value, ok := reverse[id]; ok {
			return value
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
			p := &cfg.Inheritance.Edits.Inserts[i]
			p.Placement.ID = replace(p.Placement.ID)
			p.Placement.ParentID = replace(p.Placement.ParentID)
			p.BeforeID = replace(p.BeforeID)
		}
		for i := range cfg.Inheritance.Edits.Overrides {
			p := &cfg.Inheritance.Edits.Overrides[i]
			p.PlacementID = replace(p.PlacementID)
		}
	}
	lock, err := json.Marshal(cfg.DependencyLock)
	if err != nil {
		return core.ConfigurationActual{}, err
	}

	metadata, err := canonicalJSON(current.Payload.Metadata)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	raw, err := json.Marshal(current.Payload.DesignSystem)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	design, err := canonicalJSON(raw)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	raw, err = json.Marshal(mapping)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	lockJSON, err := canonicalJSON(lock)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"page_id": current.PageID, "parent_id": current.ParentID,
		"parent_revision": float64(parent.Revision), "name": current.Name, "tree": treeValue(cfg), "metadata_json": metadata,
		"design_json": design, "detach_from_template": previous.Inheritance != nil && cfg.Inheritance == nil},
		Outputs: map[string]any{"id": current.ID, "revision": float64(current.Revision), "placement_ids_json": string(raw), "dependency_lock_json": lockJSON}}, nil
}
func (s *Snapshot) Create(ctx context.Context, c core.ConfigurationChange) (string, map[string]any, error) {
	req, ok := snapshotInput(c.Desired)
	if s == nil || s.API == nil || !ok || c.OperationID == "" {
		return "", nil, core.ErrConfigurationRejected
	}
	req.IdempotencyKey = c.OperationID
	snapshot, err := s.API.CreateSnapshot(ctx, req)
	if err != nil {
		return "", nil, err
	}
	if _, err := waitSnapshot(ctx, s.API, snapshot.ID, s.PollInterval, s.WaitTimeout); err != nil {
		return "", nil, err
	}
	actual, err := s.ReadID(ctx, snapshot.ID)
	return snapshot.ID, actual.Outputs, err
}
func (*Snapshot) Update(context.Context, string, core.ConfigurationChange) (map[string]any, error) {
	return nil, core.ErrConfigurationRejected
}

var _ BoundDriver = (*Snapshot)(nil)

// Page creation and snapshot forks may finish their durable provisioning after
// the create call returns. Dependents may only consume a ready snapshot.
func waitSnapshot(ctx context.Context, api interface {
	GetSnapshot(context.Context, string) (contracts.AdminWebsiteSnapshot, error)
}, id string, interval, timeout time.Duration) (contracts.AdminWebsiteSnapshot, error) {
	if id == "" || interval <= 0 || timeout < interval {
		return contracts.AdminWebsiteSnapshot{}, core.ErrConfigurationRejected
	}
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		snapshot, err := api.GetSnapshot(wait, id)
		if err != nil {
			return snapshot, err
		}
		if snapshot.State == "ready" {
			return snapshot, nil
		}
		if snapshot.State != "provisioning" {
			return snapshot, contracts.ErrRecordUnavailable
		}
		select {
		case <-wait.Done():
			return snapshot, wait.Err()
		case <-ticker.C:
		}
	}
}
