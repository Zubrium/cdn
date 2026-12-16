package application

import (
	"encoding/json"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

// allocatePlacementIDs replaces draft-local identifiers on first save. Inherited
// and previously saved placements retain their identities, including on detach.
func allocatePlacementIDs(config *wire.PageConfig, previous *wire.PageConfig) error {
	data, err := json.Marshal(config)
	if err != nil {
		return websiteapi.ErrUnavailable
	}
	var copy wire.PageConfig
	if json.Unmarshal(data, &copy) != nil {
		return websiteapi.ErrUnavailable
	}
	existing := map[string]bool{}
	used := map[string]bool{}
	if previous != nil {
		for _, p := range previous.Tree.Placements {
			existing[p.ID] = true
		}
	}
	for _, p := range copy.Tree.Placements {
		used[p.ID] = true
	}
	local := map[string]bool{}
	if copy.Inheritance != nil {
		for _, insert := range copy.Inheritance.Edits.Inserts {
			local[insert.Placement.ID] = true
		}
	}
	replacements := map[string]string{}
	for _, p := range copy.Tree.Placements {
		if existing[p.ID] || copy.Inheritance != nil && !local[p.ID] {
			continue
		}
		id, err := randomUUID()
		if err != nil || used[id] {
			return websiteapi.ErrUnavailable
		}
		used[id] = true
		replacements[p.ID] = id
	}
	replace := func(id string) string {
		if value, ok := replacements[id]; ok {
			return value
		}
		return id
	}
	for i := range copy.Tree.Placements {
		p := &copy.Tree.Placements[i]
		p.ID, p.ParentID = replace(p.ID), replace(p.ParentID)
	}
	if copy.Inheritance != nil {
		for i := range copy.Inheritance.Edits.Inserts {
			insert := &copy.Inheritance.Edits.Inserts[i]
			insert.Placement.ID = replace(insert.Placement.ID)
			insert.Placement.ParentID = replace(insert.Placement.ParentID)
			insert.BeforeID = replace(insert.BeforeID)
		}
		for i := range copy.Inheritance.Edits.Overrides {
			edit := &copy.Inheritance.Edits.Overrides[i]
			edit.PlacementID = replace(edit.PlacementID)
		}
	}
	*config = copy
	return nil
}
