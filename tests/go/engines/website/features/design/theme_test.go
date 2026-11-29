package design

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
)

const groupID = "aabfab16-fbd0-4fee-a7ef-b1dd5c7584df"
const baseID = "defd5866-02d4-4f75-b566-5a40e0835586"
const wideID = "eeaeaba1-77b9-4fc8-ade2-972f81a56df3"
const narrowID = "973559ee-2cb8-4d82-b7ab-d0a755df11a0"

func length(number float64) designtokens.Value {
	return designtokens.Value{Number: &number, Unit: "px"}
}

func TestThemeCSSReferencesAndBreakpointOrder(t *testing.T) {
	theme := designtokens.EmptyTheme()
	theme.Groups = append(theme.Groups, designtokens.Group{ID: groupID, Name: "Spacing"})
	theme.BaseTokens = append(theme.BaseTokens, designtokens.BaseToken{ID: baseID, GroupID: groupID, Name: "Gap", Kind: "length", Value: length(8)})
	theme.FeatureValues["hero/gap"] = designtokens.Value{BaseTokenID: baseID}
	theme.Breakpoints = []designtokens.Breakpoint{
		{ID: wideID, Name: "Wide", MinWidthPx: 1200, BaseValues: map[string]designtokens.Value{baseID: length(24)}, FeatureValues: map[string]designtokens.Value{}},
		{ID: narrowID, Name: "Narrow", MinWidthPx: 600, BaseValues: map[string]designtokens.Value{baseID: length(16)}, FeatureValues: map[string]designtokens.Value{}},
	}
	features := []designtokens.FeatureToken{{FeatureKey: "hero", Definition: designtokens.Definition{Key: "gap", Kind: "length", Default: length(4)}}}
	css, err := CSS(theme, features)
	if err != nil {
		t.Fatal(err)
	}
	for _, declaration := range []string{"--base-" + baseID + ":8px", "--feature-hero-gap:var(--base-" + baseID + ")", "--base-" + baseID + ":16px", "--base-" + baseID + ":24px"} {
		if !strings.Contains(css, declaration) {
			t.Errorf("missing %q in %q", declaration, css)
		}
	}
	if narrow, wide := strings.Index(css, "min-width:600px"), strings.Index(css, "min-width:1200px"); narrow < 0 || wide <= narrow {
		t.Errorf("wrong breakpoint order in %q", css)
	}
	features[0].Definition.Kind = "number"
	features[0].Definition.Default.Unit = ""
	if _, err := CSS(theme, features); err == nil {
		t.Fatal("incompatible base reference accepted")
	}
}

func TestThemeRejectsLegacyAndNameCollisions(t *testing.T) {
	const empty = `{"formatVersion":2,"groups":[],"baseTokens":[],"featureValues":{},"breakpoints":[],"fonts":[]}`
	var theme designtokens.Theme
	if err := json.Unmarshal([]byte(empty), &theme); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(strings.TrimSuffix(empty, "}")+`,"legacyFeatureValues":{}}`), &theme); err == nil {
		t.Fatal("legacy values accepted")
	}
	theme.Groups = []designtokens.Group{{ID: groupID, Name: "Spacing"}, {ID: baseID, Name: " spacing "}}
	if _, err := CSS(theme, nil); err == nil {
		t.Fatal("duplicate group names accepted")
	}
	if _, err := CSS(designtokens.EmptyTheme(), []designtokens.FeatureToken{
		{FeatureKey: "a-b", Definition: designtokens.Definition{Key: "c", Kind: "length", Default: length(2)}},
		{FeatureKey: "a", Definition: designtokens.Definition{Key: "b-c", Kind: "length", Default: length(3)}},
	}); err == nil {
		t.Fatal("feature CSS name collision accepted")
	}
}

func TestReconcileRetainsOnlyCompatibleOverrides(t *testing.T) {
	parent := designtokens.EmptyTheme()
	parent.FeatureValues = map[string]designtokens.Value{"hero/retained": length(3), "hero/changed": length(4), "hero/removed": length(5)}
	parent.Breakpoints = []designtokens.Breakpoint{{ID: wideID, Name: "Wide", MinWidthPx: 1200, BaseValues: map[string]designtokens.Value{}, FeatureValues: parent.FeatureValues}}
	before := []designtokens.FeatureToken{
		{FeatureKey: "hero", Definition: designtokens.Definition{Key: "retained", Kind: "length", Default: length(1)}},
		{FeatureKey: "hero", Definition: designtokens.Definition{Key: "changed", Kind: "length", Default: length(1)}},
		{FeatureKey: "hero", Definition: designtokens.Definition{Key: "removed", Kind: "length", Default: length(1)}},
	}
	after := append([]designtokens.FeatureToken{}, before[:2]...)
	after[1].Definition.Kind = "font"
	after[1].Definition.Default = designtokens.Value{Font: "serif"}
	child := Reconcile(parent, before, after)
	for _, overrides := range []map[string]designtokens.Value{child.FeatureValues, child.Breakpoints[0].FeatureValues} {
		if got := overrides["hero/retained"].Number; len(overrides) != 1 || got == nil || *got != 3 {
			t.Errorf("unexpected child overrides %+v", overrides)
		}
	}
	if len(parent.FeatureValues) != 3 || len(parent.Breakpoints[0].FeatureValues) != 3 {
		t.Fatal("reconciliation modified parent")
	}
	css, err := CSS(child, after)
	if err != nil || !strings.Contains(css, "--feature-hero-changed:serif") {
		t.Fatalf("child missing new manifest default: %s, %v", css, err)
	}
}
