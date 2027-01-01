package application

import "testing"

func TestTreeScenarios(t *testing.T) {
	t.Run("TREE-001", TestFeaturePageCreateAndPinnedInheritance)
	t.Run("TREE-002", TestFeaturePageThreeLevelInheritanceRejectsCycleAndMissingParent)
	t.Run("TREE-003", TestFeaturePagePinsDeclaredLibrary)
	t.Run("TREE-004", TestShopUpgradeReviewApplyAndReplay)
}
