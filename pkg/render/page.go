package render

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"mime"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

// ErrInvalidView is the sentinel for every rejected PageView. Callers can use
// errors.Is to distinguish a bad view from template or writer failures.
var ErrInvalidView = errors.New("invalid page view")

const (
	BootstrapElementID = "website-bootstrap"
	MainElementID      = "website-main"
)

var (
	//go:embed page.tmpl
	pageTemplateSource string
	pageTemplate       = template.Must(template.New("page").Parse(pageTemplateSource))
	identifierPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	slotPattern        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	integrityPattern   = regexp.MustCompile(`^(sha256|sha384|sha512)-[A-Za-z0-9+/=_-]{16,}$`)
	seoKeyPattern      = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
)

type PlacementRegion string

const (
	PlacementRegionMain    PlacementRegion = "main"
	PlacementRegionOutside PlacementRegion = "outside"
)

type LifecycleOperation string

const (
	LifecycleRender  LifecycleOperation = "render"
	LifecycleHydrate LifecycleOperation = "hydrate"
)

type LifecycleAttrs struct {
	Operation  LifecycleOperation
	FeatureKey string
	SignalID   string
}

type AssetKind string

const (
	AssetStyle  AssetKind = "style"
	AssetScript AssetKind = "script"
)

// Asset is a content-addressed runtime file with server-derived SRI metadata.
type Asset struct {
	Kind      AssetKind
	Path      string
	Integrity string
}

// DocumentAsset is the verified, immutable artifact mapping for a shell Core
// file. Core/Website establish the mapping; render only checks and emits it.
type DocumentAsset struct {
	Path      string
	MediaType string
	Integrity string
}

type PlacementView struct {
	ID        string
	Slot      string
	Region    PlacementRegion
	HTML      ReadyHTML
	Lifecycle LifecycleAttrs
}

type PageView struct {
	Shell         documentshell.DocumentShell
	ShellAssets   map[string]DocumentAsset
	Locale        string
	ArtifactBase  string
	ContentPolicy string
	Title         string
	Description   string
	Robots        string
	OGMetadata    map[string]string
	StatusCode    int
	Placements    []PlacementView
	Bootstrap     any
	RuntimeAssets []Asset
	RenderedAt    time.Time
	Identity      string

	// CSS and JS remain reserved and unsupported. A source string can never be
	// passed through to the document or sandbox by these fields.
	CSS string
	JS  string
}

type bootstrapJSON struct{ data []byte }

func (b bootstrapJSON) MarshalJSON() ([]byte, error) { return append([]byte(nil), b.data...), nil }

type placementData struct {
	ID         string
	Slot       string
	Operation  string
	FeatureKey string
	SignalID   string
	HTML       template.HTML
}

type documentData struct {
	Locale        string
	ContentPolicy string
	Identity      string
	RenderedAt    string
	HeadContent   template.HTML
	BodyContent   template.HTML
	Styles        template.HTML
	Scripts       template.HTML
	BootstrapJSON bootstrapJSON
	BootstrapID   string
}

func RenderPage(view PageView) ([]byte, error) {
	var buf bytes.Buffer
	if err := RenderPageTo(&buf, view); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderPageTo validates the complete shell and all asset mappings before it
// writes. The only raw feature fragment is ReadyHTML, whose constructor
// performs structural validation; shell text and attribute values are HTML
// escaped while being projected from the validated typed tree.
func RenderPageTo(w io.Writer, view PageView) error {
	data, err := prepareView(view)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, data); err != nil {
		return fmt.Errorf("render page: %w", err)
	}
	if _, err := buf.WriteTo(w); err != nil {
		return fmt.Errorf("write page: %w", err)
	}
	return nil
}

