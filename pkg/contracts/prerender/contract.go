// Package prerender defines the versioned, trusted wire contract shared by the
// Website build workflow and the prerender worker. No field in this package is
// populated from an HTTP request.
package prerender

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
	strictjson "github.com/Zubrium/cdn/pkg/json"
	"io"
	"mime"
	"net"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	BuildContractVersion  = 3
	BuildPayloadVersion   = 4
	WorkerContractVersion = 4
	WorkerOperationID     = "render-page"

	// TrustedInputVersion pins the semantic meaning of every digest input.
	TrustedInputVersion = "trusted-build-input/v3"
	// PlanVersion is the exact render-plan wire format accepted by this build.
	PlanVersion = "render-plan/v6"
	// ResultFormat and ArtifactFormat pin the packaging contract.
	ResultFormat      = "prerender-result/v1"
	ArtifactFormat    = "prerender-artifact/v1"
	BuildResultFormat = "website.build-result/v4"
	// ArtifactMediaType is the only manifest media type accepted by Core.
	ArtifactMediaType = "application/vnd.zubrium.website.prerender+json"
	// HTMLMediaType is the rendered document media type.
	HTMLMediaType = "text/html; charset=utf-8"
	// RuntimeABI is the only feature runtime ABI that may enter a render plan.
	RuntimeABI = "static-lifecycle"
	// RuntimeAPIVersion pins the browser-side runtime API surface.
	RuntimeAPIVersion = "website-runtime-api/v2"
	MaxManifestFiles  = 4097
)

var (
	ErrInvalidInput    = errors.New("invalid trusted prerender input")
	ErrInvalidPlan     = errors.New("invalid prerender plan")
	ErrInvalidManifest = errors.New("invalid prerender artifact manifest")
)

// TrustedInput is the complete immutable input set for one locale-bound
// prerender. It is assembled only from startup configuration and trusted Core
// capabilities; it is never decoded from a visitor or admin request.
type TrustedInput struct {
	Version                    string `json:"version"`
	SnapshotID                 string `json:"snapshot_id"`
	SnapshotRevision           int64  `json:"snapshot_revision"`
	SnapshotDigest             string `json:"snapshot_digest"`
	SystemModelRevision        int64  `json:"system_model_revision"`
	SystemModelDigest          string `json:"system_model_digest"`
	Locale                     string `json:"locale"`
	LocaleCatalogRevision      int64  `json:"locale_catalog_revision"`
	ContentPublicationRevision int64  `json:"content_publication_revision"`
	DocumentShellRevision      int64  `json:"document_shell_revision"`
	DocumentShellDigest        string `json:"document_shell_digest"`
	LocaleSelectionDigest      string `json:"locale_selection_digest"`
	ContentDataDigest          string `json:"content_data_digest"`
	FeaturePackageDigest       string `json:"feature_package_digest"`
	DependencyLockDigest       string `json:"dependency_lock_digest"`
	RuntimeABI                 string `json:"runtime_abi"`
	RuntimeAPIVersion          string `json:"runtime_api_version"`
	RouteID                    string `json:"route_id"`
	RoutePath                  string `json:"route_path"`
	RouteRevision              int64  `json:"route_revision"`
}

// PagePlan is the route-specific document input. Placement roots are rendered
// by the pinned static-lifecycle feature runtime inside the prerender sandbox.
type PagePlan struct {
	Title         string                      `json:"title"`
	Description   string                      `json:"description,omitempty"`
	Robots        string                      `json:"robots,omitempty"`
	OGMetadata    map[string]string           `json:"og_metadata,omitempty"`
	DesignCSS     string                      `json:"design_css,omitempty"`
	DocumentShell documentshell.DocumentShell `json:"document_shell"`
	Placements    []PlacementPlan             `json:"placements"`
}

// PlacementPlan is one ordered, independent feature lifecycle root. Context
// contains only public values pinned to this route, snapshot, locale, and
// Content publication.
type PlacementPlan struct {
	ID         string             `json:"id"`
	Slot       string             `json:"slot"`
	Region     string             `json:"region"`
	FeatureKey string             `json:"feature_key"`
	Version    string             `json:"version"`
	Context    FeatureContextPlan `json:"context"`
}

type FeatureContextPlan struct {
	Arguments          map[string]any               `json:"arguments"`
	Content            map[string]any               `json:"content"`
	Route              RouteContext                 `json:"route"`
	SystemAssets       SystemAssetsPlan             `json:"system_assets"`
	CollectionEndpoint string                       `json:"collection_endpoint,omitempty"`
	DetailLink         *DetailLinkPlan              `json:"detail_link,omitempty"`
	SDK                []string                     `json:"sdk"`
	Media              map[string]map[string]string `json:"media,omitempty"`
	Locale             string                       `json:"locale"`
}

type RouteContext struct {
	Path   string            `json:"path"`
	Params map[string]string `json:"params"`
	Search string            `json:"search"`
}

type SystemAssetsPlan struct {
	LogoURL string `json:"logo_url,omitempty"`
}

type DetailLinkPlan struct {
	RouteID      string `json:"route_id"`
	Field        string `json:"field"`
	PathTemplate string `json:"path_template"`
}

// FeaturePackage contains the exact ready feature build and Core file
// references selected by the immutable snapshot. The worker reads bytes only
// through its scoped Core file capability and verifies each reference.
type FeaturePackage struct {
	Key      string          `json:"key"`
	Version  string          `json:"version"`
	Digest   string          `json:"digest"`
	Manifest json.RawMessage `json:"manifest"`
	Files    []FeatureFile   `json:"files"`
}

