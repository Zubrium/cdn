package productconfig

import (
	"encoding/json"
	"reflect"

	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type placementSpec struct {
	ID         string             `json:"id"`
	ParentID   string             `json:"parent_id"`
	Slot       string             `json:"slot"`
	FeatureKey string             `json:"feature_key"`
	Version    string             `json:"version"`
	Digest     string             `json:"digest"`
	Mode       string             `json:"mode"`
	Arguments  string             `json:"arguments_json"`
	Bindings   string             `json:"bindings_json"`
	Policy     featuretree.Policy `json:"policy"`
}
type insertSpec struct {
	Placement placementSpec `json:"placement"`
	BeforeID  string        `json:"before_id"`
}
type overrideSpec struct {
	PlacementID string `json:"placement_id"`
	Area        string `json:"area"`
	Path        string `json:"path"`
	Value       string `json:"value_json"`
}
type inheritanceSpec struct {
	Parent    featuretree.ParentPin `json:"parent"`
	Inserts   []insertSpec          `json:"inserts"`
	Overrides []overrideSpec        `json:"overrides"`
}
type treeSpec struct {
	FormatVersion int              `json:"format_version"`
	Placements    []placementSpec  `json:"placements"`
	Inheritance   *inheritanceSpec `json:"inheritance,omitempty"`
}

func treeField() core.ConfigurationField {
	str := func() core.ConfigurationField { return scalar("string", true) }
	policy := object(map[string]core.ConfigurationField{
		"insert_slots": list(str(), false), "argument_paths": list(str(), false), "binding_paths": list(str(), false),
	}, false)
	placement := object(map[string]core.ConfigurationField{
		"id": str(), "parent_id": str(), "slot": str(), "feature_key": str(), "version": str(), "digest": str(),
		"mode": str(), "arguments_json": str(), "bindings_json": str(), "policy": policy,
	}, false)
	parent := object(map[string]core.ConfigurationField{"page_id": str(), "snapshot_id": str(), "revision": scalar("number", true)}, false)
	insert := object(map[string]core.ConfigurationField{"placement": placement, "before_id": str()}, false)
	override := object(map[string]core.ConfigurationField{"placement_id": str(), "area": str(), "path": str(), "value_json": str()}, false)
	inherit := object(map[string]core.ConfigurationField{"parent": parent, "inserts": list(insert, false), "overrides": list(override, false)}, false)
	inherit.Required = false
	return object(map[string]core.ConfigurationField{"format_version": scalar("number", true), "placements": list(placement, false), "inheritance": inherit}, false)
}
func rawCanonical(raw json.RawMessage) string {
	canonical, err := canonicalJSON(raw)
	if err != nil {
		return ""
	}
	return canonical
}
func stringList(v []string) []string { return append([]string{}, v...) }
func placementValue(p featuretree.Placement) placementSpec {
	return placementSpec{ID: p.ID, ParentID: p.ParentID, Slot: p.Slot, FeatureKey: p.Feature.Key, Version: p.Feature.Version, Digest: p.Feature.Digest,
		Mode: string(p.Mode), Arguments: rawCanonical(p.Arguments), Bindings: rawCanonical(p.Bindings), Policy: featuretree.Policy{
			InsertSlots: stringList(p.Policy.InsertSlots), ArgumentPaths: stringList(p.Policy.ArgumentPaths), BindingPaths: stringList(p.Policy.BindingPaths)}}
}
func treeValue(cfg featuretree.PageConfig) map[string]any {
	t := treeSpec{FormatVersion: cfg.FormatVersion, Placements: []placementSpec{}}
	for _, p := range cfg.Tree.Placements {
		t.Placements = append(t.Placements, placementValue(p))
	}
	if cfg.Inheritance != nil {
		i := &inheritanceSpec{Parent: cfg.Inheritance.Parent, Inserts: []insertSpec{}, Overrides: []overrideSpec{}}
		for _, v := range cfg.Inheritance.Edits.Inserts {
			i.Inserts = append(i.Inserts, insertSpec{placementValue(v.Placement), v.BeforeID})
		}
		for _, v := range cfg.Inheritance.Edits.Overrides {
			i.Overrides = append(i.Overrides, overrideSpec{v.PlacementID, v.Area, v.Path, rawCanonical(v.Value)})
		}
		t.Inheritance = i
	}
	return jsonValue(t).(map[string]any)
}
func placementInput(p placementSpec) (featuretree.Placement, bool) {
	args, err := canonicalJSON([]byte(p.Arguments))
	if err != nil || args != p.Arguments {
		return featuretree.Placement{}, false
	}
	bindings, err := canonicalJSON([]byte(p.Bindings))
	if err != nil || bindings != p.Bindings {
		return featuretree.Placement{}, false
	}
	return featuretree.Placement{ID: p.ID, ParentID: p.ParentID, Slot: p.Slot, Feature: featuretree.Pin{Key: p.FeatureKey, Version: p.Version, Digest: p.Digest},
		Mode: featuretree.RenderMode(p.Mode), Arguments: json.RawMessage(args), Bindings: json.RawMessage(bindings), Policy: p.Policy}, true
}
func treeInput(value any, pageID, name string) (featuretree.PageConfig, bool) {
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > 8<<20 {
		return featuretree.PageConfig{}, false
	}
	var t treeSpec
	if json.Unmarshal(raw, &t) != nil || t.FormatVersion != featuretree.PageFormatVersion || t.Placements == nil {
		return featuretree.PageConfig{}, false
	}
	cfg := featuretree.PageConfig{FormatVersion: t.FormatVersion, Tree: featuretree.Tree{Placements: []featuretree.Placement{}}}
	cfg.Page.ID = pageID
	cfg.Page.Name = name
	for _, p := range t.Placements {
		v, ok := placementInput(p)
		if !ok {
			return featuretree.PageConfig{}, false
		}
		cfg.Tree.Placements = append(cfg.Tree.Placements, v)
	}
	if t.Inheritance != nil {
		i := &featuretree.Inheritance{Parent: t.Inheritance.Parent, Edits: featuretree.Edits{Inserts: []featuretree.Insert{}, Overrides: []featuretree.Override{}}}
		for _, p := range t.Inheritance.Inserts {
			v, ok := placementInput(p.Placement)
			if !ok {
				return featuretree.PageConfig{}, false
			}
			i.Edits.Inserts = append(i.Edits.Inserts, featuretree.Insert{Placement: v, BeforeID: p.BeforeID})
		}
		for _, o := range t.Inheritance.Overrides {
			v, err := canonicalJSON([]byte(o.Value))
			if err != nil || v != o.Value {
				return featuretree.PageConfig{}, false
			}
			i.Edits.Overrides = append(i.Edits.Overrides, featuretree.Override{PlacementID: o.PlacementID, Area: o.Area, Path: o.Path, Value: json.RawMessage(v)})
		}
		cfg.Inheritance = i
	}
	if !reflect.DeepEqual(treeValue(cfg), value) {
		return featuretree.PageConfig{}, false
	}
	return cfg, true
}
