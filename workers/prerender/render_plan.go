package prerender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
	wire "github.com/Zubrium/cdn/pkg/contracts/prerender"
	"github.com/Zubrium/cdn/pkg/featurehost"
	"github.com/Zubrium/cdn/pkg/render"
)

type renderFile struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	MediaType string `json:"media_type"`
	path      string
	body      []byte
}

type renderPlacement struct {
	Entry    string         `json:"entry"`
	Context  map[string]any `json:"context"`
	ParentID string         `json:"parentId,omitempty"`
	Slot     string         `json:"slot,omitempty"`
	Mode     string         `json:"mode,omitempty"`
	Slots    []string       `json:"slots,omitempty"`
}

type renderInput struct {
	Host               string            `json:"host"`
	Files              []renderFile      `json:"files"`
	Styles             []string          `json:"styles"`
	Placements         []renderPlacement `json:"placements"`
	TimeoutMS          int64             `json:"timeout_ms"`
	MaxHTMLBytes       int64             `json:"max_html_bytes"`
	TreeVersion        int               `json:"tree_version,omitempty"`
	Bootstrap          any               `json:"bootstrap,omitempty"`
	BootstrapScript    string            `json:"bootstrap_script,omitempty"`
	BootstrapIntegrity string            `json:"bootstrap_integrity,omitempty"`
	ContentPolicy      string            `json:"content_policy,omitempty"`
	StyleIntegrity     map[string]string `json:"style_integrity,omitempty"`
}

type runtimeManifest struct {
	Composition *featuretree.Capabilities `json:"composition"`
	Runtime     struct {
		Entry        string   `json:"entry"`
		Styles       []string `json:"styles"`
		SharedStyles []string `json:"sharedStyles"`
		Origins      []string `json:"origins"`
	} `json:"runtime"`
}

