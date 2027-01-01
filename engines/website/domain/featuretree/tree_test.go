package featuretree_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tree "github.com/Zubrium/cdn/engines/website/domain/featuretree"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

type catalog map[string]wire.Capabilities

func (c catalog) Capabilities(pin wire.Pin) (wire.Capabilities, error) {
	v, ok := c[pin.Key]
	if !ok || pin.Version != "1.0.0" || pin.Digest != strings.Repeat("a", 64) {
		return wire.Capabilities{}, errors.New("unknown pin")
	}
	return v, nil
}

func fixture() (wire.Tree, catalog, tree.Limits) {
	pin := func(key string) wire.Pin {
		return wire.Pin{Key: key, Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	}
	c := catalog{
		"document": {UI: true, Document: true, Modes: []wire.RenderMode{wire.Prerender},
			Slots: []wire.Slot{{ID: "body", Accepts: []string{"card"}, Min: 0, Max: 5}}},
		"card": {UI: true, Modes: []wire.RenderMode{wire.Prerender, wire.Client},
			Slots: []wire.Slot{{ID: "content", Accepts: []string{"card"}, Min: 0, Max: 2}}},
	}
	p := func(id, parent, slot string, feature wire.Pin) wire.Placement {
		return wire.Placement{ID: id, ParentID: parent, Slot: slot, Feature: feature, Mode: wire.Prerender,
			Arguments: json.RawMessage(`{"label":"old","a/b":{"x":1}}`), Bindings: json.RawMessage(`{}`)}
	}
	root := p("root", "", "", pin("document"))
	root.Policy.InsertSlots = []string{"body"}
	card := p("first", "root", "body", pin("card"))
	card.Policy = wire.Policy{InsertSlots: []string{"content"}, ArgumentPaths: []string{"/label", "/a~1b/x"}}
	return wire.Tree{Placements: []wire.Placement{root, card}}, c, tree.Limits{MaxNodes: 10, MaxDepth: 4}
}

func TestMaterializePreservesParentAndInheritedOrder(t *testing.T) {
	parent, catalog, limits := fixture()
	before, _ := json.Marshal(parent)
	p := parent.Placements[1]
	p.ID, p.ParentID, p.Slot, p.Policy = "second", "root", "body", wire.Policy{}
	edits := wire.Edits{
		Inserts:   []wire.Insert{{Placement: p, BeforeID: "first"}},
		Overrides: []wire.Override{{PlacementID: "first", Area: "arguments", Path: "/a~1b/x", Value: json.RawMessage(`2`)}},
	}
	result, err := tree.Materialize(parent, edits, catalog, limits)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Placements) != 3 || result.Placements[1].ID != "second" || result.Placements[2].ID != "first" {
		t.Fatalf("unexpected order: %+v", result.Placements)
	}
	if !strings.Contains(string(result.Placements[2].Arguments), `"x":2`) {
		t.Fatal(string(result.Placements[2].Arguments))
	}
	after, _ := json.Marshal(parent)
	if string(before) != string(after) {
		t.Fatal("parent mutated")
	}
}

func TestRejectProtectedAndMalformedEdits(t *testing.T) {
	parent, catalog, limits := fixture()
	for _, edit := range []wire.Override{
		{PlacementID: "first", Area: "arguments", Path: "/hidden", Value: json.RawMessage(`1`)},
		{PlacementID: "first", Area: "arguments", Path: "/a~2b", Value: json.RawMessage(`1`)},
		{PlacementID: "missing", Area: "arguments", Path: "/label", Value: json.RawMessage(`1`)},
		{PlacementID: "first", Area: "bindings", Path: "/label", Value: json.RawMessage(`1`)},
	} {
		if _, err := tree.Materialize(parent, wire.Edits{Overrides: []wire.Override{edit}}, catalog, limits); !errors.Is(err, tree.ErrConflict) {
			t.Fatalf("%+v: %v", edit, err)
		}
	}
}

func TestValidateRejectsInvalidTrees(t *testing.T) {
	for name, mutate := range map[string]func(*wire.Tree){
		"duplicate":      func(v *wire.Tree) { v.Placements[1].ID = "root" },
		"missing parent": func(v *wire.Tree) { v.Placements[1].ParentID = "missing" },
		"unknown slot":   func(v *wire.Tree) { v.Placements[1].Slot = "unknown" },
		"wrong feature":  func(v *wire.Tree) { v.Placements[1].Feature.Key = "document" },
		"bad pin":        func(v *wire.Tree) { v.Placements[1].Feature.Digest = "bad" },
		"client parent": func(v *wire.Tree) {
			v.Placements[1].Mode = wire.Client
			child := v.Placements[1]
			child.ID, child.ParentID, child.Slot, child.Mode = "child", "first", "content", wire.Prerender
			v.Placements = append(v.Placements, child)
		},
	} {
		t.Run(name, func(t *testing.T) {
			value, catalog, limits := fixture()
			mutate(&value)
			if err := tree.Validate(value, catalog, limits); !errors.Is(err, tree.ErrInvalid) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestInsertionRequiresPermission(t *testing.T) {
	parent, catalog, limits := fixture()
	parent.Placements[0].Policy.InsertSlots = nil
	p := parent.Placements[1]
	p.ID = "new"
	if _, err := tree.Materialize(parent, wire.Edits{Inserts: []wire.Insert{{Placement: p}}}, catalog, limits); !errors.Is(err, tree.ErrConflict) {
		t.Fatalf("got %v", err)
	}
}

func TestValidateEnforcesDepthAndNodeLimits(t *testing.T) {
	value, catalog, limits := fixture()
	limits.MaxDepth = 1
	if err := tree.Validate(value, catalog, limits); !errors.Is(err, tree.ErrInvalid) {
		t.Fatalf("depth limit: %v", err)
	}
	limits.MaxDepth = 10
	limits.MaxNodes = 1
	if err := tree.Validate(value, catalog, limits); !errors.Is(err, tree.ErrInvalid) {
		t.Fatalf("node limit: %v", err)
	}
}
