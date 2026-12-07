// Package documentshell defines the bounded, visual document tree used by
// Website builds. It intentionally has no representation for source HTML,
// scripts, CSS, arbitrary URLs, or executable template expressions.
package documentshell

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	FormatVersion   = 1
	MaxPayloadBytes = 64 << 10
	MaxDepth        = 32
	MaxNodes        = 512
	MaxHeadNodes    = 64
)

var (
	ErrInvalid = errors.New("invalid site document shell")

	identifierRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,127}$`)
	classRE      = regexp.MustCompile(`^[A-Za-z0-9 _-]{1,512}$`)
	metaNameRE   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,63}$`)
	metaPropRE   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,127}$`)
	assetIDRE    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	ariaAttrRE   = regexp.MustCompile(`^aria-[a-z][a-z0-9-]{0,63}$`)
	siteDataRE   = regexp.MustCompile(`^data-site-[a-z][a-z0-9-]{0,63}$`)
)

type HeadKind string

const (
	HeadSEO        HeadKind = "seo"
	HeadMeta       HeadKind = "meta"
	HeadStylesheet HeadKind = "stylesheet"
	HeadScript     HeadKind = "script"
	HeadIcon       HeadKind = "icon"
)

type BodyKind string

const (
	BodyElement           BodyKind = "element"
	BodyText              BodyKind = "text"
	BodyImage             BodyKind = "image"
	BodyMainPlacements    BodyKind = "main_placements"
	BodyOutsidePlacements BodyKind = "outside_placements"
)

// DocumentShell is a serializable tree, not an HTML string. Revision metadata
// is stored beside the config by Website and is deliberately excluded here so
// equal content always has the same digest.
type DocumentShell struct {
	FormatVersion int        `json:"format_version"`
	Head          []HeadNode `json:"head"`
	Body          []BodyNode `json:"body"`
}

type HeadNode struct {
	Kind     HeadKind `json:"kind"`
	Name     string   `json:"name,omitempty"`
	Property string   `json:"property,omitempty"`
	Content  string   `json:"content,omitempty"`
	FileID   string   `json:"file_id,omitempty"`
	Alt      string   `json:"alt,omitempty"`
}

type BodyNode struct {
	Kind       BodyKind          `json:"kind"`
	Tag        string            `json:"tag,omitempty"`
	Text       string            `json:"text,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Children   []BodyNode        `json:"children,omitempty"`
	FileID     string            `json:"file_id,omitempty"`
	Alt        string            `json:"alt,omitempty"`
	Width      int               `json:"width,omitempty"`
	Height     int               `json:"height,omitempty"`
}

// AssetUsage describes the permitted role of one immutable Core file.
// Multiple roles are possible in the tree; consumers must ensure its MIME
// type satisfies every role before copying the bytes into an artifact.
type AssetUsage struct {
	Stylesheet bool
	Script     bool
	Image      bool
}

// Standard returns the explicit revision-0 layout corresponding to the
// renderer's built-in document structure. Website owns the revision number.
func Standard() DocumentShell {
	return DocumentShell{
		FormatVersion: FormatVersion,
		Head:          []HeadNode{{Kind: HeadSEO}},
		Body: []BodyNode{
			{Kind: BodyElement, Tag: "main", Children: []BodyNode{{Kind: BodyMainPlacements}}},
			{Kind: BodyOutsidePlacements},
		},
	}
}