func prepareView(view PageView) (documentData, error) {
	if err := validateEnvelope(view); err != nil {
		return documentData{}, err
	}
	if err := documentshell.Validate(view.Shell); err != nil {
		return documentData{}, fmt.Errorf("%w: shell: %v", ErrInvalidView, err)
	}
	refs, err := documentshell.AssetReferences(view.Shell)
	if err != nil || len(refs) != len(view.ShellAssets) {
		return documentData{}, fmt.Errorf("%w: shell asset mapping is incomplete or has unreferenced files", ErrInvalidView)
	}
	for _, fileID := range refs {
		if _, ok := view.ShellAssets[fileID]; !ok {
			return documentData{}, fmt.Errorf("%w: shell asset %q is unavailable", ErrInvalidView, fileID)
		}
	}

	data := documentData{Locale: view.Locale, ContentPolicy: view.ContentPolicy, Identity: view.Identity, BootstrapID: BootstrapElementID}
	if data.Locale == "" {
		data.Locale = "en"
	}
	if !view.RenderedAt.IsZero() {
		data.RenderedAt = view.RenderedAt.UTC().Format(time.RFC3339)
	}
	if data.HeadContent, err = renderHead(view); err != nil {
		return documentData{}, err
	}

	placements := make(map[string]placementData, len(view.Placements))
	regions := make(map[string]PlacementRegion, len(view.Placements))
	orderedPlacements := make([]placementData, 0, len(view.Placements))
	for index, placement := range view.Placements {
		prepared, region, prepareErr := preparePlacement(placement)
		if prepareErr != nil {
			return documentData{}, fmt.Errorf("%w: placement %d: %v", ErrInvalidView, index, prepareErr)
		}
		if _, duplicate := placements[placement.ID]; duplicate {
			return documentData{}, fmt.Errorf("%w: duplicate placement ID %q", ErrInvalidView, placement.ID)
		}
		placements[placement.ID], regions[placement.ID] = prepared, region
		orderedPlacements = append(orderedPlacements, prepared)
	}
	var body bytes.Buffer
	emitted := make(map[string]bool, len(orderedPlacements))
	if err := renderBodyNodes(&body, view.Shell.Body, view, orderedPlacements, regions, emitted); err != nil {
		return documentData{}, err
	}
	if len(emitted) != len(orderedPlacements) {
		return documentData{}, fmt.Errorf("%w: unrendered placement roots", ErrInvalidView)
	}
	data.BodyContent = template.HTML(body.String())

	var styles, scripts bytes.Buffer
	for index, asset := range view.RuntimeAssets {
		prepared, prepareErr := prepareAsset(asset)
		if prepareErr != nil {
			return documentData{}, fmt.Errorf("%w: runtime asset %d: %v", ErrInvalidView, index, prepareErr)
		}
		prepared.Path = view.ArtifactBase + prepared.Path
		if asset.Kind == AssetStyle {
			writeStylesheet(&styles, prepared.Path, prepared.Integrity)
		} else {
			writeModuleScript(&scripts, prepared.Path, prepared.Integrity)
		}
	}
	data.Styles, data.Scripts = template.HTML(styles.String()), template.HTML(scripts.String())
	bootstrap, err := encodeBootstrap(view.Bootstrap)
	if err != nil {
		return documentData{}, err
	}
	data.BootstrapJSON = bootstrap
	return data, nil
}

func renderHead(view PageView) (template.HTML, error) {
	var out bytes.Buffer
	for _, node := range view.Shell.Head {
		switch node.Kind {
		case documentshell.HeadSEO:
			writeElement(&out, "title", nil, html.EscapeString(view.Title))
			if view.Description != "" {
				writeMeta(&out, "name", "description", view.Description)
			}
			if view.Robots != "" {
				writeMeta(&out, "name", "robots", view.Robots)
			}
			keys := make([]string, 0, len(view.OGMetadata))
			for key := range view.OGMetadata {
				if !seoKeyPattern.MatchString(key) {
					return "", fmt.Errorf("%w: invalid Open Graph property", ErrInvalidView)
				}
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				writeMeta(&out, "property", "og:"+key, view.OGMetadata[key])
			}
		case documentshell.HeadMeta:
			if node.Name != "" {
				writeMeta(&out, "name", node.Name, node.Content)
			} else {
				writeMeta(&out, "property", node.Property, node.Content)
			}
		case documentshell.HeadStylesheet, documentshell.HeadScript, documentshell.HeadIcon:
			asset, err := shellAsset(view, node.FileID, node.Kind)
			if err != nil {
				return "", err
			}
			path := view.ArtifactBase + asset.Path
			switch node.Kind {
			case documentshell.HeadStylesheet:
				writeStylesheet(&out, path, asset.Integrity)
			case documentshell.HeadScript:
				writeModuleScript(&out, path, asset.Integrity)
			case documentshell.HeadIcon:
				fmt.Fprintf(&out, `<link rel="icon" href="%s" integrity="%s" crossorigin="anonymous" title="%s">`, escapeAttr(path), escapeAttr(asset.Integrity), escapeAttr(node.Alt))
			}
		default:
			return "", fmt.Errorf("%w: unsupported head node", ErrInvalidView)
		}
	}
	return template.HTML(out.String()), nil
}

