package media

import "testing"

func TestValidPreparationTargetAcceptsSavedAndCatalogScopes(t *testing.T) {
	tests := []struct {
		name, snapshotID, placementID, featureKey, featureVersion string
		valid bool
	}{
		{name: "saved placement", snapshotID: "01938f7a-68af-7c10-a51d-78b6ca125301", placementID: "hero", valid: true},
		{name: "catalog feature", featureKey: "hero", featureVersion: "1.2.3", valid: true},
		{name: "missing catalog version", featureKey: "hero", valid: false},
		{name: "mixed scope", snapshotID: "01938f7a-68af-7c10-a51d-78b6ca125301", placementID: "hero", featureKey: "hero", featureVersion: "1.2.3", valid: false},
		{name: "empty target", valid: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ValidPreparationTarget(test.snapshotID, test.placementID, test.featureKey, test.featureVersion); got != test.valid {
				t.Fatalf("ValidPreparationTarget() = %v, want %v", got, test.valid)
			}
		})
	}
}
