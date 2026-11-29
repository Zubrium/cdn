// Package designtokens defines structured values shared by Website and Archive.
package designtokens

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Color struct {
	Hex     string  `json:"hex"`
	Opacity float64 `json:"opacity"`
}

type Shadow struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Blur   float64 `json:"blur"`
	Spread float64 `json:"spread"`
	Color  Color   `json:"color"`
	Inset  bool    `json:"inset"`
}

func (color *Color) UnmarshalJSON(data []byte) error {
	var value struct {
		Hex     string   `json:"hex"`
		Opacity *float64 `json:"opacity"`
	}
	if err := decodeStrict(data, &value); err != nil {
		return err
	}
	if value.Opacity == nil {
		return errors.New("color opacity is required")
	}
	*color = Color{Hex: value.Hex, Opacity: *value.Opacity}
	return nil
}

func (shadow *Shadow) UnmarshalJSON(data []byte) error {
	var value struct {
		X      *float64 `json:"x"`
		Y      *float64 `json:"y"`
		Blur   *float64 `json:"blur"`
		Spread *float64 `json:"spread"`
		Color  *Color   `json:"color"`
		Inset  *bool    `json:"inset"`
	}
	if err := decodeStrict(data, &value); err != nil {
		return err
	}
	if value.X == nil || value.Y == nil || value.Blur == nil || value.Spread == nil || value.Color == nil || value.Inset == nil {
		return errors.New("shadow requires x, y, blur, spread, color and inset")
	}
	*shadow = Shadow{X: *value.X, Y: *value.Y, Blur: *value.Blur, Spread: *value.Spread, Color: *value.Color, Inset: *value.Inset}
	return nil
}

type Value struct {
	Number      *float64 `json:"number,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	Color       *Color   `json:"color,omitempty"`
	Font        string   `json:"font,omitempty"`
	Shadow      *Shadow  `json:"shadow,omitempty"`
	BaseTokenID string   `json:"baseTokenId,omitempty"`
}

type Definition struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Group   string `json:"group"`
	Kind    string `json:"kind"`
	Default Value  `json:"default"`
}

type Definitions []Definition

var (
	tokenKey   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,79}$`)
	colorHex   = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	fontFamily = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]{0,79}$`)
)

func (definitions *Definitions) UnmarshalJSON(data []byte) error {
	var values []Definition
	if err := decodeStrict(data, &values); err != nil {
		return err
	}
	if values == nil {
		return errors.New("design tokens must be an array")
	}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if !tokenKey.MatchString(value.Key) || seen[value.Key] || !ValidName(value.Label) || !ValidName(value.Group) {
			return fmt.Errorf("invalid or duplicate design token %q", value.Key)
		}
		seen[value.Key] = true
		if _, err := LiteralCSS(value.Kind, value.Default, nil); err != nil {
			return fmt.Errorf("design token %q: %w", value.Key, err)
		}
	}
	*definitions = values
	return nil
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func ValidName(value string) bool {
	return strings.TrimSpace(value) != "" && utf8.RuneCountInString(value) <= 160
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func cssNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func colorCSS(value Color) (string, bool) {
	if !colorHex.MatchString(value.Hex) || !finite(value.Opacity) || value.Opacity < 0 || value.Opacity > 100 {
		return "", false
	}
	rgb, _ := strconv.ParseUint(value.Hex[1:], 16, 32)
	return fmt.Sprintf("rgb(%d %d %d / %s%%)", rgb>>16, (rgb>>8)&255, rgb&255, cssNumber(value.Opacity)), true
}

// LiteralCSS validates one structured value and serializes its allowed CSS
// syntax. Manifest defaults pass no uploaded font families.
func LiteralCSS(kind string, value Value, fonts map[string]bool) (string, error) {
	if value.BaseTokenID != "" || value.Unit != "" && kind != "length" {
		return "", errors.New("invalid literal token value")
	}
	fields := 0
	for _, populated := range []bool{value.Number != nil, value.Color != nil, value.Font != "", value.Shadow != nil} {
		if populated {
			fields++
		}
	}
	if fields != 1 {
		return "", errors.New("design token requires exactly one typed value")
	}
	switch kind {
	case "color":
		if value.Color != nil {
			if result, ok := colorCSS(*value.Color); ok {
				return result, nil
			}
		}
	case "length", "number":
		if value.Number != nil && finite(*value.Number) {
			if kind == "number" {
				return cssNumber(*value.Number), nil
			}
			switch value.Unit {
			case "px", "rem", "em", "%", "vw", "vh", "svh", "ch":
				return cssNumber(*value.Number) + value.Unit, nil
			}
		}
	case "font":
		switch value.Font {
		case "system-ui", "serif", "sans-serif", "monospace":
			return value.Font, nil
		default:
			if fonts[value.Font] && fontFamily.MatchString(value.Font) {
				return strconv.Quote(value.Font), nil
			}
		}
	case "shadow":
		if s := value.Shadow; s != nil && finite(s.X) && finite(s.Y) && finite(s.Blur) && s.Blur >= 0 && finite(s.Spread) {
			if color, ok := colorCSS(s.Color); ok {
				prefix := ""
				if s.Inset {
					prefix = "inset "
				}
				return fmt.Sprintf("%s%spx %spx %spx %spx %s", prefix, cssNumber(s.X), cssNumber(s.Y), cssNumber(s.Blur), cssNumber(s.Spread), color), nil
			}
		}
	}
	return "", fmt.Errorf("invalid structured %s token value", kind)
}
