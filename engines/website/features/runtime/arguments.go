package runtime

import (
	"fmt"
	"math"
	"reflect"
	"unicode/utf8"
)

// ValidateArguments checks literal placement values against the supported
// manifest schema subset. Defaults are annotations and are never applied.
func ValidateArguments(schema map[string]any, values map[string]any) error {
	if schema == nil || values == nil {
		return ErrManifest
	}
	if err := validateArgumentSchema(schema, 0); err != nil {
		return err
	}
	return validateArgumentValue(schema, values, 0)
}

func validateArgumentSchema(schema map[string]any, depth int) error {
	if depth > 64 {
		return ErrManifest
	}
	for key, value := range schema {
		switch key {
		case "type":
			switch value {
			case "object", "array", "string", "integer", "number", "boolean", "null":
			default:
				return fmt.Errorf("%w: argument type", ErrManifest)
			}
		case "properties":
			properties, ok := value.(map[string]any)
			if !ok {
				return ErrManifest
			}
			for _, raw := range properties {
				child, ok := raw.(map[string]any)
				if !ok {
					return ErrManifest
				}
				if err := validateArgumentSchema(child, depth+1); err != nil {
					return err
				}
			}
		case "items":
			child, ok := value.(map[string]any)
			if !ok {
				return ErrManifest
			}
			if err := validateArgumentSchema(child, depth+1); err != nil {
				return err
			}
		case "required":
			list, ok := value.([]any)
			if !ok {
				return ErrManifest
			}
			seen := map[string]bool{}
			for _, item := range list {
				name, ok := item.(string)
				if !ok || seen[name] {
					return ErrManifest
				}
				seen[name] = true
			}
		case "additionalProperties":
			if _, ok := value.(bool); !ok {
				return ErrManifest
			}
		case "enum":
			list, ok := value.([]any)
			if !ok || len(list) == 0 {
				return ErrManifest
			}
		case "minimum", "maximum":
			if _, ok := value.(float64); !ok {
				return ErrManifest
			}
		case "minLength", "maxLength", "minItems", "maxItems":
			n, ok := value.(float64)
			if !ok || n < 0 || n != math.Trunc(n) {
				return ErrManifest
			}
		case "title", "description", "format", "default", "x-media", "x-editor-managed-by-content", "x-editor-managed-by-site", "x-engine-record-id":
			// Annotations are interpreted by their respective editor or media capability.
		default:
			return fmt.Errorf("%w: unsupported argument keyword %q", ErrManifest, key)
		}
	}
	return nil
}

func validateArgumentValue(schema map[string]any, value any, depth int) error {
	if depth > 64 {
		return ErrManifest
	}
	invalid := func() error { return fmt.Errorf("%w: argument value", ErrManifest) }
	switch schema["type"] {
	case "object":
		if _, ok := value.(map[string]any); !ok {
			return invalid()
		}
	case "array":
		if _, ok := value.([]any); !ok {
			return invalid()
		}
	case "string":
		if _, ok := value.(string); !ok {
			return invalid()
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return invalid()
		}
	case "null":
		if value != nil {
			return invalid()
		}
	case "number", "integer":
		n, ok := value.(float64)
		if !ok || math.IsInf(n, 0) || math.IsNaN(n) || schema["type"] == "integer" && n != math.Trunc(n) {
			return invalid()
		}
	}
	if choices, ok := schema["enum"].([]any); ok {
		found := false
		for _, choice := range choices {
			if reflect.DeepEqual(choice, value) {
				found = true
				break
			}
		}
		if !found {
			return invalid()
		}
	}
	if obj, ok := value.(map[string]any); ok {
		properties, _ := schema["properties"].(map[string]any)
		if required, ok := schema["required"].([]any); ok {
			for _, raw := range required {
				if _, exists := obj[raw.(string)]; !exists {
					return invalid()
				}
			}
		}
		for key, child := range obj {
			if raw, exists := properties[key]; exists {
				if err := validateArgumentValue(raw.(map[string]any), child, depth+1); err != nil {
					return err
				}
			} else if allowed, ok := schema["additionalProperties"].(bool); ok && !allowed {
				return invalid()
			}
		}
	}
	if arr, ok := value.([]any); ok {
		if !argumentLengthValid(len(arr), schema["minItems"], schema["maxItems"]) {
			return invalid()
		}
		if child, ok := schema["items"].(map[string]any); ok {
			for _, item := range arr {
				if err := validateArgumentValue(child, item, depth+1); err != nil {
					return err
				}
			}
		}
	}
	if str, ok := value.(string); ok && !argumentLengthValid(utf8.RuneCountInString(str), schema["minLength"], schema["maxLength"]) {
		return invalid()
	}
	if n, ok := value.(float64); ok {
		if min, ok := schema["minimum"].(float64); ok && n < min {
			return invalid()
		}
		if max, ok := schema["maximum"].(float64); ok && n > max {
			return invalid()
		}
	}
	return nil
}

func argumentLengthValid(length int, min, max any) bool {
	if n, ok := min.(float64); ok && float64(length) < n {
		return false
	}
	if n, ok := max.(float64); ok && float64(length) > n {
		return false
	}
	return true
}
