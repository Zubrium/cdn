//go:build devfixtures && !full && !router

package composition

import "github.com/Zubrium/core/v3/presentation"

func RegisterProfile(registry *ProfileRegistry) error {
	return RegisterGeneratedEngines(registry)
}

func BuildPlan() presentation.BuildPlan { return GeneratedBuildPlan() }

func ProfileName() string { return "development-fixtures" }

func DevelopmentFixturesEnabled() bool { return GeneratedDevelopmentFixtures() }
