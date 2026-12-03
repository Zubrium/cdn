package runtime_test

import (
	"encoding/json"
	"testing"

	"github.com/Zubrium/cdn/engines/website/features/runtime"
)

func TestMarshalContextMatchesStaticLifecycleABIWithoutDesignTokens(t *testing.T) {
	featureContext, err := runtime.BuildContext(runtime.TrustedProjection{
		PlacementID: "placement-1",
		FeatureKey:  "hero",
		Version:     "1.2.3",
	}, "signal-1")
	if err != nil {
		t.Fatal(err)
	}

	data, err := runtime.MarshalContext(featureContext)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if _, exists := fields["tokens"]; exists {
		t.Fatalf("design tokens must be compiled into artifact CSS, not serialized in FeatureContext: %s", data)
	}
}
