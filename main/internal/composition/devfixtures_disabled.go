//go:build !devfixtures

package composition

import (
	"errors"

	appconfig "github.com/Zubrium/cdn/main/internal/config"
	platform "github.com/Zubrium/core/v2/presentation"
)

func createDevelopmentFixtures(*platform.Runtime, appconfig.Resolved) (*developmentFixtureAPIs, error) {
	return nil, errors.New("development fixtures require the devfixtures build tag")
}
