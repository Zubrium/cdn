package designtokens

import (
	"errors"
)

type Theme struct {
	FormatVersion    int              `json:"formatVersion"`
	Groups           []Group          `json:"groups"`
	BaseTokens       []BaseToken      `json:"baseTokens"`
	FeatureValues    map[string]Value `json:"featureValues"`
	Breakpoints      []Breakpoint     `json:"breakpoints"`
	Fonts            []Font           `json:"fonts"`
	BrandLogoMediaID string           `json:"brandLogoMediaId,omitempty"`
}

type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type BaseToken struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	GroupID string `json:"groupId"`
	Kind    string `json:"kind"`
	Value   Value  `json:"value"`
}

type FeatureToken struct {
	FeatureKey  string     `json:"featureKey"`
	FeatureName string     `json:"featureName"`
	Definition  Definition `json:"definition"`
}

type Breakpoint struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	MinWidthPx    int              `json:"minWidthPx"`
	BaseValues    map[string]Value `json:"baseValues"`
	FeatureValues map[string]Value `json:"featureValues"`
}

type Font struct {
	Family       string `json:"family"`
	MediaID      string `json:"mediaId"`
	Weight       string `json:"weight"`
	Style        string `json:"style"`
	UnicodeRange string `json:"unicodeRange,omitempty"`
}

func EmptyTheme() Theme {
	return Theme{
		FormatVersion: 2, Groups: []Group{}, BaseTokens: []BaseToken{},
		FeatureValues: map[string]Value{}, Breakpoints: []Breakpoint{}, Fonts: []Font{},
	}
}

func (theme *Theme) UnmarshalJSON(data []byte) error {
	type wire Theme
	var value wire
	if err := decodeStrict(data, &value); err != nil {
		return err
	}
	if value.FormatVersion != 2 || value.Groups == nil || value.BaseTokens == nil ||
		value.FeatureValues == nil || value.Breakpoints == nil || value.Fonts == nil {
		return errors.New("design system requires formatVersion 2 and all collections")
	}
	*theme = Theme(value)
	return nil
}
