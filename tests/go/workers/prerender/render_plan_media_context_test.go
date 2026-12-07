package prerender

import (
	"crypto/sha256"
	"encoding/base64"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/Zubrium/cdn/pkg/render"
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

func TestPrepareRenderUsesExactDocumentShellTreeAndVerifiedAsset(t *testing.T) {
	feature := []byte("export function render() {}\nexport function hydrate() {}\nexport function update() {}\nexport function dispose() {}\n")
	logo := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	css := []byte(".site-header{color:#123456}")
	plan := planWithInputFiles(t, feature, logo)
	logoID := plan.Assets[0].FileID
	shellCSSID := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	shell := documentshell.Standard()
	shell.Head = []documentshell.HeadNode{{Kind: documentshell.HeadStylesheet, FileID: shellCSSID}, {Kind: documentshell.HeadSEO}}
	shellDigest, err := documentshell.Digest(shell)
	if err != nil {
		t.Fatal(err)
	}
	plan.Input.DocumentShellRevision = 3
	plan.Input.DocumentShellDigest = shellDigest
	plan.Page.DocumentShell = shell
	cssDigest := prerendercontract.HexDigest(css)
	plan.Assets = append(plan.Assets, prerendercontract.InputAsset{
		Path: "assets/document-shell/" + cssDigest + ".css", FileID: shellCSSID,
		MediaType: "text/css", ContentType: "text/css", SHA256: cssDigest, Size: int64(len(css)),
	})
	sort.Slice(plan.Assets, func(i, j int) bool { return plan.Assets[i].Path < plan.Assets[j].Path })
	plan.InputDigest, err = prerendercontract.InputDigest(plan.Input)
	if err != nil {
		t.Fatal(err)
	}
	if err := prerendercontract.ValidatePlan(plan); err != nil {
		t.Fatalf("valid plan with pinned shell asset rejected: %v", err)
	}
	inputs := ResolvedPlanInputs{Files: map[string][]byte{
		plan.Features[0].Files[0].FileID: feature,
		logoID:                           logo,
		shellCSSID:                       css,
	}}
	_, view, err := prepareRender(plan, inputs, DockerSandboxConfig{Timeout: 30 * time.Second, MaxDocumentBytes: 1 << 20})
	if err != nil {
		t.Fatalf("prepare render with pinned shell: %v", err)
	}
	sum := sha256.Sum256(css)
	wantIntegrity := "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
	if asset := view.ShellAssets[shellCSSID]; asset.Path != "assets/document-shell/"+cssDigest+".css" || asset.Integrity != wantIntegrity {
		t.Fatalf("shell asset mapping = %+v, want pinned path and SRI %q", asset, wantIntegrity)
	}
	ready, err := render.NewReadyHTML([]byte(`<header class="site-header">Catalog</header>`))
	if err != nil {
		t.Fatal(err)
	}
	view.Placements[0].HTML = ready
	document, err := render.RenderPage(view)
	if err != nil {
		t.Fatalf("render pinned shell: %v", err)
	}
	if !strings.Contains(string(document), `href="`+plan.Input.RoutePath+`/assets/document-shell/`+cssDigest+`.css"`) ||
		!strings.Contains(string(document), `integrity="`+wantIntegrity+`"`) ||
		!strings.Contains(string(document), `<header class="site-header">Catalog</header>`) {
		t.Fatalf("rendered document did not use the pinned shell asset and tree: %s", document)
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
