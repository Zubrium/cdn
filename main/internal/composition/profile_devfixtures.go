//go:build devfixtures && !full && !router

package composition

import presentation "github.com/Zubrium/core/v3/presentation/lib"

func RegisterProfile(registry *ProfileRegistry) error {
	return RegisterGeneratedEngines(registry)
}

func BuildPlan() presentation.BuildPlan { return GeneratedBuildPlan() }

func ProfileName() string { return "development-fixtures" }

func DevelopmentFixturesEnabled() bool { return GeneratedDevelopmentFixtures() }