// Digest hashes the canonical JSON representation after validation.
func Digest(shell DocumentShell) (string, error) {
	if err := Validate(shell); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(shell)
	if err != nil {
		return "", fmt.Errorf("%w: encode: %v", ErrInvalid, err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// AssetReferences returns each immutable Core file referenced by the shell in
// deterministic first-use order. The caller still verifies authorization,
// MIME type, size, and bytes through Core.
func AssetReferences(shell DocumentShell) ([]string, error) {
	if err := Validate(shell); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	refs := make([]string, 0)
	add := func(id string) {
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		refs = append(refs, id)
	}
	for _, node := range shell.Head {
		if node.Kind == HeadStylesheet || node.Kind == HeadScript || node.Kind == HeadIcon {
			add(node.FileID)
		}
	}
	var walk func([]BodyNode)
	walk = func(nodes []BodyNode) {
		for _, node := range nodes {
			if node.Kind == BodyImage {
				add(node.FileID)
			}
			walk(node.Children)
		}
	}
	walk(shell.Body)
	return refs, nil
}

func AssetUsages(shell DocumentShell) (map[string]AssetUsage, error) {
	if err := Validate(shell); err != nil {
		return nil, err
	}
	usages := make(map[string]AssetUsage)
	for _, node := range shell.Head {
		usage := usages[node.FileID]
		switch node.Kind {
		case HeadStylesheet:
			usage.Stylesheet = true
		case HeadScript:
			usage.Script = true
		case HeadIcon:
			usage.Image = true
		default:
			continue
		}
		usages[node.FileID] = usage
	}
	var walk func([]BodyNode)
	walk = func(nodes []BodyNode) {
		for _, node := range nodes {
			if node.Kind == BodyImage {
				usage := usages[node.FileID]
				usage.Image = true
				usages[node.FileID] = usage
			}
			walk(node.Children)
		}
	}
	walk(shell.Body)
	return usages, nil
}

func Validate(shell DocumentShell) error {
	if shell.FormatVersion != FormatVersion || len(shell.Head) == 0 || len(shell.Head) > MaxHeadNodes || len(shell.Body) == 0 {
		return invalid("format or top-level size")
	}
	encoded, err := json.Marshal(shell)
	if err != nil || len(encoded) > MaxPayloadBytes {
		return invalid("size limit")
	}
	seoCount := 0
	seenHead := make(map[string]struct{}, len(shell.Head))
	for index, node := range shell.Head {
		if err := validateHeadNode(node); err != nil {
			return fmt.Errorf("%w: head node %d: %v", ErrInvalid, index, err)
		}
		if node.Kind == HeadSEO {
			seoCount++
		}
		if node.Kind == HeadMeta {
			key := strings.ToLower(node.Name + "|" + node.Property)
			if _, duplicate := seenHead[key]; duplicate {
				return invalid("duplicate head metadata")
			}
			seenHead[key] = struct{}{}
		}
	}
	if seoCount != 1 {
		return invalid("exactly one seo marker is required")
	}
	state := treeState{ids: make(map[string]struct{}), elements: make(map[string]int)}
	if err := state.walk(shell.Body, 1, false); err != nil {
		return err
	}
	if state.nodes > MaxNodes {
		return invalid("node limit")
	}
	if state.elements["main"] != 1 || state.mainPlacements != 1 || state.outsidePlacements != 1 {
		return invalid("exactly one main element and one main/outside placement marker are required")
	}
	if !state.mainMarkerInsideMain || state.outsideMarkerInsideMain {
		return invalid("placement markers are in the wrong region")
	}
	return nil
}

type treeState struct {
	nodes                   int
	mainPlacements          int
	outsidePlacements       int
	mainMarkerInsideMain    bool
	outsideMarkerInsideMain bool
	ids                     map[string]struct{}
	elements                map[string]int
}

func (s *treeState) walk(nodes []BodyNode, depth int, insideMain bool) error {
	if depth > MaxDepth {
		return invalid("depth limit")
	}
	for index, node := range nodes {
		s.nodes++
		if s.nodes > MaxNodes {
			return invalid("node limit")
		}
		if err := validateBodyNode(node); err != nil {
			return fmt.Errorf("%w: body node %d: %v", ErrInvalid, index, err)
		}
		switch node.Kind {
		case BodyMainPlacements:
			s.mainPlacements++
			s.mainMarkerInsideMain = insideMain
		case BodyOutsidePlacements:
			s.outsidePlacements++
			s.outsideMarkerInsideMain = insideMain
		case BodyElement:
			s.elements[node.Tag]++
			if id := node.Attributes["id"]; id != "" {
				if _, duplicate := s.ids[id]; duplicate {
					return invalid("duplicate id")
				}
				s.ids[id] = struct{}{}
			}
			if err := s.walk(node.Children, depth+1, insideMain || node.Tag == "main"); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateHeadNode(node HeadNode) error {
	switch node.Kind {
	case HeadSEO:
		if node.Name != "" || node.Property != "" || node.Content != "" || node.FileID != "" || node.Alt != "" {
			return errors.New("seo marker has extra fields")
		}
	case HeadMeta:
		if (node.Name == "") == (node.Property == "") || node.FileID != "" || node.Alt != "" || node.Content == "" || !validText(node.Content, 2048) {
			return errors.New("invalid meta entry")
		}
		if node.Name != "" {
			if !metaNameRE.MatchString(node.Name) || isReservedMetaName(strings.ToLower(node.Name)) {
				return errors.New("invalid or system-owned meta name")
			}
		} else if !metaPropRE.MatchString(node.Property) || isReservedMetaProperty(strings.ToLower(node.Property)) {
			return errors.New("invalid or page-owned meta property")
		}
	case HeadStylesheet, HeadScript:
		if !validAssetID(node.FileID) || node.Name != "" || node.Property != "" || node.Content != "" || node.Alt != "" {
			return errors.New("asset entry requires one Core file ID")
		}
	case HeadIcon:
		if !validAssetID(node.FileID) || !validText(node.Alt, 512) || node.Name != "" || node.Property != "" || node.Content != "" {
			return errors.New("icon entry requires a Core file ID and alternative text")
		}
	default:
		return errors.New("unknown head node kind")
	}
	return nil
}

func validateBodyNode(node BodyNode) error {
	switch node.Kind {
	case BodyText:
		if node.Text == "" || node.Tag != "" || len(node.Attributes) != 0 || len(node.Children) != 0 || node.FileID != "" || node.Alt != "" || node.Width != 0 || node.Height != 0 || !validText(node.Text, MaxPayloadBytes) {
			return errors.New("invalid text node")
		}
	case BodyElement:
		if !safeElements[node.Tag] || node.Text != "" || node.FileID != "" || node.Alt != "" || node.Width != 0 || node.Height != 0 || (voidElements[node.Tag] && len(node.Children) != 0) {
			return errors.New("invalid or executable element")
		}
		if node.Tag == "main" && node.Attributes["id"] != "" {
			return errors.New("main identity is system-owned")
		}
		if err := validateAttributes(node.Tag, node.Attributes); err != nil {
			return err
		}
	case BodyImage:
		if !validAssetID(node.FileID) || !validText(node.Alt, 1024) || node.Tag != "" || node.Text != "" || len(node.Attributes) != 0 || len(node.Children) != 0 || node.Width < 0 || node.Width > 10000 || node.Height < 0 || node.Height > 10000 || ((node.Width == 0) != (node.Height == 0)) {
			return errors.New("invalid image node")
		}
	case BodyMainPlacements, BodyOutsidePlacements:
		if node.Tag != "" || node.Text != "" || len(node.Attributes) != 0 || len(node.Children) != 0 || node.FileID != "" || node.Alt != "" || node.Width != 0 || node.Height != 0 {
			return errors.New("placement marker has extra fields")
		}
	default:
		return errors.New("unknown body node kind")
	}
	return nil
}

var safeElements = map[string]bool{
	"a": true, "abbr": true, "address": true, "article": true, "aside": true, "b": true, "blockquote": true,
	"br": true, "caption": true, "cite": true, "code": true, "dd": true, "del": true, "details": true,
	"div": true, "dl": true, "dt": true, "em": true, "figcaption": true, "figure": true, "footer": true,
	"header": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"hr": true, "i": true, "kbd": true, "li": true, "main": true, "mark": true, "nav": true,
	"ol": true, "p": true, "pre": true, "q": true, "s": true, "section": true, "small": true,
	"span": true, "strong": true, "sub": true, "summary": true, "sup": true, "table": true,
	"tbody": true, "td": true, "th": true, "thead": true, "time": true, "tr": true, "u": true, "ul": true,
}

var voidElements = map[string]bool{"br": true, "hr": true}

func validateAttributes(tag string, attributes map[string]string) error {
	if len(attributes) > 24 {
		return errors.New("too many attributes")
	}
	keys := make([]string, 0, len(attributes))
	for key := range attributes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := attributes[key]
		allowed := key == "id" || key == "class" || key == "title" || key == "role" || key == "lang" || key == "dir" || key == "hidden" || key == "tabindex" || ariaAttrRE.MatchString(key) || siteDataRE.MatchString(key)
		if key == "id" && !identifierRE.MatchString(value) {
			return errors.New("invalid id value")
		}
		if tag == "a" && key == "href" {
			allowed = true
		}
		if tag == "time" && key == "datetime" {
			allowed = true
		}
		if tag == "ol" && key == "start" {
			allowed = true
		}
		if (tag == "td" || tag == "th") && (key == "colspan" || key == "rowspan") {
			allowed = true
		}
		if tag == "th" && key == "scope" {
			allowed = true
		}
		if !allowed || len(value) > 2048 || !validText(value, 2048) || isReservedAttribute(key) {
			return fmt.Errorf("invalid or reserved attribute %q", key)
		}
		switch key {
		case "class":
			if !classRE.MatchString(value) {
				return errors.New("invalid class value")
			}
		case "dir":
			if value != "ltr" && value != "rtl" && value != "auto" {
				return errors.New("invalid dir value")
			}
		case "hidden":
			if value != "" && value != "hidden" {
				return errors.New("invalid hidden value")
			}
		case "tabindex":
			if value != "0" && value != "-1" {
				return errors.New("invalid tabindex value")
			}
		case "href":
			if !safeHref(value) {
				return errors.New("unsafe href")
			}
		case "colspan", "rowspan", "start":
			if !positiveInteger(value) {
				return fmt.Errorf("invalid %s value", key)
			}
		case "scope":
			if value != "row" && value != "col" && value != "rowgroup" && value != "colgroup" {
				return errors.New("invalid table scope")
			}
		}
	}
	return nil
}

func safeHref(value string) bool {
	if value == "" || strings.TrimSpace(value) != value || strings.HasPrefix(value, "//") || strings.ContainsAny(value, "\\\r\n\t") {
		return false
	}
	if strings.HasPrefix(value, "#") {
		return len(value) > 1 && !strings.ContainsAny(value[1:], " <>\"'")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil {
		return false
	}
	return parsed.Path != "" && !strings.HasPrefix(parsed.Path, "//")
}

func positiveInteger(value string) bool {
	if value == "" || len(value) > 5 {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return value != "0"
}

func validAssetID(value string) bool { return assetIDRE.MatchString(value) }

func validText(value string, max int) bool {
	if len(value) > max || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r == 0 || (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			return false
		}
	}
	return true
}

func isReservedMetaName(value string) bool {
	switch value {
	case "charset", "viewport", "description", "robots", "content-security-policy", "refresh":
		return true
	default:
		return false
	}
}

func isReservedMetaProperty(value string) bool {
	return strings.HasPrefix(value, "og:") || strings.HasPrefix(value, "twitter:") || value == "csp"
}

func isReservedAttribute(value string) bool {
	if value == "style" || strings.HasPrefix(strings.ToLower(value), "on") || strings.HasPrefix(value, "data-placement") || strings.HasPrefix(value, "data-lifecycle") || strings.HasPrefix(value, "data-feature") || strings.HasPrefix(value, "data-signal") {
		return true
	}
	return false
}

func invalid(message string) error { return fmt.Errorf("%w: %s", ErrInvalid, message) }
