package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
)

type mediaVariantRegistrar func(string, mediaprofile.Profile) (map[string]string, error)

func projectMediaArguments(values map[string]any, schema map[string]any, register mediaVariantRegistrar) (map[string]any, map[string]map[string]string, error) {
	variants := make(map[string]map[string]string)
	if values == nil || schema == nil {
		return nil, nil, errors.New("missing media arguments")
	}
	projected, err := walkArgumentMedia(values, schema, "", register, variants)
	if err != nil {
		return nil, nil, err
	}
	result, ok := projected.(map[string]any)
	if !ok {
		return nil, nil, errors.New("invalid media arguments")
	}
	return result, variants, nil
}

func walkArgumentMedia(value any, schema map[string]any, path string, register mediaVariantRegistrar, variants map[string]map[string]string) (any, error) {
	if rawProfile, declared := schema["x-media"]; declared {
		if schema["type"] != "string" || schema["format"] != "media" {
			return nil, errors.New("media argument declaration is invalid")
		}
		profile, err := decodeMediaProfile(rawProfile)
		if err != nil {
			return nil, err
		}
		if value == nil || value == "" {
			return value, nil
		}
		primary, outputs, err := registeredMediaValue(value, profile, register)
		if err != nil {
			return nil, err
		}
		if err := mergeMediaVariants(variants, primary, outputs); err != nil {
			return nil, err
		}
		return primary, nil
	}
	switch schema["type"] {
	case "object":
		object, ok := value.(map[string]any)
		if !ok {
			return value, nil
		}
		properties, _ := schema["properties"].(map[string]any)
		for key, rawChild := range properties {
			child, ok := rawChild.(map[string]any)
			if !ok {
				return nil, errors.New("invalid media argument schema")
			}
			childValue, present := object[key]
			if !present {
				continue
			}
			childPath := appendJSONPointer(path, key)
			projected, err := walkArgumentMedia(childValue, child, childPath, register, variants)
			if err != nil {
				return nil, err
			}
			object[key] = projected
		}
	case "array":
		array, ok := value.([]any)
		if !ok {
			return value, nil
		}
		child, ok := schema["items"].(map[string]any)
		if !ok {
			return nil, errors.New("invalid media array schema")
		}
		for index := range array {
			projected, err := walkArgumentMedia(array[index], child, path, register, variants)
			if err != nil {
				return nil, err
			}
			array[index] = projected
		}
	}
	return value, nil
}

func projectMediaDataInputs(content map[string]any, inputs []json.RawMessage, register mediaVariantRegistrar) (map[string]any, map[string]map[string]string, error) {
	variants := make(map[string]map[string]string)
	if content == nil {
		return nil, nil, errors.New("missing projected content")
	}
	for _, raw := range inputs {
		var input struct {
			Key     string         `json:"key"`
			Kind    string         `json:"kind"`
			Profile map[string]any `json:"profile"`
			Fields  []struct {
				Path    string         `json:"path"`
				Type    string         `json:"type"`
				Profile map[string]any `json:"profile"`
			} `json:"fields"`
		}
		if json.Unmarshal(raw, &input) != nil || input.Key == "" {
			return nil, nil, errors.New("invalid data input")
		}
		value, present := content[input.Key]
		if !present || value == nil {
			continue
		}
		if len(input.Profile) != 0 {
			if input.Kind != "scalar" {
				return nil, nil, errors.New("media profile requires a scalar data input")
			}
			profile, err := decodeMediaProfile(input.Profile)
			if err != nil {
				return nil, nil, err
			}
			primary, output, err := registeredMediaValue(value, profile, register)
			if err != nil {
				return nil, nil, err
			}
			content[input.Key] = primary
			if err := mergeMediaVariants(variants, primary, output); err != nil {
				return nil, nil, err
			}
		}
		for _, field := range input.Fields {
			if len(field.Profile) == 0 {
				continue
			}
			profile, err := decodeMediaProfile(field.Profile)
			if err != nil {
				return nil, nil, err
			}
			segments, valid := featureruntime.DataInputPathSegments(field.Path)
			if !valid {
				return nil, nil, errors.New("invalid data input media path")
			}
			if input.Kind == "collection" {
				rows, ok := value.([]any)
				if !ok {
					return nil, nil, errors.New("invalid projected collection")
				}
				for index := range rows {
					row, ok := rows[index].(map[string]any)
					if !ok {
						return nil, nil, errors.New("invalid projected record")
					}
					if err := projectContentPath(row, segments, profile, register, variants); err != nil {
						return nil, nil, err
					}
				}
				continue
			}
			row, ok := value.(map[string]any)
			if !ok {
				return nil, nil, errors.New("invalid projected record")
			}
			if err := projectContentPath(row, segments, profile, register, variants); err != nil {
				return nil, nil, err
			}
		}
	}
	return content, variants, nil
}

