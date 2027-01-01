package prerender

import (
	"encoding/json"
	"reflect"

	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

// validLibraryGraph rejects missing, cyclic and undeclared packages at the
// worker boundary. Version ranges are resolved against immutable pins by Website.
func validLibraryGraph(page PagePlan, packages map[string]FeaturePackage) bool {
	state := map[string]uint8{}
	var visit func(string) bool
	visit = func(key string) bool {
		if state[key] == 1 {
			return false
		}
		if state[key] == 2 {
			return true
		}
		pkg, ok := packages[key]
		var manifest featureManifestProjection
		if !ok || json.Unmarshal(pkg.Manifest, &manifest) != nil || featuretree.ValidateCapabilities(manifest.Composition) != nil {
			return false
		}
		state[key] = 1
		for _, dep := range manifest.Composition.Dependencies {
			provider, ok := packages[dep.Key]
			var target featureManifestProjection
			if !ok || json.Unmarshal(provider.Manifest, &target) != nil || target.Composition == nil ||
				len(target.Composition.Exports) == 0 || target.Composition.LibraryAPI != dep.APIVersion || !visit(dep.Key) {
				return false
			}
		}
		state[key] = 2
		return true
	}
	for _, placement := range page.Placements {
		if !visit(placement.FeatureKey) {
			return false
		}
	}
	return len(state) == len(packages)
}

// validPlacementTree checks the wire tree against the verified package manifests.
// The worker repeats these checks at its trust boundary before executing any code.
func validPlacementTree(page PagePlan, packages map[string]FeaturePackage) bool {
	if len(page.Placements) == 0 || len(page.Placements) > featuretree.MaxPlacements {
		return false
	}
	type node struct {
		mode  featuretree.RenderMode
		depth int
		slots map[string]featuretree.Slot
	}
	nodes := map[string]node{}
	counts := map[[2]string]int{}
	for i, placement := range page.Placements {
		if _, exists := nodes[placement.ID]; exists {
			return false
		}
		pkg, ok := packages[placement.FeatureKey]
		var manifest featureManifestProjection
		if !ok || json.Unmarshal(pkg.Manifest, &manifest) != nil ||
			featuretree.ValidateCapabilities(manifest.Composition) != nil || !manifest.Composition.UI {
			return false
		}
		caps := manifest.Composition
		modeOK := false
		for _, mode := range caps.Modes {
			if mode == placement.Mode {
				modeOK = true
			}
		}
		if !modeOK {
			return false
		}
		depth := 1
		if i == 0 {
			if placement.ParentID != "" || placement.Slot != "" || !caps.Document || placement.Mode != featuretree.Prerender ||
				!reflect.DeepEqual(placement.Context.Document, &DocumentContext{Title: page.Title, Description: page.Description, Robots: page.Robots, OGMetadata: page.OGMetadata}) {
				return false
			}
		} else {
			parent, exists := nodes[placement.ParentID]
			slot, ok := parent.slots[placement.Slot]
			if !exists || !ok || caps.Document || placement.Context.Document != nil ||
				(parent.mode == featuretree.Client && placement.Mode == featuretree.Prerender) {
				return false
			}
			accepted := false
			for _, key := range slot.Accepts {
				if key == placement.FeatureKey {
					accepted = true
				}
			}
			if !accepted {
				return false
			}
			depth = parent.depth + 1
			counts[[2]string{placement.ParentID, placement.Slot}]++
		}
		if depth > featuretree.MaxDepth || len(placement.Slots) != len(caps.Slots) {
			return false
		}
		slots := map[string]featuretree.Slot{}
		for j, slot := range caps.Slots {
			if placement.Slots[j] != slot.ID {
				return false
			}
			slots[slot.ID] = slot
		}
		nodes[placement.ID] = node{placement.Mode, depth, slots}
	}
	for id, node := range nodes {
		for slotID, slot := range node.slots {
			count := counts[[2]string{id, slotID}]
			if count < slot.Min || count > slot.Max {
				return false
			}
		}
	}
	return true
}