func renderBodyNodes(out *bytes.Buffer, nodes []documentshell.BodyNode, view PageView, placements []placementData, regions map[string]PlacementRegion, emitted map[string]bool) error {
	for _, node := range nodes {
		switch node.Kind {
		case documentshell.BodyText:
			out.WriteString(html.EscapeString(node.Text))
		case documentshell.BodyElement:
			out.WriteByte('<')
			out.WriteString(node.Tag)
			if node.Tag == "main" {
				fmt.Fprintf(out, ` id="%s"`, MainElementID)
			}
			if err := writeAttributes(out, node.Attributes); err != nil {
				return err
			}
			out.WriteByte('>')
			if node.Tag == "br" || node.Tag == "hr" {
				continue
			}
			if err := renderBodyNodes(out, node.Children, view, placements, regions, emitted); err != nil {
				return err
			}
			fmt.Fprintf(out, `</%s>`, node.Tag)
		case documentshell.BodyImage:
			asset, err := shellAsset(view, node.FileID, documentshell.HeadIcon)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(asset.MediaType, "image/") {
				return fmt.Errorf("%w: image node references a non-image file", ErrInvalidView)
			}
			fmt.Fprintf(out, `<img src="%s" alt="%s"`, escapeAttr(view.ArtifactBase+asset.Path), escapeAttr(node.Alt))
			if node.Width != 0 {
				fmt.Fprintf(out, ` width="%d" height="%d"`, node.Width, node.Height)
			}
			out.WriteString(` loading="lazy" decoding="async">`)
		case documentshell.BodyMainPlacements:
			writePlacementsInOrder(out, PlacementRegionMain, placements, regions, emitted)
		case documentshell.BodyOutsidePlacements:
			writePlacementsInOrder(out, PlacementRegionOutside, placements, regions, emitted)
		default:
			return fmt.Errorf("%w: unknown body node kind", ErrInvalidView)
		}
	}
	return nil
}

func writeAttributes(out *bytes.Buffer, attributes map[string]string) error {
	keys := make([]string, 0, len(attributes))
	for key := range attributes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Fprintf(out, ` %s="%s"`, key, escapeAttr(attributes[key]))
	}
	return nil
}

func shellAsset(view PageView, fileID string, kind documentshell.HeadKind) (DocumentAsset, error) {
	asset, ok := view.ShellAssets[fileID]
	if !ok || !validAssetPath(asset.Path) || !integrityPattern.MatchString(asset.Integrity) {
		return DocumentAsset{}, fmt.Errorf("%w: missing or invalid shell asset", ErrInvalidView)
	}
	mediaType, _, err := mime.ParseMediaType(asset.MediaType)
	if err != nil {
		return DocumentAsset{}, fmt.Errorf("%w: invalid shell asset media type", ErrInvalidView)
	}
	valid := false
	switch kind {
	case documentshell.HeadStylesheet:
		valid = mediaType == "text/css"
	case documentshell.HeadScript:
		valid = mediaType == "text/javascript" || mediaType == "application/javascript" || mediaType == "application/ecmascript" || mediaType == "text/ecmascript"
	case documentshell.HeadIcon:
		switch mediaType {
		case "image/jpeg", "image/png", "image/webp", "image/avif", "image/gif":
			valid = true
		}
	}
	if !valid {
		return DocumentAsset{}, fmt.Errorf("%w: shell asset has an incompatible media type", ErrInvalidView)
	}
	asset.MediaType = mediaType
	return asset, nil
}

func writeMeta(out *bytes.Buffer, attribute, name, content string) {
	fmt.Fprintf(out, `<meta %s="%s" content="%s">`, attribute, escapeAttr(name), escapeAttr(content))
}

func writeStylesheet(out *bytes.Buffer, path, integrity string) {
	fmt.Fprintf(out, `<link rel="stylesheet" href="%s" integrity="%s" crossorigin="anonymous">`, escapeAttr(path), escapeAttr(integrity))
}

func writeModuleScript(out *bytes.Buffer, path, integrity string) {
	fmt.Fprintf(out, `<script type="module" src="%s" integrity="%s" crossorigin="anonymous"></script>`, escapeAttr(path), escapeAttr(integrity))
}

func writeElement(out *bytes.Buffer, tag string, attributes map[string]string, content string) {
	fmt.Fprintf(out, `<%s`, tag)
	_ = writeAttributes(out, attributes)
	fmt.Fprintf(out, `>%s</%s>`, content, tag)
}

func writePlacementsInOrder(out *bytes.Buffer, region PlacementRegion, ordered []placementData, regions map[string]PlacementRegion, emitted map[string]bool) {
	for _, placement := range ordered {
		if regions[placement.ID] != region {
			continue
		}
		if emitted[placement.ID] {
			continue
		}
		fmt.Fprintf(out, `<div id="placement-%s" data-placement-id="%s" data-slot="%s" data-lifecycle="%s"`, escapeAttr(placement.ID), escapeAttr(placement.ID), escapeAttr(placement.Slot), escapeAttr(placement.Operation))
		if placement.FeatureKey != "" {
			fmt.Fprintf(out, ` data-feature-key="%s"`, escapeAttr(placement.FeatureKey))
		}
		if placement.SignalID != "" {
			fmt.Fprintf(out, ` data-signal-id="%s"`, escapeAttr(placement.SignalID))
		}
		fmt.Fprintf(out, `>%s</div>`, placement.HTML)
		emitted[placement.ID] = true
	}
}