func prepareRender(plan wire.Plan, inputs ResolvedPlanInputs, sandbox DockerSandboxConfig) (renderInput, render.PageView, error) {
	base := strings.TrimSuffix(plan.Input.RoutePath, "/") + "/"
	input := renderInput{TimeoutMS: sandbox.Timeout.Milliseconds(), MaxHTMLBytes: sandbox.MaxDocumentBytes}
	view := render.PageView{
		Shell:        plan.Page.DocumentShell,
		ShellAssets:  make(map[string]render.DocumentAsset),
		ArtifactBase: base, Locale: plan.Input.Locale, Title: plan.Page.Title, Description: plan.Page.Description,
		Robots: plan.Page.Robots, OGMetadata: plan.Page.OGMetadata, StatusCode: 200, Identity: plan.InputDigest,
	}
	paths := map[string]bool{}
	assetsByFileID := make(map[string]wire.InputAsset, len(plan.Assets))
	add := func(path, mediaType string, body []byte) (renderFile, error) {
		canonical, err := contracts.NormalizePath("/" + path)
		publicPath, publicPathErr := contracts.NormalizePath(base + path)
		baseType, _, mimeErr := mime.ParseMediaType(mediaType)
		if err != nil || canonical != "/"+path || publicPathErr != nil || publicPath != base+path ||
			paths[path] || len(body) == 0 ||
			mimeErr != nil || baseType == "text/html" || strings.Contains(path, "..") {
			return renderFile{}, ErrInvalidPlan
		}
		file := renderFile{Name: strconv.Itoa(len(input.Files)), URL: base + path, MediaType: mediaType, path: path, body: body}
		paths[path] = true
		input.Files = append(input.Files, file)
		return file, nil
	}
	addGenerated := func(prefix, ext, mediaType, src string) (renderFile, error) {
		body := []byte(src)
		return add(prefix+wire.HexDigest(body)+ext, mediaType, body)
	}
	for _, asset := range plan.Assets {
		if _, err := add(asset.Path, asset.ContentType, inputs.Files[asset.FileID]); err != nil {
			return renderInput{}, render.PageView{}, err
		}
		assetsByFileID[asset.FileID] = asset
	}
	var shellReferences []string
	if plan.Page.TreeVersion == 0 {
		var err error
		shellReferences, err = documentshell.AssetReferences(plan.Page.DocumentShell)
		if err != nil {
			return renderInput{}, render.PageView{}, ErrInvalidPlan
		}
	}
	for _, fileID := range shellReferences {
		asset, exists := assetsByFileID[fileID]
		body, bodyExists := inputs.Files[fileID]
		if !exists || !bodyExists || len(body) == 0 || wire.HexDigest(body) != asset.SHA256 {
			return renderInput{}, render.PageView{}, ErrInvalidPlan
		}
		sum := sha256.Sum256(body)
		view.ShellAssets[fileID] = render.DocumentAsset{
			Path: asset.Path, MediaType: asset.ContentType,
			Integrity: "sha256-" + base64.StdEncoding.EncodeToString(sum[:]),
		}
	}
	if image := view.OGMetadata["image"]; image != "" && paths[image] {
		metadata := make(map[string]string, len(view.OGMetadata))
		for key, value := range view.OGMetadata {
			metadata[key] = value
		}
		metadata["image"] = base + image
		view.OGMetadata = metadata
	}
	if plan.Page.DesignCSS != "" {
		css, err := addGenerated("theme.", ".css", "text/css", plan.Page.DesignCSS)
		if err != nil {
			return renderInput{}, render.PageView{}, err
		}
		view.RuntimeAssets = append(view.RuntimeAssets, css.asset(render.AssetStyle))
		input.Styles = append(input.Styles, css.URL)
	}

	host, err := addGenerated("assets/runtime.", ".mjs", "text/javascript", featurehost.Source())
	if err != nil {
		return renderInput{}, render.PageView{}, err
	}
	input.Host = host.URL
	entries := make(map[string]string, len(plan.Features))
	compositions := make(map[string]*featuretree.Capabilities, len(plan.Features))
	origins := make(map[string]bool)
	for _, feature := range plan.Features {
		var manifest runtimeManifest
		if err := json.Unmarshal(feature.Manifest, &manifest); err != nil {
			return renderInput{}, render.PageView{}, ErrInvalidPlan
		}
		compositions[feature.Key] = manifest.Composition
		for _, raw := range manifest.Runtime.Origins {
			origin, err := url.Parse(raw)
			if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || raw != "https://"+origin.Host ||
				strings.ContainsAny(raw, " \\;,'\"*\r\n\t") {
				return renderInput{}, render.PageView{}, ErrInvalidPlan
			}
			origins[raw] = true
		}
		prefix := "assets/features/" + feature.Digest + "/"
		files := make(map[string]renderFile, len(feature.Files))
		for _, ref := range feature.Files {
			if ref.Path == "manifest.json" {
				continue
			}
			file, err := add(prefix+ref.Path, ref.PublicationMediaType(), inputs.Files[ref.FileID])
			if err != nil {
				return renderInput{}, render.PageView{}, err
			}
			files[ref.Path] = file
		}
		entries[feature.Key] = files[manifest.Runtime.Entry].URL
		styles := append(manifest.Runtime.SharedStyles, manifest.Runtime.Styles...)
		seenStyles := map[string]bool{}
		for _, style := range styles {
			if !seenStyles[style] {
				view.RuntimeAssets = append(view.RuntimeAssets, files[style].asset(render.AssetStyle))
				input.Styles = append(input.Styles, files[style].URL)
				seenStyles[style] = true
			}
		}
	}
	allowed := make([]string, 0, len(origins))
	for origin := range origins {
		allowed = append(allowed, origin)
	}
	sort.Strings(allowed)
	view.ContentPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; media-src 'self'; form-action 'self'; base-uri 'none'; object-src 'none'; connect-src 'self'"
	if len(allowed) != 0 {
		view.ContentPolicy += " " + strings.Join(allowed, " ")
	}
	for _, placement := range plan.Page.Placements {
		context := map[string]any{
			"placementId": placement.ID, "featureKey": placement.FeatureKey, "version": placement.Version,
			"arguments": placement.Context.Arguments, "content": placement.Context.Content,
			"route": placement.Context.Route, "locale": placement.Context.Locale, "sdk": placement.Context.SDK,
			"systemAssets": map[string]string{},
		}
		if placement.Context.Media != nil {
			context["media"] = placement.Context.Media
		}
		if plan.Page.TreeVersion == 1 {
			modules := map[string]any{}
			seen := map[string]bool{}
			var collect func(string) bool
			collect = func(key string) bool {
				if seen[key] {
					return true
				}
				seen[key] = true
				caps := compositions[key]
				if caps == nil {
					return false
				}
				for _, dep := range caps.Dependencies {
					provider := compositions[dep.Key]
					if provider == nil || entries[dep.Key] == "" || provider.LibraryAPI != dep.APIVersion || len(provider.Exports) == 0 {
						return false
					}
					modules[dep.Key] = map[string]any{"entry": entries[dep.Key], "exports": provider.Exports}
					if !collect(dep.Key) {
						return false
					}
				}
				return true
			}
			if !collect(placement.FeatureKey) {
				return renderInput{}, render.PageView{}, ErrInvalidPlan
			}
			context["libraryModules"] = modules
		}
		if logo := placement.Context.SystemAssets.LogoURL; logo != "" {
			relative, ok := routeScopedAssetPath(plan.Input.RoutePath, logo)
			if !ok || !paths[relative] {
				return renderInput{}, render.PageView{}, ErrInvalidPlan
			}
			context["systemAssets"] = map[string]string{"logoUrl": logo}
		}
		if collection := placement.Context.CollectionEndpoint; collection != "" {
			context["collectionEndpoint"] = collection
		}
		if detail := placement.Context.DetailLink; detail != nil {
			context["detailLink"] = map[string]string{"routeId": detail.RouteID, "field": detail.Field, "pathTemplate": detail.PathTemplate}
		}
		if placement.Context.Document != nil {
			context["document"] = placement.Context.Document
		}
		input.Placements = append(input.Placements, renderPlacement{Entry: entries[placement.FeatureKey], Context: context,
			ParentID: placement.ParentID, Slot: placement.Slot, Mode: string(placement.Mode), Slots: placement.Slots})
		view.Placements = append(view.Placements, render.PlacementView{ID: placement.ID, Slot: placement.Slot,
			Region:    render.PlacementRegion(placement.Region),
			Lifecycle: render.LifecycleAttrs{Operation: render.LifecycleHydrate, FeatureKey: placement.FeatureKey}})
	}
	// The initial client call receives the same pinned context as render.
	view.Bootstrap = map[string]any{"placements": input.Placements, "timeout": input.TimeoutMS}
	hydrateSource := fmt.Sprintf("import { createFeatureHost } from %q;\n", "./"+strings.TrimPrefix(host.path, "assets/")) + hydrationModule
	if plan.Page.TreeVersion == 1 {
		hydrateSource = fmt.Sprintf("import { createFeatureHost, composeFeatureTree } from %q;\n", "./"+strings.TrimPrefix(host.path, "assets/")) + treeHydrationModule
	}
	bootstrap, err := addGenerated("assets/hydrate.", ".mjs", "text/javascript", hydrateSource)
	if err != nil {
		return renderInput{}, render.PageView{}, err
	}
	view.RuntimeAssets = append(view.RuntimeAssets, bootstrap.asset(render.AssetScript))
	if plan.Page.TreeVersion == 1 {
		input.TreeVersion = 1
		input.Bootstrap = view.Bootstrap
		input.BootstrapScript = bootstrap.URL
		input.BootstrapIntegrity = bootstrap.asset(render.AssetScript).Integrity
		input.ContentPolicy = view.ContentPolicy
		input.StyleIntegrity = make(map[string]string)
		for _, file := range input.Files {
			if file.MediaType == "text/css" {
				input.StyleIntegrity[file.URL] = file.asset(render.AssetStyle).Integrity
			}
		}
	}
	return input, view, nil
}

