package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"sort"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	"github.com/Zubrium/cdn/engines/website/domain/featuretree"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

type pinnedTreeCatalog struct {
	ctx       context.Context
	store     RecordStore
	cache     map[wire.Pin]wire.Capabilities
	manifests map[wire.Pin]featureruntime.Manifest
}

func (c *pinnedTreeCatalog) Capabilities(pin wire.Pin) (wire.Capabilities, error) {
	if value, ok := c.cache[pin]; ok {
		return value, nil
	}
	record, err := c.store.Get(c.ctx, websiterepo.FeatureVersionKey(pin.Key, pin.Version))
	if err != nil {
		return wire.Capabilities{}, err
	}
	build, err := decodeFeatureVersionRecord(record, pin.Key, pin.Version)
	if err != nil || build.Digest != pin.Digest {
		return wire.Capabilities{}, websiteapi.ErrInvalid
	}
	files := make(map[string]struct{}, len(build.Files))
	for name := range build.Files {
		files[name] = struct{}{}
	}
	manifest, err := featureruntime.ValidateManifest(build.Manifest, files)
	if err != nil || manifest.Composition == nil {
		return wire.Capabilities{}, websiteapi.ErrInvalid
	}
	c.cache[pin] = *manifest.Composition
	if c.manifests == nil {
		c.manifests = make(map[wire.Pin]featureruntime.Manifest)
	}
	c.manifests[pin] = manifest
	return *manifest.Composition, nil
}

func decodeFeaturePage(raw json.RawMessage) (wire.PageConfig, bool, error) {
	var header struct {
		Version int `json:"format_version"`
	}
	if json.Unmarshal(raw, &header) != nil {
		return wire.PageConfig{}, false, websiteapi.ErrInvalid
	}
	if header.Version != wire.PageFormatVersion {
		return wire.PageConfig{}, false, nil
	}
	var config wire.PageConfig
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&config) != nil {
		return wire.PageConfig{}, true, websiteapi.ErrInvalid
	}
	var extra any
	if !errors.Is(decoder.Decode(&extra), io.EOF) {
		return wire.PageConfig{}, true, websiteapi.ErrInvalid
	}
	return config, true, nil
}

func (s *Service) validateFeaturePage(ctx context.Context, config wire.PageConfig) error {
	return s.validateFeaturePageIdentity(ctx, config, false)
}

// ValidatePageConfiguration applies Website's read-only structural and library
// checks before a configuration operation writes a page or snapshot.
func (s *Service) ValidatePageConfiguration(ctx context.Context, config wire.PageConfig) error {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return err
	}
	if err := s.validateFeaturePageIdentity(ctx, config, config.Page.ID == ""); err != nil {
		return err
	}
	previous, err := s.pinnedParentConfig(ctx, config)
	if err != nil {
		return err
	}
	return s.lockFeaturePage(ctx, &config, previous)
}

func (s *Service) validateFeaturePageIdentity(ctx context.Context, config wire.PageConfig, creating bool) error {
	if config.FormatVersion != wire.PageFormatVersion || (!creating && !snapshotIDPattern.MatchString(config.Page.ID)) || (creating && config.Page.ID != "") ||
		!validSnapshotName(config.Page.Name) {
		return websiteapi.ErrInvalid
	}
	for _, placement := range config.Tree.Placements {
		if placement.Policy.InsertSlots == nil || placement.Policy.ArgumentPaths == nil || placement.Policy.BindingPaths == nil {
			return websiteapi.ErrInvalid
		}
	}
	if config.Inheritance != nil && (config.Inheritance.Edits.Inserts == nil || config.Inheritance.Edits.Overrides == nil) {
		return websiteapi.ErrInvalid
	}
	catalog := &pinnedTreeCatalog{ctx: ctx, store: s.store, cache: make(map[wire.Pin]wire.Capabilities)}
	limits := featuretree.Limits{MaxNodes: wire.MaxPlacements, MaxDepth: wire.MaxDepth}
	if featuretree.Validate(config.Tree, catalog, limits) != nil {
		return websiteapi.ErrInvalid
	}
	if err := s.validateTreeValues(ctx, config, catalog); err != nil {
		return err
	}
	if config.Inheritance == nil {
		return nil
	}

	seen := map[string]bool{config.Page.ID: true}
	pin := config.Inheritance.Parent
	var parent wire.PageConfig
	for depth := 0; ; depth++ {
		if depth >= wire.MaxDepth || !snapshotIDPattern.MatchString(pin.PageID) ||
			!snapshotIDPattern.MatchString(pin.SnapshotID) || pin.Revision < 1 || seen[pin.PageID] {
			return websiteapi.ErrInvalid
		}
		seen[pin.PageID] = true
		page, _, err := s.loadPage(ctx, pin.PageID)
		if err != nil {
			return err
		}
		if !page.TemplateEnabled || page.LifecycleState != "active" {
			return websiteapi.ErrConflict
		}
		snapshot, record, err := s.snapshotInPage(ctx, pin.PageID, pin.SnapshotID)
		if err != nil {
			return err
		}
		if snapshot.State != "ready" || record.Revision != pin.Revision || snapshot.Payload == nil {
			return websiteapi.ErrConflict
		}
		ancestor, ok, err := decodeFeaturePage(snapshot.Payload.Config)
		if err != nil || !ok {
			return websiteapi.ErrConflict
		}
		if depth == 0 {
			parent = ancestor
		}
		if ancestor.Inheritance == nil {
			break
		}
		pin = ancestor.Inheritance.Parent
	}
	materialized, err := featuretree.Materialize(parent.Tree, config.Inheritance.Edits, catalog, limits)
	if err != nil || !equalFeatureTrees(materialized, config.Tree) {
		return websiteapi.ErrConflict
	}
	return nil
}