func escapeAttr(value string) string { return html.EscapeString(value) }

func validateEnvelope(view PageView) error {
	switch view.StatusCode {
	case 200, 404, 500, 503:
	default:
		return fmt.Errorf("%w: unsupported status code %d", ErrInvalidView, view.StatusCode)
	}
	if strings.TrimSpace(view.Title) == "" || len(view.Title) > 1024 || len(view.Description) > 4096 || len(view.Robots) > 256 {
		return fmt.Errorf("%w: invalid page SEO metadata", ErrInvalidView)
	}
	if strings.TrimSpace(view.CSS) != "" || strings.TrimSpace(view.JS) != "" {
		return fmt.Errorf("%w: inline CSS and JS are not accepted", ErrInvalidView)
	}
	if view.StatusCode != 200 && !strings.Contains(strings.ToLower(view.Robots), "noindex") {
		return fmt.Errorf("%w: error statuses require noindex robots", ErrInvalidView)
	}
	if view.StatusCode == 200 {
		if strings.TrimSpace(view.Identity) == "" {
			return fmt.Errorf("%w: document identity is required for status 200", ErrInvalidView)
		}
		if view.RenderedAt.IsZero() && view.ArtifactBase == "" {
			return fmt.Errorf("%w: render time is required for status 200", ErrInvalidView)
		}
	}
	return nil
}

func preparePlacement(placement PlacementView) (placementData, PlacementRegion, error) {
	if !identifierPattern.MatchString(placement.ID) || !slotPattern.MatchString(placement.Slot) || placement.HTML.isEmpty() {
		return placementData{}, "", errors.New("invalid placement ID, slot, or missing ready HTML")
	}
	region := placement.Region
	if region == "" {
		region = PlacementRegionMain
	}
	if region != PlacementRegionMain && region != PlacementRegionOutside {
		return placementData{}, "", fmt.Errorf("invalid region %q", region)
	}
	operation := placement.Lifecycle.Operation
	if operation == "" {
		operation = LifecycleRender
	}
	if operation != LifecycleRender && operation != LifecycleHydrate {
		return placementData{}, "", fmt.Errorf("invalid lifecycle operation %q", operation)
	}
	if key := placement.Lifecycle.FeatureKey; key != "" && !identifierPattern.MatchString(key) {
		return placementData{}, "", fmt.Errorf("invalid feature key %q", key)
	}
	if signal := placement.Lifecycle.SignalID; signal != "" && !identifierPattern.MatchString(signal) {
		return placementData{}, "", fmt.Errorf("invalid signal ID %q", signal)
	}
	return placementData{ID: placement.ID, Slot: placement.Slot, Operation: string(operation), FeatureKey: placement.Lifecycle.FeatureKey, SignalID: placement.Lifecycle.SignalID, HTML: template.HTML(placement.HTML.bytes)}, region, nil
}

func prepareAsset(asset Asset) (assetData, error) {
	if asset.Kind != AssetStyle && asset.Kind != AssetScript {
		return assetData{}, fmt.Errorf("invalid asset kind %q", asset.Kind)
	}
	if !validAssetPath(asset.Path) || !integrityPattern.MatchString(asset.Integrity) {
		return assetData{}, errors.New("invalid asset path or integrity")
	}
	return assetData{Path: asset.Path, Integrity: asset.Integrity}, nil
}

type assetData struct{ Path, Integrity string }

func validAssetPath(value string) bool {
	if value == "" || strings.TrimSpace(value) != value || strings.HasPrefix(value, "/") || strings.HasPrefix(value, ".") || strings.Contains(value, "..") || strings.Contains(value, "//") || strings.ContainsAny(value, ":\\\r\n\t ") {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func encodeBootstrap(value any) (bootstrapJSON, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(true)
	if err := encoder.Encode(value); err != nil {
		return bootstrapJSON{}, fmt.Errorf("%w: bootstrap is not JSON-serializable: %v", ErrInvalidView, err)
	}
	data := bytes.TrimSpace(buf.Bytes())
	if len(data) == 0 || data[0] != '{' {
		return bootstrapJSON{}, fmt.Errorf("%w: bootstrap must be a JSON object", ErrInvalidView)
	}
	return bootstrapJSON{data: data}, nil
}