func routeScopedAssetPath(routePath, publicURL string) (string, bool) {
	base := strings.TrimSuffix(routePath, "/") + "/"
	canonical, err := contracts.NormalizePath(publicURL)
	if err != nil || canonical != publicURL || !strings.HasPrefix(publicURL, base) {
		return "", false
	}
	relative := strings.TrimPrefix(publicURL, base)
	if relative == "" {
		return "", false
	}
	return relative, true
}

func (f renderFile) asset(kind render.AssetKind) render.Asset {
	sum := sha256.Sum256(f.body)
	return render.Asset{Kind: kind, Path: f.path, Integrity: "sha256-" + base64.StdEncoding.EncodeToString(sum[:])}
}

const hydrationModule = `
const bootstrap = JSON.parse(document.getElementById('website-bootstrap').textContent);
const host = createFeatureHost(entry => import(entry), { timeout: bootstrap.timeout });
for (const placement of bootstrap.placements) {
  const id = placement.context.placementId;
  const root = document.getElementById('placement-' + id);
  if (root) void host.hydrate(id, placement.entry, root, placement.context);
}
`

const treeHydrationModule = `
const bootstrap = JSON.parse(document.getElementById('website-bootstrap').textContent);
const host = createFeatureHost(entry => import(entry), { timeout: bootstrap.timeout });
await composeFeatureTree(document, host, bootstrap.placements, 'browser');
`

