package composition

import (
	"testing"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestCoreOperationNames(t *testing.T) {
	cases := map[platform.TelemetryOperation]string{
		platform.TelemetryResourceCritical:          "resource_critical",
		platform.TelemetryResourceInteractive:       "resource_interactive",
		platform.TelemetryResourceBackground:        "resource_background",
		platform.TelemetryResourcePinnedCritical:    "resource_pinned_critical",
		platform.TelemetryResourcePinnedInteractive: "resource_pinned_interactive",
		platform.TelemetryResourcePinnedBackground:  "resource_pinned_background",
		platform.TelemetryCoordinatorStart:          "coordinator_start",
		0:                                           "unknown",
	}
	for operation, want := range cases {
		if got := coreOperationName(operation); got != want {
			t.Errorf("operation %d: got %q, want %q", operation, got, want)
		}
	}
}