type FeatureFile struct {
	Path      string `json:"path"`
	FileID    string `json:"file_id"`
	MediaType string `json:"media_type"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
}

// PublicationMediaType maps the generic ZIP storage MIME to the media type
// used to serve the verified asset. MediaType itself remains the Core pin.
func (file FeatureFile) PublicationMediaType() string {
	if file.MediaType != "application/octet-stream" {
		if validInputMediaType(file.MediaType) {
			return file.MediaType
		}
		return ""
	}
	switch strings.ToLower(path.Ext(file.Path)) {
	case ".js", ".mjs":
		return "text/javascript"
	case ".css":
		return "text/css"
	case ".json":
		return "application/json"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	default:
		return ""
	}
}

// ContentProjection is the immutable public locale publication supplied to
// this route build. It deliberately contains no draft or private workflow data.
type ContentProjection struct {
	Revision   int64                                 `json:"revision"`
	Digest     string                                `json:"digest"`
	Records    []contracts.PublishedContentRecord    `json:"records"`
	Selections []contracts.PublishedContentSelection `json:"selections"`
}

// InputAsset is a verified immutable Core file that the page or compiled
// design-token CSS references in the final artifact.
type InputAsset struct {
	Path        string `json:"path"`
	FileID      string `json:"file_id"`
	MediaType   string `json:"media_type"`
	ContentType string `json:"content_type"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
}

// Plan is the exact byte sequence digested by PlanDigest.
type Plan struct {
	Version     string            `json:"version"`
	InputDigest string            `json:"input_digest"`
	Input       TrustedInput      `json:"input"`
	Page        PagePlan          `json:"page"`
	Features    []FeaturePackage  `json:"features"`
	Content     ContentProjection `json:"content"`
	Assets      []InputAsset      `json:"assets"`
}

