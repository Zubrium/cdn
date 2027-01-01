package prerender

import (
	"encoding/json"
	"testing"
	"time"

	wire "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

func TestTreePrepareRenderDoesNotRequireDocumentShell(t *testing.T) {
	manifest := json.RawMessage(`{"composition":{"ui":true,"document":true,"modes":["prerender"],"slots":[],"exports":[]},"runtime":{"entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[]}}`)
	plan := wire.Plan{
		Input: wire.TrustedInput{RoutePath: "/example", Locale: "en"},
		Page: wire.PagePlan{TreeVersion: 1, Placements: []wire.PlacementPlan{{
			ID: "document", FeatureKey: "document", Mode: "prerender",
			Context: wire.FeatureContextPlan{Locale: "en", Route: wire.RouteContext{Path: "/example"}},
		}}},
		Features: []wire.FeaturePackage{{Key: "document", Digest: "abc", Manifest: manifest,
			Files: []wire.FeatureFile{{Path: "entry.mjs", FileID: "entry", MediaType: "text/javascript"}}}},
	}
	input, _, err := prepareRender(plan, ResolvedPlanInputs{Files: map[string][]byte{"entry": []byte("export {}")}},
		DockerSandboxConfig{Timeout: time.Second, MaxDocumentBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	if input.TreeVersion != 1 || input.BootstrapScript == "" || len(input.Placements) != 1 {
		t.Fatal("missing tree bootstrap")
	}
}