func (w *DockerWorker) persistArtifact(ctx context.Context, request Request, locale string, proof SandboxState, files []renderFile) (Result, error) {
	var total int64
	if len(files)+1 > w.limits.MaxArtifacts || len(files) > wire.MaxManifestFiles {
		return Result{}, invalidResultAt("output_artifact_count")
	}
	for _, f := range files {
		size := int64(len(f.body))
		if size < 1 || size > w.limits.MaxArtifactBytes || size > w.limits.MaxTotalBytes-total {
			return Result{}, invalidResultAt("output_artifact_size")
		}
		total += size
	}
	result := Result{Format: wire.BuildResultFormat, InputDigest: request.InputDigest}
	manifest := wire.Manifest{Format: wire.ArtifactFormat, Locale: locale, InputDigest: request.InputDigest, Render: wire.RenderProof{
		Backend: proof.Backend, Image: proof.Image, SeccompMode: proof.SeccompMode, CapEff: proof.CapEff, NoNewPrivs: proof.NoNewPrivs,
		CPUQuota: proof.CPUQuota, MemoryLimitBytes: proof.MemoryLimitBytes, PIDsLimit: proof.PIDsLimit,
		ReadOnlyRootFS: proof.ReadOnlyRootFS, NetworkDenied: proof.NetworkDenied, BrowserVersion: proof.BrowserVersion,
		Locale: locale, DOMMarker: "static-lifecycle",
	}}
	write := func(f renderFile) (Artifact, error) {
		if err := ctx.Err(); err != nil {
			return Artifact{}, err
		}
		checksum := wire.HexDigest(f.body)
		size := int64(len(f.body))
		key := request.IdempotencyKey + "/" + f.path + "/" + checksum
		id, err := w.files.WriteArtifact(ctx, key, f.path, f.MediaType, size, checksum, bytes.NewReader(f.body))
		return Artifact{FileID: id, ContentType: f.MediaType, Checksum: checksum, Size: size}, err
	}
	for _, f := range files {
		entry, err := write(f)
		if err != nil {
			return Result{}, err
		}
		result.Artifacts = append(result.Artifacts, entry)
		manifest.Artifacts = append(manifest.Artifacts, wire.Artifact{Path: f.path, FileID: entry.FileID, MediaType: entry.ContentType,
			SHA256: entry.Checksum, Size: entry.Size})
	}
	data, err := json.Marshal(manifest)
	if err != nil || int64(len(data)) > w.limits.MaxArtifactBytes || int64(len(data)) > w.limits.MaxTotalBytes-total {
		return Result{}, invalidResultAt("manifest_size")
	}
	if _, err := wire.VerifyManifest(data, request.InputDigest); err != nil {
		return Result{}, invalidResultAt("manifest_verification")
	}
	result.Manifest, err = write(renderFile{path: "manifest.json", MediaType: wire.ArtifactMediaType, body: data})
	if err != nil {
		return Result{}, err
	}
	if err := ValidateResult(w.limits, request.InputDigest, result); err != nil {
		return Result{}, err
	}
	return result, nil
}
