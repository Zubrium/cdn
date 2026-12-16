package domain

import (
	"encoding/json"
	"testing"
)

func TestRemovedPlacementSelectionSurvivesPublicationAndReactivates(t *testing.T) {
	const entity = "11111111-1111-4111-8111-111111111111"
	const record = "22222222-2222-4222-8222-222222222222"
	model, err := ParseDataModel(json.RawMessage(`{"formatVersion":1,"entities":[{"id":"11111111-1111-4111-8111-111111111111","key":"articles","name":"Articles","cardinality":"many","fields":[{"id":"33333333-3333-4333-8333-333333333333","key":"title","name":"Title","type":"text"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	data := WorkspaceData{
		Locale:     "en-US",
		Records:    []Record{{ID: record, TranslationID: record, Locale: "en-US", EntityID: entity, Values: map[string]any{}}},
		Selections: []Selection{{PlacementID: "article-placement", InputKey: "articles", Mode: "ids", RecordIDs: []string{record}}},
	}
	for name, placements := range map[string][]Placement{
		"removed placement": nil,
		"removed input":     {{ID: "article-placement"}},
		"lookup input": {{ID: "article-placement", Inputs: []PlacementInput{{
			InputKey: "articles", Kind: "record", EntityID: entity,
			Lookup: &PlacementInputLookup{Argument: "slug", FieldID: "33333333-3333-4333-8333-333333333333"},
		}}}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, publishing := range []bool{false, true} {
				if err := ValidateWorkspace(model, placements, data, &data, publishing); err != nil {
					t.Fatalf("unchanged inactive selection, publishing=%v: %v", publishing, err)
				}
				if err := ValidateWorkspace(model, placements, data, nil, publishing); err == nil {
					t.Fatalf("new inactive selection accepted, publishing=%v", publishing)
				}
			}
		})
	}
	restored := []Placement{{ID: "article-placement", Inputs: []PlacementInput{{InputKey: "articles", Kind: "collection", EntityID: entity}}}}
	if err := ValidateWorkspace(model, restored, data, &data, true); err != nil {
		t.Fatalf("restored stable placement: %v", err)
	}
}