// Artifact describes one immutable Core file produced by a render.
type Artifact struct {
	Path      string `json:"path"`
	MediaType string `json:"media_type"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	FileID    string `json:"file_id,omitempty"`
}

// Manifest is the versioned, verifiable artifact index. It is uploaded to
// Core together with the rendered document and referenced by the task result.
type Manifest struct {
	Format      string      `json:"format"`
	InputDigest string      `json:"input_digest"`
	Locale      string      `json:"locale"`
	Artifacts   []Artifact  `json:"artifacts"`
	Render      RenderProof `json:"render"`
}

// RenderProof records the in-container isolation facts observed before the
// browser was started and after the DOM was captured.
type RenderProof struct {
	Backend          string `json:"backend"`
	Image            string `json:"image"`
	SeccompMode      int    `json:"seccomp_mode"`
	CapEff           string `json:"cap_eff"`
	NoNewPrivs       bool   `json:"no_new_privs"`
	ReadOnlyRootFS   bool   `json:"read_only_root_fs"`
	NetworkDenied    bool   `json:"network_denied"`
	CPUQuota         string `json:"cpu_quota"`
	MemoryLimitBytes int64  `json:"memory_limit_bytes"`
	PIDsLimit        int64  `json:"pids_limit"`
	BrowserVersion   string `json:"browser_version"`
	Locale           string `json:"locale"`
	DOMMarker        string `json:"dom_marker"`
}

// ArtifactSet is the in-memory output of one successful render.
type ArtifactSet struct {
	ManifestJSON []byte
	Document     []byte
	Manifest     Manifest
}

func Digest(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return HexDigest(encoded), nil
}

func HexDigest(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

// FeatureManifestDigest sorts keys before hashing so the pin survives JSONB.
// The Core IDs pin each original immutable file, including the ZIP manifest.
func FeatureManifestDigest(manifest json.RawMessage, fileIDs []string) (string, error) {
	if !strictjson.ValidJSON(manifest) {
		return "", ErrInvalidPlan
	}
	decoder := json.NewDecoder(bytes.NewReader(manifest))
	decoder.UseNumber()
	var fields map[string]any
	if err := decoder.Decode(&fields); err != nil || fields == nil {
		return "", ErrInvalidPlan
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return "", ErrInvalidPlan
	}
	ids := append([]string(nil), fileIDs...)
	sort.Strings(ids)
	sum := sha256.New()
	_, _ = sum.Write(encoded)
	for _, id := range ids {
		_, _ = sum.Write([]byte(id))
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// ValidateTrustedInput fails closed for missing, malformed, or unversioned
// inputs. Every component of the digest must be immutable and bounded.
func ValidateTrustedInput(input TrustedInput) error {
	if input.Version != TrustedInputVersion || input.SnapshotID == "" || input.SnapshotRevision < 1 ||
		!isDigest(input.SnapshotDigest) || input.SystemModelRevision < 1 || !isDigest(input.SystemModelDigest) ||
		input.Locale == "" || strings.ContainsAny(input.Locale, "\x00\r\n") || input.LocaleCatalogRevision < 1 ||
		input.ContentPublicationRevision < 0 || input.DocumentShellRevision < 0 || !isDigest(input.DocumentShellDigest) ||
		!isDigest(input.LocaleSelectionDigest) || !isDigest(input.ContentDataDigest) ||
		!isDigest(input.FeaturePackageDigest) || !isDigest(input.DependencyLockDigest) ||
		input.RuntimeABI != RuntimeABI || input.RuntimeAPIVersion != RuntimeAPIVersion ||
		!isCanonicalUUID(input.RouteID) || input.RouteRevision < 1 {
		return ErrInvalidInput
	}
	path, err := contracts.NormalizePath(input.RoutePath)
	if err != nil || path != input.RoutePath {
		return ErrInvalidInput
	}
	return nil
}

func isCanonicalUUID(value string) bool {
	if len(value) != 36 || value != strings.ToLower(value) {
		return false
	}
	for index, char := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			if char != '-' {
				return false
			}
			continue
		}
		if index == 14 && (char < '1' || char > '8') {
			return false
		}
		if index == 19 && char != '8' && char != '9' && char != 'a' && char != 'b' {
			return false
		}
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

// InputDigest computes the canonical digest of the complete trusted input.
// Map-like values are already reduced to stable digests by the resolver.
func InputDigest(input TrustedInput) (string, error) {
	if err := ValidateTrustedInput(input); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	return HexDigest(encoded), nil
}

func ValidatePlan(plan Plan) error {
	if plan.Version != PlanVersion || !isDigest(plan.InputDigest) ||
		ValidateTrustedInput(plan.Input) != nil || strings.TrimSpace(plan.Page.Title) == "" ||
		len(plan.Page.Title) > 1024 || len(plan.Page.Description) > 4096 || len(plan.Page.Robots) > 256 || len(plan.Page.DesignCSS) > 1<<20 ||
		len(plan.Page.Placements) == 0 || len(plan.Features) == 0 || plan.Content.Revision != plan.Input.ContentPublicationRevision ||
		!validPublicJSONValue(plan.Page.OGMetadata) || !validPublicJSONValue(plan.Content.Records) ||
		!validPublicJSONValue(plan.Content.Selections) {
		return ErrInvalidPlan
	}
	expected, err := InputDigest(plan.Input)
	if err != nil || expected != plan.InputDigest {
		return ErrInvalidPlan
	}
	featureDigests := make(map[string]string, len(plan.Features))
	lockDigests := make(map[string]string, len(plan.Features))
	featureByKey := make(map[string]FeaturePackage, len(plan.Features))
	manifestByKey := make(map[string]featureManifestProjection, len(plan.Features))
	fileIDs := make(map[string]struct{})
	for index, feature := range plan.Features {
		if !validIdentifier(feature.Key) || !validSemver(feature.Version) || !isDigest(feature.Digest) || len(feature.Manifest) == 0 ||
			len(feature.Manifest) > 1<<20 || len(feature.Files) == 0 || (index > 0 && plan.Features[index-1].Key >= feature.Key) {
			return ErrInvalidPlan
		}
		if _, duplicate := featureByKey[feature.Key]; duplicate {
			return ErrInvalidPlan
		}
		featureByKey[feature.Key] = feature
		manifest, err := validateFeatureManifest(feature)
		if err != nil {
			return ErrInvalidPlan
		}
		manifestByKey[feature.Key] = manifest
		filesByPath := make(map[string]FeatureFile, len(feature.Files))
		fileMap := make(map[string]string, len(feature.Files))
		fileValues := make([]string, 0, len(feature.Files))
		for fileIndex, file := range feature.Files {
			if !validRelativePath(file.Path) || !isCanonicalUUID(file.FileID) || file.PublicationMediaType() == "" ||
				!isDigest(file.SHA256) || file.Size <= 0 || file.Size > 1<<30 ||
				(fileIndex > 0 && feature.Files[fileIndex-1].Path >= file.Path) {
				return ErrInvalidPlan
			}
			if _, duplicate := filesByPath[file.Path]; duplicate {
				return ErrInvalidPlan
			}
			if _, duplicate := fileIDs[file.FileID]; duplicate {
				return ErrInvalidPlan
			}
			fileIDs[file.FileID] = struct{}{}
			filesByPath[file.Path] = file
			fileMap[file.Path] = file.FileID
			fileValues = append(fileValues, file.FileID)
		}
		if !manifest.declaredFilesPresent(filesByPath) {
			return ErrInvalidPlan
		}
		packageDigest, err := FeatureManifestDigest(feature.Manifest, fileValues)
		if err != nil {
			return ErrInvalidPlan
		}
		featureDigests[feature.Key] = packageDigest
		lockPayload, err := json.Marshal(struct {
			FeatureID  string            `json:"feature_id"`
			Version    string            `json:"version"`
			Digest     string            `json:"digest"`
			Kind       string            `json:"kind"`
			APIVersion string            `json:"api_version,omitempty"`
			Files      map[string]string `json:"files"`
		}{FeatureID: feature.Key, Version: feature.Version, Digest: feature.Digest, Kind: manifest.Kind,
			APIVersion: manifest.APIVersion, Files: fileMap})
		if err != nil {
			return ErrInvalidPlan
		}
		lockDigests[feature.Key] = HexDigest(lockPayload)
	}
	featureDigest, err := MergeInputDigests(featureDigests)
	if err != nil || featureDigest != plan.Input.FeaturePackageDigest {
		return ErrInvalidPlan
	}
	lockDigest, err := MergeInputDigests(lockDigests)
	if err != nil || lockDigest != plan.Input.DependencyLockDigest {
		return ErrInvalidPlan
	}
	placementIDs := make(map[string]struct{}, len(plan.Page.Placements))
	placementPackageKeys := make(map[string]struct{}, len(plan.Page.Placements))
	for _, placement := range plan.Page.Placements {
		feature, ok := featureByKey[placement.FeatureKey]
		manifest := manifestByKey[placement.FeatureKey]
		if !ok || placement.Version != feature.Version || !validIdentifier(placement.ID) || !validIdentifier(placement.Slot) ||
			manifest.Kind != "placement" ||
			(placement.Region != "" && placement.Region != "main" && placement.Region != "outside") ||
			placement.Context.Arguments == nil || placement.Context.Content == nil ||
			!validPublicMap(placement.Context.Arguments) || !validPublicMap(placement.Context.Content) ||
			placement.Context.Locale != plan.Input.Locale || placement.Context.Route.Path != plan.Input.RoutePath ||
			!validRouteContext(placement.Context.Route) || !validPublicString(placement.Context.CollectionEndpoint) ||
			!validSDK(placement.Context.SDK) || !validSystemAsset(placement.Context.SystemAssets, plan.Input.RoutePath) ||
			!validDetailLink(placement.Context.DetailLink) {
			return ErrInvalidPlan
		}
		if _, duplicate := placementIDs[placement.ID]; duplicate {
			return ErrInvalidPlan
		}
		placementIDs[placement.ID] = struct{}{}
		placementPackageKeys[placement.FeatureKey] = struct{}{}
		if !featureDeclaresSlot(feature.Manifest, placement.Slot) {
			return ErrInvalidPlan
		}
	}
	if !validateProviderClosure(manifestByKey, placementPackageKeys) {
		return ErrInvalidPlan
	}
	if len(plan.Content.Records) > 100000 || len(plan.Content.Selections) > 100000 || plan.Content.Digest != plan.Input.ContentDataDigest {
		return ErrInvalidPlan
	}
	contentDigest, err := contracts.ContentDataDigest(plan.Content.Records, plan.Content.Selections)
	if err != nil || contentDigest != plan.Content.Digest {
		return ErrInvalidPlan
	}
	for _, record := range plan.Content.Records {
		if record.ID == "" || record.TranslationID == "" || record.Locale != plan.Input.Locale || record.EntityID == "" || record.SortOrder < 0 || !validPublicMap(record.Values) {
			return ErrInvalidPlan
		}
	}
	for _, selection := range plan.Content.Selections {
		if selection.PlacementID == "" || selection.InputKey == "" || (selection.Mode != "all" && selection.Mode != "ids") || !validPublicJSONValue(selection.RecordIDs) {
			return ErrInvalidPlan
		}
	}
	if len(plan.Assets) > 10000 {
		return ErrInvalidPlan
	}
	shellDigest, shellErr := documentshell.Digest(plan.Page.DocumentShell)
	if shellErr != nil || shellDigest != plan.Input.DocumentShellDigest {
		return ErrInvalidPlan
	}
	shellRequirements, shellErr := documentshell.AssetUsages(plan.Page.DocumentShell)
	if shellErr != nil {
		return ErrInvalidPlan
	}
	shellAssets := make(map[string]InputAsset, len(shellRequirements))
	for index, asset := range plan.Assets {
		if !validRelativePath(asset.Path) || !isCanonicalUUID(asset.FileID) || !validInputMediaType(asset.MediaType) || !validInputMediaType(asset.ContentType) ||
			!isDigest(asset.SHA256) || asset.Size <= 0 || asset.Size > 1<<30 || (index > 0 && plan.Assets[index-1].Path >= asset.Path) {
			return ErrInvalidPlan
		}
		if _, duplicate := fileIDs[asset.FileID]; duplicate {
			return ErrInvalidPlan
		}
		fileIDs[asset.FileID] = struct{}{}
		if _, required := shellRequirements[asset.FileID]; required {
			shellAssets[asset.FileID] = asset
		}
	}
	if len(shellAssets) != len(shellRequirements) {
		return ErrInvalidPlan
	}
	for fileID, requirements := range shellRequirements {
		asset, exists := shellAssets[fileID]
		if !exists || !validDocumentShellAssetType(asset.ContentType, requirements) {
			return ErrInvalidPlan
		}
	}
	assetPaths := make(map[string]struct{}, len(plan.Assets))
	for _, asset := range plan.Assets {
		assetPaths[asset.Path] = struct{}{}
	}
	for _, placement := range plan.Page.Placements {
		if !systemAssetIsDeclared(placement.Context.SystemAssets, plan.Input.RoutePath, assetPaths) ||
			!validMediaVariants(placement.Context.Media, plan.Input.RoutePath, assetPaths) {
			return ErrInvalidPlan
		}
	}
	return nil
}

func validDocumentShellAssetType(value string, requirements documentshell.AssetUsage) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return false
	}
	if requirements.Stylesheet && mediaType != "text/css" {
		return false
	}
	if requirements.Script && mediaType != "text/javascript" && mediaType != "application/javascript" {
		return false
	}
	if requirements.Image {
		switch mediaType {
		case "image/jpeg", "image/png", "image/webp", "image/avif", "image/gif":
		default:
			return false
		}
	}
	return true
}

type featureManifestProjection struct {
	FormatVersion int                           `json:"formatVersion"`
	Key           string                        `json:"key"`
	Version       string                        `json:"version"`
	EngineAPI     string                        `json:"engineApi"`
	Kind          string                        `json:"kind"`
	APIVersion    string                        `json:"apiVersion"`
	Exports       []string                      `json:"exports"`
	Dependencies  []featureDependencyProjection `json:"dependencies"`
	Runtime       struct {
		ABI          string   `json:"abi"`
		Entry        string   `json:"entry"`
		Styles       []string `json:"styles"`
		SharedStyles []string `json:"sharedStyles"`
		Origins      []string `json:"origins"`
	} `json:"runtime"`
	Slots []string `json:"slots"`
}

type featureDependencyProjection struct {
	FeatureID  string   `json:"featureKey"`
	Range      string   `json:"range"`
	APIVersion string   `json:"apiVersion"`
	Exports    []string `json:"exports"`
}

func validateFeatureManifest(feature FeaturePackage) (featureManifestProjection, error) {
	var manifest featureManifestProjection
	decoder := json.NewDecoder(bytes.NewReader(feature.Manifest))
	if decoder.Decode(&manifest) != nil || (manifest.FormatVersion != 2 && manifest.FormatVersion != 3) || manifest.Key != feature.Key || manifest.Version != feature.Version ||
		manifest.Runtime.ABI != RuntimeABI || !validRelativePath(manifest.Runtime.Entry) {
		return featureManifestProjection{}, ErrInvalidPlan
	}
	if manifest.FormatVersion == 2 {
		var fields map[string]json.RawMessage
		if json.Unmarshal(feature.Manifest, &fields) != nil {
			return featureManifestProjection{}, ErrInvalidPlan
		}
		for _, key := range []string{"kind", "apiVersion", "exports", "dependencies"} {
			if _, present := fields[key]; present {
				return featureManifestProjection{}, ErrInvalidPlan
			}
		}
		manifest.Kind = "placement"
		manifest.Dependencies = []featureDependencyProjection{}
	} else if manifest.EngineAPI != "website-runtime-api/v2" || manifest.Dependencies == nil {
		return featureManifestProjection{}, ErrInvalidPlan
	}
	if manifest.Kind == "placement" {
		if len(manifest.Slots) == 0 || manifest.APIVersion != "" || manifest.Exports != nil ||
			(manifest.FormatVersion == 3 && len(manifest.Runtime.Origins) != 0) {
			return featureManifestProjection{}, ErrInvalidPlan
		}
	} else if manifest.Kind == "provider" {
		if len(manifest.Slots) != 0 || !validSemver(manifest.APIVersion) || !validProviderExports(manifest.Exports) || len(manifest.Runtime.Origins) > 32 {
			return featureManifestProjection{}, ErrInvalidPlan
		}
		seenOrigins := make(map[string]struct{}, len(manifest.Runtime.Origins))
		for _, origin := range manifest.Runtime.Origins {
			if !validProviderOrigin(origin) {
				return featureManifestProjection{}, ErrInvalidPlan
			}
			if _, duplicate := seenOrigins[origin]; duplicate {
				return featureManifestProjection{}, ErrInvalidPlan
			}
			seenOrigins[origin] = struct{}{}
		}
	} else {
		return featureManifestProjection{}, ErrInvalidPlan
	}
	if len(manifest.Dependencies) > 128 {
		return featureManifestProjection{}, ErrInvalidPlan
	}
	seenDependencies := make(map[string]struct{}, len(manifest.Dependencies))
	for _, dependency := range manifest.Dependencies {
		if !validProviderKey(dependency.FeatureID) || dependency.FeatureID == manifest.Key || !validProviderRange(dependency.Range) ||
			!validSemver(dependency.APIVersion) || !validProviderExports(dependency.Exports) {
			return featureManifestProjection{}, ErrInvalidPlan
		}
		if _, duplicate := seenDependencies[dependency.FeatureID]; duplicate {
			return featureManifestProjection{}, ErrInvalidPlan
		}
		seenDependencies[dependency.FeatureID] = struct{}{}
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return featureManifestProjection{}, ErrInvalidPlan
	}
	return manifest, nil
}

func validProviderKey(value string) bool {
	if len(value) == 0 || len(value) > 128 || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, char := range value[1:] {
		if !(char >= 'a' && char <= 'z') && !(char >= '0' && char <= '9') && char != '.' && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validProviderOrigin(value string) bool {
	if !strings.HasPrefix(value, "https://") {
		return false
	}
	authority := strings.TrimPrefix(value, "https://")
	if strings.ContainsAny(authority, "/?#@\\* \t\r\n") {
		return false
	}
	host := authority
	if colon := strings.LastIndexByte(authority, ':'); colon >= 0 {
		if strings.Contains(authority[:colon], ":") || colon == len(authority)-1 {
			return false
		}
		port := authority[colon+1:]
		parsed, err := strconv.Atoi(port)
		if err != nil || parsed < 1 || parsed > 65535 || strconv.Itoa(parsed) != port || parsed == 443 {
			return false
		}
		host = authority[:colon]
	}
	if host == "" || host != strings.ToLower(host) || strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil {
		return false
	}
	for _, char := range host {
		if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') &&
			!(char >= '0' && char <= '9') && char != '.' && char != '-' {
			return false
		}
	}
	parsed, err := url.Parse(value)
	return err == nil && parsed.Scheme == "https" && parsed.Host == authority && parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.User == nil
}

func validProviderExports(values []string) bool {
	if len(values) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if len(value) == 0 || !isJSIdentifier(value) {
			return false
		}
		if _, duplicate := seen[value]; duplicate {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func stableVersionParts(value string) ([3]int, bool) {
	if strings.TrimSpace(value) != value || value == "" {
		return [3]int{}, false
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var result [3]int
	for index, part := range parts {
		parsed, err := strconv.Atoi(part)
		if err != nil || parsed < 0 || strconv.Itoa(parsed) != part {
			return [3]int{}, false
		}
		result[index] = parsed
	}
	return result, true
}

func validProviderRange(expression string) bool {
	if strings.TrimSpace(expression) != expression || expression == "" {
		return false
	}
	bound := expression
	for _, operator := range []string{"^", "~", ">=", "<"} {
		if strings.HasPrefix(expression, operator) {
			bound = strings.TrimPrefix(expression, operator)
			break
		}
	}
	_, ok := stableVersionParts(bound)
	return ok
}

func isJSIdentifier(value string) bool {
	for index, char := range value {
		if index == 0 {
			if !(char == '_' || char == '$' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z') {
				return false
			}
		} else if !(char == '_' || char == '$' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9') {
			return false
		}
	}
	return true
}

func validateProviderClosure(manifests map[string]featureManifestProjection, placements map[string]struct{}) bool {
	expectedProviders := make(map[string]struct{})
	state := make(map[string]uint8, len(manifests))
	var visit func(string) bool
	visit = func(key string) bool {
		if state[key] == 1 {
			return false
		}
		if state[key] == 2 {
			return true
		}
		manifest, exists := manifests[key]
		if !exists {
			return false
		}
		state[key] = 1
		for _, dependency := range manifest.Dependencies {
			provider, exists := manifests[dependency.FeatureID]
			if !exists || provider.Kind != "provider" || provider.APIVersion != dependency.APIVersion ||
				!versionSatisfiesProviderRange(provider.Version, dependency.Range) || !exportsContain(provider.Exports, dependency.Exports) {
				return false
			}
			expectedProviders[dependency.FeatureID] = struct{}{}
			if !visit(dependency.FeatureID) {
				return false
			}
		}
		state[key] = 2
		return true
	}

	placementKeys := make([]string, 0, len(placements))
	for key := range placements {
		placementKeys = append(placementKeys, key)
	}
	sort.Strings(placementKeys)
	for _, key := range placementKeys {
		if !visit(key) {
			return false
		}
	}
	for key, manifest := range manifests {
		if manifest.Kind == "placement" {
			if _, placed := placements[key]; !placed {
				return false
			}
		} else if _, expected := expectedProviders[key]; !expected {
			return false
		}
	}
	return len(expectedProviders) <= 128
}

func exportsContain(available, required []string) bool {
	set := make(map[string]struct{}, len(available))
	for _, value := range available {
		set[value] = struct{}{}
	}
	for _, value := range required {
		if _, exists := set[value]; !exists {
			return false
		}
	}
	return true
}

func versionSatisfiesProviderRange(version, expression string) bool {
	if !validSemver(version) || strings.Contains(strings.SplitN(version, "+", 2)[0], "-") || !validProviderRange(expression) {
		return false
	}
	actual, ok := stableVersionParts(strings.SplitN(version, "+", 2)[0])
	if !ok {
		return false
	}
	compare := func(left, right [3]int) int {
		for index := range left {
			if left[index] < right[index] {
				return -1
			}
			if left[index] > right[index] {
				return 1
			}
		}
		return 0
	}
	compareBound := func(left, right [3]int) int { return compare(left, right) }
	op := "="
	boundText := expression
	for _, candidate := range []string{"^", "~", ">=", "<"} {
		if strings.HasPrefix(expression, candidate) {
			op, boundText = candidate, strings.TrimPrefix(expression, candidate)
			break
		}
	}
	bound, ok := stableVersionParts(boundText)
	if !ok {
		return false
	}
	switch op {
	case "=":
		return compareBound(actual, bound) == 0
	case ">=":
		return compareBound(actual, bound) >= 0
	case "<":
		return compareBound(actual, bound) < 0
	case "~":
		return compareBound(actual, bound) >= 0 && actual[0] == bound[0] && actual[1] == bound[1]
	case "^":
		if compareBound(actual, bound) < 0 {
			return false
		}
		if bound[0] > 0 {
			return actual[0] == bound[0]
		}
		if bound[1] > 0 {
			return actual[0] == 0 && actual[1] == bound[1]
		}
		return actual[0] == 0 && actual[1] == 0 && actual[2] == bound[2]
	default:
		return false
	}
}

func (manifest featureManifestProjection) declaredFilesPresent(files map[string]FeatureFile) bool {
	entry := files[manifest.Runtime.Entry]
	if entry.Path == "" || !(strings.HasSuffix(entry.Path, ".mjs") || strings.HasSuffix(entry.Path, ".js")) {
		return false
	}
	for _, asset := range append(append([]string{}, manifest.Runtime.Styles...), manifest.Runtime.SharedStyles...) {
		file, exists := files[asset]
		if !exists || !strings.HasSuffix(asset, ".css") || file.Path == "" {
			return false
		}
	}
	return true
}

func featureDeclaresSlot(raw json.RawMessage, slot string) bool {
	var manifest featureManifestProjection
	if json.Unmarshal(raw, &manifest) != nil {
		return false
	}
	for _, declared := range manifest.Slots {
		if declared == slot {
			return true
		}
	}
	return false
}

func validRelativePath(value string) bool {
	if value == "" || !utf8.ValidString(value) || strings.TrimSpace(value) != value ||
		strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\\:\x00?#%") || path.Clean(value) != value {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	for _, char := range value {
		if char < 0x20 || char == 0x7f {
			return false
		}
	}
	return true
}

func validInputMediaType(value string) bool {
	if value == "" || len(value) > 127 || strings.ContainsAny(value, "\r\n") {
		return false
	}
	mediaType, parameters, err := mime.ParseMediaType(value)
	if err != nil {
		return false
	}
	switch mediaType {
	case "text/html", "text/css", "text/javascript", "application/javascript", "application/json", "application/octet-stream",
		"image/jpeg", "image/png", "image/webp", "image/avif", "image/gif", "font/woff", "font/woff2", "application/font-woff", "video/mp4", "video/webm":
	default:
		return false
	}
	if len(parameters) == 0 {
		return true
	}
	return len(parameters) == 1 && parameters["charset"] == "utf-8" &&
		(mediaType == "text/html" || mediaType == "text/css" || mediaType == "text/javascript" || mediaType == "application/javascript")
}

func validIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 128 || !isASCIIAlphaNumeric(value[0]) {
		return false
	}
	for _, char := range value[1:] {
		if !isASCIIAlphaNumeric(byte(char)) && char != '.' && char != '_' && char != ':' && char != '-' {
			return false
		}
	}
	return true
}

func isASCIIAlphaNumeric(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z' || value >= '0' && value <= '9'
}

func validSemver(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	parts := strings.SplitN(value, "+", 2)
	core := strings.SplitN(parts[0], "-", 2)[0]
	segments := strings.Split(core, ".")
	if len(segments) != 3 {
		return false
	}
	for _, segment := range segments {
		if segment == "" || (len(segment) > 1 && segment[0] == '0') {
			return false
		}
		for _, char := range segment {
			if char < '0' || char > '9' {
				return false
			}
		}
	}
	return true
}

func validPublicString(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsAny(value, "\x00\r\n") && len(value) <= 4096
}

func validRouteContext(route RouteContext) bool {
	path, err := contracts.NormalizePath(route.Path)
	if err != nil || path != route.Path || !validPublicString(route.Search) || len(route.Params) > 128 {
		return false
	}
	for key, value := range route.Params {
		if key == "" || !validPublicString(key) || !validPublicString(value) || containsSecretWord(key) {
			return false
		}
	}
	return true
}

func validSDK(values []string) bool {
	if len(values) > 32 {
		return false
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if !validIdentifier(value) {
			return false
		}
		if _, duplicate := seen[value]; duplicate {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func validMediaVariants(values map[string]map[string]string, routePath string, assets map[string]struct{}) bool {
	if len(values) > 1024 {
		return false
	}
	base := strings.TrimSuffix(routePath, "/") + "/"
	for primary, variants := range values {
		primaryPath := strings.TrimPrefix(primary, base)
		if !strings.HasPrefix(primary, base) || !validRelativePath(primaryPath) || len(variants) == 0 || len(variants) > 9 {
			return false
		}
		if _, exists := assets[primaryPath]; !exists {
			return false
		}
		containsPrimary := false
		for name, path := range variants {
			assetPath := strings.TrimPrefix(path, base)
			if !validMediaVariantName(name) || !strings.HasPrefix(path, base) || !validRelativePath(assetPath) {
				return false
			}
			if _, exists := assets[assetPath]; !exists {
				return false
			}
			if path == primary {
				containsPrimary = true
			}
		}
		if !containsPrimary {
			return false
		}
	}
	return true
}

func validMediaVariantName(value string) bool {
	if len(value) < 1 || len(value) > 32 || value[0] < 'a' || value[0] > 'z' {
		return false
	}
	for _, char := range value[1:] {
		if !(char >= 'a' && char <= 'z') && !(char >= '0' && char <= '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validSystemAsset(value SystemAssetsPlan, routePath string) bool {
	if value.LogoURL == "" {
		return true
	}
	prefix := strings.TrimSuffix(routePath, "/") + "/"
	if !strings.HasPrefix(value.LogoURL, prefix) {
		return false
	}
	relative := strings.TrimPrefix(value.LogoURL, prefix)
	return validRelativePath(relative)
}

func systemAssetIsDeclared(value SystemAssetsPlan, routePath string, assets map[string]struct{}) bool {
	if value.LogoURL == "" {
		return true
	}
	prefix := strings.TrimSuffix(routePath, "/") + "/"
	if !strings.HasPrefix(value.LogoURL, prefix) {
		return false
	}
	relative := strings.TrimPrefix(value.LogoURL, prefix)
	if !validRelativePath(relative) {
		return false
	}
	_, exists := assets[relative]
	return exists
}

func validDetailLink(value *DetailLinkPlan) bool {
	if value == nil {
		return true
	}
	return isCanonicalUUID(value.RouteID) && validIdentifier(value.Field) &&
		validPublicString(value.PathTemplate) && strings.HasPrefix(value.PathTemplate, "/") &&
		!strings.ContainsAny(value.PathTemplate, "\r\n?#")
}

func validPublicMap(value map[string]any) bool {
	if value == nil {
		return true
	}
	return validPublicJSONValue(value)
}

func validPublicJSONValue(value any) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var normalized any
	if decoder.Decode(&normalized) != nil {
		return false
	}
	return inspectPublicJSON(normalized, 0)
}

func inspectPublicJSON(value any, depth int) bool {
	if depth > 64 {
		return false
	}
	switch typed := value.(type) {
	case map[string]any:
		for key, nested := range typed {
			if key == "" || containsSecretWord(key) || !inspectPublicJSON(nested, depth+1) {
				return false
			}
		}
	case []any:
		for _, nested := range typed {
			if !inspectPublicJSON(nested, depth+1) {
				return false
			}
		}
	case string:
		if !validPublicString(typed) {
			return false
		}
	case json.Number:
		if _, err := typed.Float64(); err != nil {
			return false
		}
	case nil, bool:
	default:
		return false
	}
	return true
}

func containsSecretWord(value string) bool {
	lower := strings.ToLower(value)
	for _, forbidden := range []string{"password", "passwd", "secret", "token", "credential", "apikey", "api_key", "api-key", "privatekey", "private_key", "private-key", "authorization", "cookie"} {
		if strings.Contains(lower, forbidden) {
			return true
		}
	}
	return false
}

func MarshalPlan(plan Plan) ([]byte, error) {
	if err := ValidatePlan(plan); err != nil {
		return nil, err
	}
	return json.Marshal(plan)
}

// BuildArtifactSet creates the deterministic document and manifest bytes. The
// manifest checksums are computed over those exact bytes and are verified by
// Core on upload.
func BuildArtifactSet(plan Plan, document []byte, proof RenderProof) (ArtifactSet, error) {
	if err := ValidatePlan(plan); err != nil {
		return ArtifactSet{}, err
	}
	if len(document) == 0 || len(document) > 1<<20 || proof.BrowserVersion == "" || proof.DOMMarker == "" {
		return ArtifactSet{}, ErrInvalidManifest
	}
	documentCopy := append([]byte(nil), document...)
	manifest := Manifest{
		Format:      ArtifactFormat,
		InputDigest: plan.InputDigest,
		Locale:      plan.Input.Locale,
		Artifacts: []Artifact{{
			Path: "index.html", MediaType: HTMLMediaType,
			SHA256: HexDigest(documentCopy), Size: int64(len(documentCopy)),
		}},
		Render: proof,
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return ArtifactSet{}, err
	}
	return ArtifactSet{ManifestJSON: encoded, Document: documentCopy, Manifest: manifest}, nil
}

// VerifyManifest performs a local structural check of an artifact manifest.
// It never activates an artifact; Core-only storage and checksum verification
// remain the authority for bytes.
func VerifyManifest(raw []byte, expectedInputDigest string) (Manifest, error) {
	var manifest Manifest
	if len(raw) == 0 || len(raw) > 1<<20 || !isDigest(expectedInputDigest) {
		return Manifest{}, ErrInvalidManifest
	}
	if err := strictjson.DecodeBytes(raw, &manifest); err != nil {
		return Manifest{}, ErrInvalidManifest
	}
	if manifest.Format != ArtifactFormat || manifest.InputDigest != expectedInputDigest ||
		manifest.Locale == "" || len(manifest.Artifacts) == 0 || len(manifest.Artifacts) > MaxManifestFiles {
		return Manifest{}, ErrInvalidManifest
	}
	if proof := manifest.Render; proof.Backend != "docker-linux" || proof.Image == "" ||
		proof.SeccompMode < 2 || !strings.EqualFold(proof.CapEff, "0000000000000000") || !proof.NoNewPrivs ||
		!proof.ReadOnlyRootFS || !proof.NetworkDenied || proof.CPUQuota == "" ||
		proof.MemoryLimitBytes <= 0 || proof.PIDsLimit <= 0 || proof.BrowserVersion == "" ||
		proof.Locale != manifest.Locale || proof.DOMMarker == "" {
		return Manifest{}, ErrInvalidManifest
	}
	seen := make(map[string]struct{}, len(manifest.Artifacts))
	seenFiles := make(map[string]struct{}, len(manifest.Artifacts))
	htmlCount := 0
	for _, artifact := range manifest.Artifacts {
		if !validRelativePath(artifact.Path) || strings.Contains(artifact.Path, "..") ||
			!validInputMediaType(artifact.MediaType) || !isCanonicalUUID(artifact.FileID) ||
			artifact.Size <= 0 || !isDigest(artifact.SHA256) {
			return Manifest{}, ErrInvalidManifest
		}
		if _, duplicate := seen[artifact.Path]; duplicate {
			return Manifest{}, ErrInvalidManifest
		}
		seen[artifact.Path] = struct{}{}
		if _, duplicate := seenFiles[artifact.FileID]; duplicate {
			return Manifest{}, ErrInvalidManifest
		}
		seenFiles[artifact.FileID] = struct{}{}
		mediaType, _, _ := mime.ParseMediaType(artifact.MediaType)
		if mediaType == "text/html" {
			if artifact.Path != "index.html" {
				return Manifest{}, ErrInvalidManifest
			}
			htmlCount++
		} else if artifact.Path == "index.html" {
			return Manifest{}, ErrInvalidManifest
		}
	}
	if htmlCount != 1 {
		return Manifest{}, ErrInvalidManifest
	}
	return manifest, nil
}

// MergeInputDigests reduces an ordered set of named digests without depending
// on map iteration order.
func MergeInputDigests(values map[string]string) (string, error) {
	if len(values) == 0 {
		return "", ErrInvalidInput
	}
	keys := make([]string, 0, len(values))
	for key, value := range values {
		if key == "" || !isDigest(value) {
			return "", ErrInvalidInput
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]struct {
		Name   string `json:"name"`
		Digest string `json:"digest"`
	}, 0, len(keys))
	for _, key := range keys {
		items = append(items, struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		}{Name: key, Digest: values[key]})
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return "", fmt.Errorf("encode digest set: %w", err)
	}
	return HexDigest(encoded), nil
}

func isDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
