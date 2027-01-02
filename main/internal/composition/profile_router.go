//go:build router && !full && !devfixtures

package composition

import presentation "github.com/Zubrium/core/v3/presentation/lib"

func RegisterProfile(registry *ProfileRegistry) error {
	return RegisterGeneratedEngines(registry)
}

func BuildPlan() presentation.BuildPlan { return GeneratedBuildPlan() }

func ProfileName() string { return "router" }

func DevelopmentFixturesEnabled() bool { return GeneratedDevelopmentFixtures() }
