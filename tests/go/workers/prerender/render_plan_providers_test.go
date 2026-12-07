package prerender

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	wire "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

func TestPrepareRenderIncludesPinnedProvidersForSSRAndHydration(t *testing.T) {
	consumerBytes := []byte("export function render() {}\nexport function hydrate() {}\nexport function update() {}\nexport function dispose() {}\n")
	providerBytes := []byte("export function createProvider() { return { mountButton() {}, hydrateButton() {} }; }\n")
	logo := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, consumerBytes, logo)
	consumer := &plan.Features[0]
	consumer.Key = "catalog-card"
	consumer.Manifest = json.RawMessage(`{"formatVersion":3,"kind":"placement","key":"catalog-card","name":"Catalog card","version":"1.0.0","engineApi":"website-runtime-api/v2","dependencies":[{"featureKey":"api-client","range":"^1.0.0","apiVersion":"1.0.0","exports":["getJSON"]}],"slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"entry.mjs","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`)
	providerSum := sha256.Sum256(providerBytes)
	provider := wire.FeaturePackage{
		Key: "api-client", Version: "1.2.0", Digest: strings.Repeat("9", 64),
		Manifest: json.RawMessage(`{"formatVersion":3,"kind":"provider","key":"api-client","name":"Public API client","version":"1.2.0","engineApi":"website-runtime-api/v2","apiVersion":"1.0.0","exports":["getJSON"],"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"provider.mjs","styles":[],"sharedStyles":[],"origins":["https://api.example.test"],"sdk":[]}}`),
		Files:    []wire.FeatureFile{{Path: "provider.mjs", FileID: "55555555-5555-4555-8555-555555555555", MediaType: "text/javascript", SHA256: hex.EncodeToString(providerSum[:]), Size: int64(len(providerBytes))}},
	}
	plan.Features = append(plan.Features, provider)
	inputs := ResolvedPlanInputs{Files: map[string][]byte{
		plan.Features[0].Files[0].FileID: consumerBytes,
		plan.Features[1].Files[0].FileID: providerBytes,
		plan.Assets[0].FileID:            logo,
	}}

	prepared, view, err := prepareRender(plan, inputs, DockerSandboxConfig{Timeout: 30 * time.Second, MaxDocumentBytes: 1 << 20})
	if err != nil {
		t.Fatalf("prepareRender(): %v", err)
	}
	if prepared.Placements[0].FeatureKey != "catalog-card" {
		t.Fatalf("placement feature key = %q", prepared.Placements[0].FeatureKey)
	}
	consumerPackage, ok := prepared.Packages["catalog-card"]
	if !ok || consumerPackage.Kind != "placement" || len(consumerPackage.Dependencies) != 1 || consumerPackage.Dependencies[0].FeatureKey != "api-client" {
		t.Fatalf("consumer runtime package = %+v", consumerPackage)
	}
	providerPackage, ok := prepared.Packages["api-client"]
	if !ok || providerPackage.Kind != "provider" || providerPackage.APIVersion != "1.0.0" || providerPackage.Entry != strings.TrimSuffix(plan.Input.RoutePath, "/")+"/assets/features/"+plan.Features[1].Digest+"/provider.mjs" ||
		len(providerPackage.Exports) != 1 || providerPackage.Exports[0] != "getJSON" || len(providerPackage.Origins) != 1 || providerPackage.Origins[0] != "https://api.example.test" {
		t.Fatalf("provider runtime package = %+v", providerPackage)
	}
	bootstrap, ok := view.Bootstrap.(map[string]any)
	if !ok {
		t.Fatalf("hydration bootstrap has type %T", view.Bootstrap)
	}
	bootstrapPackages, ok := bootstrap["packages"].(map[string]runtimePackage)
	if !ok || len(bootstrapPackages) != 2 || bootstrapPackages["api-client"].Entry != providerPackage.Entry {
		t.Fatalf("hydration bootstrap package registry = %#v", bootstrap["packages"])
	}
	if !strings.Contains(view.ContentPolicy, "https://api.example.test") {
		t.Fatalf("public API origin missing from browser CSP: %s", view.ContentPolicy)
	}
}
