package runtime

import (
	"fmt"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

func validateComposition(c *featuretree.Capabilities) error {
	if err := featuretree.ValidateCapabilities(c); err != nil {
		return fmt.Errorf("%w: %v", ErrManifest, err)
	}
	for _, dependency := range c.Dependencies {
		if _, err := parseSemverRange(dependency.Range); err != nil {
			return fmt.Errorf("%w: dependency range: %v", ErrManifest, err)
		}
	}
	return nil
}
