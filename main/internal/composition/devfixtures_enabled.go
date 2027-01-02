//go:build devfixtures

package composition

import (
	"errors"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/main/internal/devfixtures"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func createDevelopmentFixtures(runtime *platform.Runtime, config appconfig.Resolved) (*developmentFixtureAPIs, error) {
	if runtime == nil || !DevelopmentFixturesEnabled() {
		return nil, errors.New("development fixtures are unavailable in this build profile")
	}
	fixtures, err := devfixtures.New(runtime, devfixtures.Config{ConfiguredGroups: config.Core.AccessGroups})
	if err != nil {
		return nil, err
	}
	return &developmentFixtureAPIs{website: fixtures.Website, content: fixtures.Content, forms: fixtures.Forms}, nil
}
