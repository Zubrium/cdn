package runtime

import (
	"fmt"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

func validateComposition(c *featuretree.Capabilities) error {
	if err := featuretree.ValidateCapabilities(c); err != nil {
		return fmt.Errorf("%w: %v", ErrManifest, err)
	}
	return nil
}