func (s *Service) validateTreeValues(ctx context.Context, config wire.PageConfig, catalog *pinnedTreeCatalog) error {
	projected, err := projectFeaturePage(config)
	if err != nil {
		return err
	}
	var model dataModelContract
	var index map[string]map[string]struct{}
	for i, placement := range config.Tree.Placements {
		if _, err := catalog.Capabilities(placement.Feature); err != nil {
			return websiteapi.ErrInvalid
		}
		manifest := catalog.manifests[placement.Feature]
		var arguments map[string]any
		if json.Unmarshal(placement.Arguments, &arguments) != nil ||
			featureruntime.ValidateArguments(manifest.Arguments, arguments) != nil {
			return websiteapi.ErrInvalid
		}
		bindings := projected.Placements[i].DataBindings
		if len(bindings) == 0 {
			continue
		}
		if index == nil {
			stored, err := s.readContentModel(ctx)
			if err != nil {
				return websiteapi.ErrInvalid
			}
			if json.Unmarshal(stored.DataModel, &model) != nil {
				return websiteapi.ErrUnavailable
			}
			index, err = dataModelIndex(stored.DataModel)
			if err != nil {
				return err
			}
		}
		for _, binding := range bindings {
			if binding.Lookup != nil || binding.DetailSEO != nil {
				return websiteapi.ErrInvalid
			}
			if _, err := convertPlacementBinding(binding, index); err != nil {
				return err
			}
		}
		if _, err := resolvePlacementContent(config.Page.ID, projected.Placements[i], manifest, model, ContentBuildProjection{}); err != nil {
			return websiteapi.ErrInvalid
		}
	}
	return nil
}

func equalFeatureTrees(a, b wire.Tree) bool {
	canonical := func(tree wire.Tree) (any, bool) {
		data, err := json.Marshal(tree)
		if err != nil {
			return nil, false
		}
		var value any
		err = json.Unmarshal(data, &value)
		return value, err == nil
	}
	left, ok := canonical(a)
	right, valid := canonical(b)
	return ok && valid && reflect.DeepEqual(left, right)
}

func validateFeaturePageTransition(parent websiteapi.Snapshot, request websiteapi.CreateSnapshotRequest) error {
	if parent.Payload == nil {
		return websiteapi.ErrUnavailable
	}
	before, wasTree, err := decodeFeaturePage(parent.Payload.Config)
	if err != nil {
		return err
	}
	after, isTree, err := decodeFeaturePage(request.Payload.Config)
	if err != nil {
		return err
	}
	if wasTree != isTree {
		return websiteapi.ErrConflict
	}
	if !wasTree {
		if request.DetachFromTemplate {
			return websiteapi.ErrInvalid
		}
		return nil
	}
	detaching := before.Inheritance != nil && after.Inheritance == nil
	if request.DetachFromTemplate != detaching {
		return websiteapi.ErrConflict
	}
	if detaching && !equalFeatureTrees(before.Tree, after.Tree) {
		return websiteapi.ErrConflict
	}
	if before.Inheritance != nil && after.Inheritance != nil &&
		before.Inheritance.Parent.PageID != after.Inheritance.Parent.PageID {
		return websiteapi.ErrConflict
	}
	return nil
}

// projectFeaturePage adapts the validated tree to the Content projection. It does
// not execute a feature or resolve any unpinned build.
func projectFeaturePage(config wire.PageConfig) (snapshotPageProjection, error) {
	page := snapshotPageProjection{ID: config.Page.ID, Name: config.Page.Name}
	for _, p := range config.Tree.Placements {
		build := &snapshotFeatureBuild{FeatureKey: p.Feature.Key, Version: p.Feature.Version, Digest: p.Feature.Digest}
		placement := snapshotPlacementProjection{ID: p.ID, ParentID: p.ParentID, Slot: p.Slot, Mode: p.Mode, Build: build, Arguments: p.Arguments}
		var bindings map[string]json.RawMessage
		if json.Unmarshal(p.Bindings, &bindings) != nil || bindings == nil {
			return snapshotPageProjection{}, websiteapi.ErrInvalid
		}
		keys := make([]string, 0, len(bindings))
		for key := range bindings {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			var binding snapshotDataBinding
			decoder := json.NewDecoder(bytes.NewReader(bindings[key]))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&binding) != nil || binding.InputKey != key {
				return snapshotPageProjection{}, websiteapi.ErrInvalid
			}
			placement.DataBindings = append(placement.DataBindings, binding)
		}
		page.Placements = append(page.Placements, placement)
	}
	return page, nil
}
