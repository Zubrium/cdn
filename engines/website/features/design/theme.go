// Package design validates snapshot themes against pinned feature definitions
// and compiles their CSS for the immutable Website artifact.
package design

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	token "github.com/Zubrium/cdn/pkg/contracts/designtokens"
	"github.com/google/uuid"
)

var (
	cssIdentifier = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	familyName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]{0,79}$`)
	unicodeRange  = regexp.MustCompile(`(?i)^U\+[0-9a-f?]{1,6}(-[0-9a-f]{1,6})?(, *U\+[0-9a-f?]{1,6}(-[0-9a-f]{1,6})?)*$`)
)

type featureDefinition struct {
	name string
	def  token.Definition
}

func canonicalID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed != uuid.Nil && parsed.String() == value
}

// Reconcile carries forward only overrides for still-compatible pinned tokens.
func Reconcile(parent token.Theme, previous, next []token.FeatureToken) token.Theme {
	kinds := make(map[string]string, len(previous))
	for _, feature := range previous {
		kinds[feature.FeatureKey+"/"+feature.Definition.Key] = feature.Definition.Kind
	}
	compatible := make(map[string]bool, len(next))
	for _, feature := range next {
		key := feature.FeatureKey + "/" + feature.Definition.Key
		compatible[key] = kinds[key] == feature.Definition.Kind
	}
	filter := func(values map[string]token.Value) map[string]token.Value {
		retained := make(map[string]token.Value)
		for key, value := range values {
			if compatible[key] {
				retained[key] = value
			}
		}
		return retained
	}
	child := parent
	child.FeatureValues = filter(parent.FeatureValues)
	child.Breakpoints = slices.Clone(parent.Breakpoints)
	for i := range child.Breakpoints {
		child.Breakpoints[i].FeatureValues = filter(parent.Breakpoints[i].FeatureValues)
	}
	return child
}

// CSS emits deterministic declarations. Font URLs address verified sibling
// artifact assets at design/<canonical Core file UUID>.woff2.
func CSS(theme token.Theme, pinned []token.FeatureToken) (string, error) {
	if theme.FormatVersion != 2 || theme.Groups == nil || theme.BaseTokens == nil ||
		theme.FeatureValues == nil || theme.Breakpoints == nil || theme.Fonts == nil {
		return "", fmt.Errorf("incomplete design system v2")
	}
	if theme.BrandLogoMediaID != "" && !canonicalID(theme.BrandLogoMediaID) {
		return "", fmt.Errorf("invalid brand logo file ID")
	}
	var out strings.Builder
	families, err := renderFonts(&out, theme.Fonts)
	if err != nil {
		return "", err
	}
	ids := make(map[string]bool)
	registerID := func(id string) bool {
		if !canonicalID(id) || ids[id] {
			return false
		}
		ids[id] = true
		return true
	}
	groups := make(map[string]bool)
	names := make(map[string]bool)
	for _, group := range theme.Groups {
		name := normalizedName(group.Name)
		if !registerID(group.ID) || !token.ValidName(group.Name) || names[name] {
			return "", fmt.Errorf("invalid or duplicate group %q", group.ID)
		}
		groups[group.ID], names[name] = true, true
	}
	baseKinds := make(map[string]string)
	vars := make(map[string]string)
	for _, base := range theme.BaseTokens {
		name := base.GroupID + "/" + normalizedName(base.Name)
		if !registerID(base.ID) || !groups[base.GroupID] || !token.ValidName(base.Name) || names[name] {
			return "", fmt.Errorf("invalid or duplicate base token %q", base.ID)
		}
		names[name] = true
		baseKinds[base.ID] = base.Kind
		value, err := token.LiteralCSS(base.Kind, base.Value, families)
		if err != nil {
			return "", fmt.Errorf("base token %q: %w", base.ID, err)
		}
		vars["--base-"+base.ID] = value
	}
	features := make(map[string]featureDefinition, len(pinned))
	for _, feature := range pinned {
		def := feature.Definition
		name := "--feature-" + feature.FeatureKey + "-" + def.Key
		key := feature.FeatureKey + "/" + def.Key
		if !cssIdentifier.MatchString(feature.FeatureKey) || !cssIdentifier.MatchString(def.Key) || vars[name] != "" {
			return "", fmt.Errorf("invalid or conflicting CSS name for feature token %q", key)
		}
		value, err := token.LiteralCSS(def.Kind, def.Default, nil)
		if err != nil {
			return "", fmt.Errorf("default for feature token %q: %w", key, err)
		}
		features[key] = featureDefinition{name: name, def: def}
		vars[name] = value
	}
	if err := applyFeatureValues(vars, theme.FeatureValues, features, baseKinds, families); err != nil {
		return "", err
	}
	writeVars(&out, vars)
	breakpoints := slices.Clone(theme.Breakpoints)
	slices.SortFunc(breakpoints, func(a, b token.Breakpoint) int {
		if a.MinWidthPx < b.MinWidthPx {
			return -1
		}
		if a.MinWidthPx > b.MinWidthPx {
			return 1
		}
		return 0
	})
	previousWidth := -1
	for _, breakpoint := range breakpoints {
		if !registerID(breakpoint.ID) || breakpoint.MinWidthPx < 0 || breakpoint.MinWidthPx == previousWidth ||
			!token.ValidName(breakpoint.Name) || breakpoint.BaseValues == nil || breakpoint.FeatureValues == nil {
			return "", fmt.Errorf("invalid or duplicate breakpoint %q", breakpoint.ID)
		}
		previousWidth = breakpoint.MinWidthPx
		vars := make(map[string]string)
		for id, override := range breakpoint.BaseValues {
			value, err := token.LiteralCSS(baseKinds[id], override, families)
			if err != nil {
				return "", fmt.Errorf("breakpoint %q base token %q: %w", breakpoint.ID, id, err)
			}
			vars["--base-"+id] = value
		}
		if err := applyFeatureValues(vars, breakpoint.FeatureValues, features, baseKinds, families); err != nil {
			return "", fmt.Errorf("breakpoint %q: %w", breakpoint.ID, err)
		}
		if len(vars) != 0 {
			fmt.Fprintf(&out, "@media(min-width:%dpx){", breakpoint.MinWidthPx)
			writeVars(&out, vars)
			out.WriteString("}\n")
		}
	}
	return out.String(), nil
}

func normalizedName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func renderFonts(out *strings.Builder, fonts []token.Font) (map[string]bool, error) {
	families := make(map[string]bool)
	faces := make(map[string]bool)
	for _, font := range fonts {
		face := normalizedName(font.Family) + "/" + font.Weight + "/" + font.Style + "/" + strings.ToUpper(font.UnicodeRange)
		family := normalizedName(font.Family)
		if !familyName.MatchString(font.Family) || font.Family != strings.TrimSpace(font.Family) || isSystemFamily(family) ||
			!canonicalID(font.MediaID) || !validWeight(font.Weight) ||
			(font.Style != "normal" && font.Style != "italic") ||
			(font.UnicodeRange != "" && !unicodeRange.MatchString(font.UnicodeRange)) || faces[face] {
			return nil, fmt.Errorf("invalid or duplicate font face %q", font.Family)
		}
		faces[face], families[font.Family] = true, true
		fmt.Fprintf(out, "@font-face{font-family:%q;src:url(\"design/%s.woff2\") format(\"woff2\");font-style:%s;font-weight:%s;",
			font.Family, font.MediaID, font.Style, font.Weight)
		if font.UnicodeRange != "" {
			fmt.Fprintf(out, "unicode-range:%s;", font.UnicodeRange)
		}
		out.WriteString("font-display:swap;}\n")
	}
	return families, nil
}

func isSystemFamily(family string) bool {
	switch family {
	case "system-ui", "serif", "sans-serif", "monospace":
		return true
	}
	return false
}

func validWeight(weight string) bool {
	if weight == "normal" || weight == "bold" {
		return true
	}
	parts := strings.Split(weight, " ")
	if len(parts) > 2 {
		return false
	}
	previous := 0
	for _, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || strconv.Itoa(value) != part || value < 1 || value > 1000 || value < previous {
			return false
		}
		previous = value
	}
	return true
}

func applyFeatureValues(vars map[string]string, overrides map[string]token.Value, features map[string]featureDefinition, baseKinds map[string]string, families map[string]bool) error {
	for key, override := range overrides {
		feature, ok := features[key]
		if !ok {
			return fmt.Errorf("unknown feature token %q", key)
		}
		kind := feature.def.Kind
		if id := override.BaseTokenID; id != "" {
			if baseKinds[id] != kind || override != (token.Value{BaseTokenID: id}) {
				return fmt.Errorf("invalid base reference for feature token %q", key)
			}
			vars[feature.name] = "var(--base-" + id + ")"
			continue
		}
		value, err := token.LiteralCSS(kind, override, families)
		if err != nil {
			return fmt.Errorf("feature token %q: %w", key, err)
		}
		vars[feature.name] = value
	}
	return nil
}

func writeVars(out *strings.Builder, vars map[string]string) {
	if len(vars) == 0 {
		return
	}
	out.WriteString(":root{")
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		fmt.Fprintf(out, "%s:%s;", name, vars[name])
	}
	out.WriteString("}\n")
}