func projectContentPath(object map[string]any, path []string, profile mediaprofile.Profile, register mediaVariantRegistrar, variants map[string]map[string]string) error {
	if len(path) == 0 {
		return errors.New("empty media input path")
	}
	current := object
	for _, segment := range path[:len(path)-1] {
		value, present := current[segment]
		if !present || value == nil {
			return nil
		}
		nested, ok := value.(map[string]any)
		if !ok {
			return errors.New("invalid nested projected record")
		}
		current = nested
	}
	key := path[len(path)-1]
	value, present := current[key]
	if !present || value == nil {
		return nil
	}
	primary, outputs, err := registeredMediaValue(value, profile, register)
	if err != nil {
		return err
	}
	current[key] = primary
	return mergeMediaVariants(variants, primary, outputs)
}

func registeredMediaValue(value any, profile mediaprofile.Profile, register mediaVariantRegistrar) (string, map[string]string, error) {
	sourceID, ok := value.(string)
	if !ok || sourceID == "" || strings.ContainsAny(sourceID, "\x00\r\n") {
		return "", nil, fmt.Errorf("invalid media value")
	}
	if register == nil {
		return "", nil, errors.New("media preparation is unavailable")
	}
	outputs, err := register(sourceID, profile)
	if err != nil {
		return "", nil, err
	}
	names := mediaprofile.Outputs(profile)
	if len(outputs) != len(names) {
		return "", nil, errors.New("incomplete media output set")
	}
	for _, name := range names {
		if outputs[name] == "" {
			return "", nil, errors.New("incomplete media output set")
		}
	}
	for name := range outputs {
		found := false
		for _, expected := range names {
			if name == expected {
				found = true
				break
			}
		}
		if !found {
			return "", nil, errors.New("unexpected media output")
		}
	}
	primary := outputs[names[0]]
	return primary, outputs, nil
}

func decodeMediaProfile(raw any) (mediaprofile.Profile, error) {
	if wrapper, ok := raw.(map[string]any); ok {
		if declaration, exists := wrapper["x-media"]; exists {
			if len(wrapper) != 1 {
				return mediaprofile.Profile{}, errors.New("invalid x-media declaration")
			}
			raw = declaration
		} else if _, profileFields := wrapper["accept"]; !profileFields {
			return mediaprofile.Profile{}, errors.New("invalid x-media declaration")
		}
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return mediaprofile.Profile{}, err
	}
	profile, err := mediaprofile.ValidateProfile(encoded)
	if err != nil {
		return mediaprofile.Profile{}, err
	}
	return profile, nil
}

func mergeMediaVariants(all map[string]map[string]string, primary string, outputs map[string]string) error {
	if primary == "" || len(outputs) == 0 {
		return errors.New("invalid media variant table")
	}
	if previous, exists := all[primary]; exists {
		if len(previous) != len(outputs) {
			return errors.New("conflicting media variant table")
		}
		for name, url := range outputs {
			if previous[name] != url {
				return errors.New("conflicting media variant table")
			}
		}
		return nil
	}
	all[primary] = outputs
	return nil
}

func appendJSONPointer(path, segment string) string {
	segment = strings.ReplaceAll(strings.ReplaceAll(segment, "~", "~0"), "/", "~1")
	return path + "/" + segment
}
