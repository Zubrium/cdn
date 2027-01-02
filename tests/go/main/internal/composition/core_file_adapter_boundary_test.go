package composition

import (
	"errors"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestCoreFileAdapterMapsForbiddenToNeutralContractError(t *testing.T) {
	err := mapCoreFileError(platform.ErrForbidden)
	if !errors.Is(err, contracts.ErrFileForbidden) {
		t.Fatalf("mapped error = %v, want contracts.ErrFileForbidden", err)
	}
}
