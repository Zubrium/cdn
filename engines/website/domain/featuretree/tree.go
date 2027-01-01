// Package featuretree validates and materializes pinned page composition without executing features.
package featuretree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

var (
	ErrInvalid     = errors.New("invalid feature tree")
	ErrConflict    = errors.New("feature tree edit conflict")
	idPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	digestPattern  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
)

// Catalog must resolve the exact immutable build and verify its manifest digest.
type Catalog interface {
	Capabilities(wire.Pin) (wire.Capabilities, error)
}

type Limits struct {
	MaxNodes int
	MaxDepth int
}

// Validate checks a complete materialized tree against pinned manifests.
func Validate(tree wire.Tree, catalog Catalog, limits Limits) error {
	if catalog == nil || limits.MaxNodes < 1 || limits.MaxDepth < 1 ||
		len(tree.Placements) == 0 || len(tree.Placements) > limits.MaxNodes {
		return ErrInvalid
	}
	type node struct {
		placement wire.Placement
		caps      wire.Capabilities
		depth     int
		slots     map[string]wire.Slot
	}
	nodes := make(map[string]node, len(tree.Placements))
	counts := make(map[[2]string]int)
	for i, p := range tree.Placements {
		if !idPattern.MatchString(p.ID) || !idPattern.MatchString(p.Feature.Key) ||
			!versionPattern.MatchString(p.Feature.Version) || !digestPattern.MatchString(p.Feature.Digest) ||
			!object(p.Arguments) || !object(p.Bindings) {
			return fmt.Errorf("%w: placement %q", ErrInvalid, p.ID)
		}
		if _, exists := nodes[p.ID]; exists {
			return fmt.Errorf("%w: duplicate placement %q", ErrInvalid, p.ID)
		}
		caps, err := catalog.Capabilities(p.Feature)
		if err != nil || !caps.UI || (p.Mode != wire.Prerender && p.Mode != wire.Client) || !containsMode(caps.Modes, p.Mode) {
			return fmt.Errorf("%w: feature or mode for %q", ErrInvalid, p.ID)
		}
		depth := 1
		if i == 0 {
			if p.ParentID != "" || p.Slot != "" || !caps.Document || p.Mode != wire.Prerender {
				return fmt.Errorf("%w: document root", ErrInvalid)
			}
		} else {
			parent, ok := nodes[p.ParentID]
			slot, slotOK := parent.slots[p.Slot]
			if !ok || !slotOK || !contains(slot.Accepts, p.Feature.Key) || caps.Document ||
				(parent.placement.Mode == wire.Client && p.Mode == wire.Prerender) {
				return fmt.Errorf("%w: parent or slot for %q", ErrInvalid, p.ID)
			}
			depth = parent.depth + 1
			counts[[2]string{p.ParentID, p.Slot}]++
		}
		if depth > limits.MaxDepth {
			return fmt.Errorf("%w: depth", ErrInvalid)
		}
		slots := make(map[string]wire.Slot, len(caps.Slots))
		for _, slot := range caps.Slots {
			if !idPattern.MatchString(slot.ID) || slot.Min < 0 || slot.Max < slot.Min || len(slot.Accepts) == 0 {
				return fmt.Errorf("%w: manifest slot", ErrInvalid)
			}
			if _, exists := slots[slot.ID]; exists {
				return fmt.Errorf("%w: duplicate slot", ErrInvalid)
			}
			slots[slot.ID] = slot
		}
		if err := validatePolicy(p.Policy, slots); err != nil {
			return fmt.Errorf("%w: policy for %q", err, p.ID)
		}
		nodes[p.ID] = node{p, caps, depth, slots}
	}
	for id, n := range nodes {
		for slotID, slot := range n.slots {
			count := counts[[2]string{id, slotID}]
			if count < slot.Min || count > slot.Max {
				return fmt.Errorf("%w: cardinality for %s/%s", ErrInvalid, id, slotID)
			}
		}
	}
	return nil
}

