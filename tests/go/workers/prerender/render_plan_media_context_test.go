package prerender

import (
	"testing"
	"time"
)

func TestPrepareRenderOmitsAbsentMediaContext(t *testing.T) {
	feature := []byte("export function render() {}\nexport function hydrate() {}\nexport function update() {}\nexport function dispose() {}\n")
	logo := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, feature, logo)
	plan.Page.Placements[0].Context.Media = nil
	inputs := ResolvedPlanInputs{Files: map[string][]byte{
		plan.Features[0].Files[0].FileID: feature,
		plan.Assets[0].FileID:            logo,
	}}

	prepared, _, err := prepareRender(plan, inputs, DockerSandboxConfig{
		Timeout: 30 * time.Second, MaxDocumentBytes: 1 << 20,
	})
	if err != nil {
		t.Fatalf("prepare render: %v", err)
	}
	if _, exists := prepared.Placements[0].Context["media"]; exists {
		t.Fatalf("absent optional media context was serialized as %#v", prepared.Placements[0].Context["media"])
	}
}

func TestPrepareRenderPreservesDeclaredMediaContext(t *testing.T) {
	feature := []byte("export function render() {}\nexport function hydrate() {}\nexport function update() {}\nexport function dispose() {}\n")
	logo := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, feature, logo)
	plan.Page.Placements[0].Context.Media = map[string]map[string]string{
		"/assets/photo.jpg": {"primary": "/assets/photo.jpg", "thumbnail": "/assets/photo-small.jpg"},
	}
	inputs := ResolvedPlanInputs{Files: map[string][]byte{
		plan.Features[0].Files[0].FileID: feature,
		plan.Assets[0].FileID:            logo,
	}}

	prepared, _, err := prepareRender(plan, inputs, DockerSandboxConfig{
		Timeout: 30 * time.Second, MaxDocumentBytes: 1 << 20,
	})
	if err != nil {
		t.Fatalf("prepare render: %v", err)
	}
	media, exists := prepared.Placements[0].Context["media"]
	if !exists {
		t.Fatal("declared media context was omitted")
	}
	if _, ok := media.(map[string]map[string]string); !ok {
		t.Fatalf("declared media context has type %T, want map[string]map[string]string", media)
	}
}

func TestPrepareRenderAcceptsRouteScopedSystemLogo(t *testing.T) {
	feature := []byte("export function render() {}\nexport function hydrate() {}\nexport function update() {}\nexport function dispose() {}\n")
	logo := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	plan := planWithInputFiles(t, feature, logo)
	logoURL := plan.Input.RoutePath + "/assets/logo.png"
	plan.Page.Placements[0].Context.SystemAssets.LogoURL = logoURL
	inputs := ResolvedPlanInputs{Files: map[string][]byte{
		plan.Features[0].Files[0].FileID: feature,
		plan.Assets[0].FileID:            logo,
	}}

	prepared, _, err := prepareRender(plan, inputs, DockerSandboxConfig{Timeout: 30 * time.Second, MaxDocumentBytes: 1 << 20})
	if err != nil {
		t.Fatalf("prepare route-scoped system logo: %v", err)
	}
	assets, ok := prepared.Placements[0].Context["systemAssets"].(map[string]string)
	if !ok || assets["logoUrl"] != logoURL {
		t.Fatalf("route-scoped system logo = %#v; want %q", prepared.Placements[0].Context["systemAssets"], logoURL)
	}
}
