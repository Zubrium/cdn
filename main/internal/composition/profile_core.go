//go:build !full && !devfixtures && !router

package composition

import presentation "github.com/Zubrium/core/v3/presentation/lib"

func RegisterProfile(registry *ProfileRegistry) error {
	return RegisterGeneratedEngines(registry)
}

func BuildPlan() presentation.BuildPlan { return GeneratedBuildPlan() }

func ProfileName() string { return "core" }

func DevelopmentFixturesEnabled() bool { return GeneratedDevelopmentFixtures() }
