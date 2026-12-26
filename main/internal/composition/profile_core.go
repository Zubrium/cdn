//go:build !full && !devfixtures && !router

package composition

import "github.com/Zubrium/core/v2/presentation"

func RegisterProfile(registry *ProfileRegistry) error {
	return RegisterGeneratedEngines(registry)
}

func BuildPlan() presentation.BuildPlan { return GeneratedBuildPlan() }

func ProfileName() string { return "core" }

func DevelopmentFixturesEnabled() bool { return GeneratedDevelopmentFixtures() }