// Materialize applies only authorized local insertions and exact-path replacements.
// The parent and edits remain unchanged on every failure.
func Materialize(parent wire.Tree, edits wire.Edits, catalog Catalog, limits Limits) (wire.Tree, error) {
	if err := Validate(parent, catalog, limits); err != nil {
		return wire.Tree{}, err
	}
	encoded, err := json.Marshal(parent)
	if err != nil {
		return wire.Tree{}, err
	}
	var result wire.Tree
	if err := json.Unmarshal(encoded, &result); err != nil {
		return wire.Tree{}, err
	}
	inherited := make(map[string]int, len(result.Placements))
	for i, p := range result.Placements {
		inherited[p.ID] = i
	}
	seen := make(map[[3]string]bool)
	for _, edit := range edits.Overrides {
		i, ok := inherited[edit.PlacementID]
		key := [3]string{edit.PlacementID, edit.Area, edit.Path}
		if !ok || seen[key] {
			return wire.Tree{}, ErrConflict
		}
		seen[key] = true
		p := &result.Placements[i]
		var target *json.RawMessage
		var allowed []string
		switch edit.Area {
		case "arguments":
			target, allowed = &p.Arguments, p.Policy.ArgumentPaths
		case "bindings":
			target, allowed = &p.Bindings, p.Policy.BindingPaths
		default:
			return wire.Tree{}, ErrConflict
		}
		if !contains(allowed, edit.Path) {
			return wire.Tree{}, ErrConflict
		}
		replaced, err := replace(*target, edit.Path, edit.Value)
		if err != nil {
			return wire.Tree{}, fmt.Errorf("%w: %s", ErrConflict, edit.Path)
		}
		*target = replaced
	}
	for _, insert := range edits.Inserts {
		p := insert.Placement
		if _, exists := inherited[p.ID]; exists {
			return wire.Tree{}, ErrConflict
		}
		parentIndex := index(result.Placements, p.ParentID)
		if parentIndex < 0 {
			return wire.Tree{}, ErrConflict
		}
		if _, isInherited := inherited[p.ParentID]; isInherited &&
			!contains(result.Placements[parentIndex].Policy.InsertSlots, p.Slot) {
			return wire.Tree{}, ErrConflict
		}
		if index(result.Placements, p.ID) >= 0 {
			return wire.Tree{}, ErrConflict
		}
		position := len(result.Placements)
		if insert.BeforeID != "" {
			position = index(result.Placements, insert.BeforeID)
			if position <= parentIndex {
				return wire.Tree{}, ErrConflict
			}
			sibling := result.Placements[position]
			if sibling.ParentID != p.ParentID || sibling.Slot != p.Slot {
				return wire.Tree{}, ErrConflict
			}
		}
		// Inherited indices shift when a local node is inserted.
		result.Placements = append(result.Placements, wire.Placement{})
		copy(result.Placements[position+1:], result.Placements[position:])
		result.Placements[position] = p
		for id := range inherited {
			inherited[id] = index(result.Placements, id)
		}
	}
	if err := Validate(result, catalog, limits); err != nil {
		return wire.Tree{}, err
	}
	return result, nil
}

func validatePolicy(p wire.Policy, slots map[string]wire.Slot) error {
	seen := map[string]bool{}
	for _, id := range p.InsertSlots {
		if _, ok := slots[id]; !ok || seen[id] {
			return ErrInvalid
		}
		seen[id] = true
	}
	for _, paths := range [][]string{p.ArgumentPaths, p.BindingPaths} {
		seen = map[string]bool{}
		for _, path := range paths {
			if _, ok := pointer(path); !ok || seen[path] {
				return ErrInvalid
			}
			seen[path] = true
		}
	}
	return nil
}

func object(raw json.RawMessage) bool {
	var v map[string]json.RawMessage
	return json.Unmarshal(raw, &v) == nil && v != nil
}

func pointer(path string) ([]string, bool) {
	if !strings.HasPrefix(path, "/") {
		return nil, false
	}
	parts := strings.Split(path[1:], "/")
	for i, part := range parts {
		for j := 0; j < len(part); j++ {
			if part[j] == '~' {
				if j+1 >= len(part) || (part[j+1] != '0' && part[j+1] != '1') {
					return nil, false
				}
				j++
			}
		}
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
	}
	return parts, true
}

func decode(raw json.RawMessage) (any, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil, false
	}
	var extra any
	return v, errors.Is(d.Decode(&extra), io.EOF)
}

func replace(raw json.RawMessage, path string, value json.RawMessage) (json.RawMessage, error) {
	parts, ok := pointer(path)
	root, valid := decode(raw)
	next, validValue := decode(value)
	if !ok || !valid || !validValue {
		return nil, ErrInvalid
	}
	var visit func(any, int) (any, error)
	visit = func(current any, depth int) (any, error) {
		if depth == len(parts) {
			return next, nil
		}
		switch v := current.(type) {
		case map[string]any:
			child, exists := v[parts[depth]]
			if !exists {
				return nil, ErrInvalid
			}
			replaced, err := visit(child, depth+1)
			if err != nil {
				return nil, err
			}
			v[parts[depth]] = replaced
		case []any:
			n, err := strconv.Atoi(parts[depth])
			if err != nil || n < 0 || n >= len(v) || strconv.Itoa(n) != parts[depth] {
				return nil, ErrInvalid
			}
			replaced, err := visit(v[n], depth+1)
			if err != nil {
				return nil, err
			}
			v[n] = replaced
		default:
			return nil, ErrInvalid
		}
		return current, nil
	}
	updated, err := visit(root, 0)
	if err != nil {
		return nil, err
	}
	return json.Marshal(updated)
}

func index(nodes []wire.Placement, id string) int {
	for i := range nodes {
		if nodes[i].ID == id {
			return i
		}
	}
	return -1
}
func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
func containsMode(values []wire.RenderMode, value wire.RenderMode) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
