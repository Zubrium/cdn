package application

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
)

const (
	maxPageCustomFields       = 128
	maxPageCustomFieldOptions = 128
)

var pageCustomFieldKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func emptyPageCustomFields() *websiteapi.PageCustomFields {
	return &websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{}, Values: map[string]json.RawMessage{}}
}

func canonicalPageCustomFields(input websiteapi.PageCustomFields) (websiteapi.PageCustomFields, error) {
	if input.Schema == nil || input.Values == nil || len(input.Schema) > maxPageCustomFields || len(input.Values) > maxPageCustomFields {
		return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
	}
	canonical := websiteapi.PageCustomFields{
		Schema: make([]websiteapi.PageCustomField, len(input.Schema)),
		Values: make(map[string]json.RawMessage, len(input.Values)),
	}
	seenKeys := make(map[string]struct{}, len(input.Schema))
	knownKeys := make(map[string]websiteapi.PageCustomField, len(input.Schema))
	for index, field := range input.Schema {
		if !pageCustomFieldKeyPattern.MatchString(field.Key) || !validSnapshotName(field.Label) {
			return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
		}
		if _, exists := seenKeys[field.Key]; exists {
			return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
		}
		seenKeys[field.Key] = struct{}{}
		if field.Options != nil {
			options := append([]websiteapi.PageCustomFieldOption(nil), (*field.Options)...)
			field.Options = &options
		}
		switch field.Type {
		case "text", "textarea", "number", "boolean", "url":
			if field.Options != nil {
				return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
			}
		case "select":
			if field.Options == nil || len(*field.Options) == 0 || len(*field.Options) > maxPageCustomFieldOptions {
				return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
			}
			seenOptions := make(map[string]struct{}, len(*field.Options))
			for _, option := range *field.Options {
				if !templateSlotIDPattern.MatchString(option.Value) || !validSnapshotName(option.Label) {
					return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
				}
				if _, exists := seenOptions[option.Value]; exists {
					return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
				}
				seenOptions[option.Value] = struct{}{}
			}
		default:
			return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
		}
		canonical.Schema[index] = field
		knownKeys[field.Key] = field
	}

	for key, raw := range input.Values {
		field, exists := knownKeys[key]
		if !exists || len(raw) == 0 || !validPageCustomFieldValue(field, raw) {
			return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
		}
		canonical.Values[key] = append(json.RawMessage(nil), raw...)
	}
	for _, field := range canonical.Schema {
		if field.Required {
			value, exists := canonical.Values[field.Key]
			if !exists || emptyCustomFieldValue(value) {
				return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
			}
		}
	}
	return canonical, nil
}

func validPageCustomFieldValue(field websiteapi.PageCustomField, raw json.RawMessage) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF {
		return false
	}
	switch field.Type {
	case "text", "textarea":
		_, ok := value.(string)
		return ok
	case "number":
		number, ok := value.(json.Number)
		if !ok {
			return false
		}
		parsed, err := strconv.ParseFloat(number.String(), 64)
		return err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0)
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "select":
		selected, ok := value.(string)
		if !ok {
			return false
		}
		for _, option := range derefPageCustomFieldOptions(field.Options) {
			if option.Value == selected {
				return true
			}
		}
		return false
	case "url":
		value, ok := value.(string)
		if !ok {
			return false
		}
		if value == "" {
			return true
		}
		parsed, err := url.Parse(value)
		return err == nil && parsed.IsAbs() && parsed.Hostname() != "" && parsed.User == nil &&
			(strings.EqualFold(parsed.Scheme, "http") || strings.EqualFold(parsed.Scheme, "https"))
	default:
		return false
	}
}

func derefPageCustomFieldOptions(options *[]websiteapi.PageCustomFieldOption) []websiteapi.PageCustomFieldOption {
	if options == nil {
		return nil
	}
	return *options
}

func emptyCustomFieldValue(raw json.RawMessage) bool {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return true
	}
	text, ok := value.(string)
	return ok && strings.TrimSpace(text) == ""
}

func decodePageCustomFields(raw json.RawMessage) (websiteapi.PageCustomFields, error) {
	var fields websiteapi.PageCustomFields
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fields); err != nil || decoder.Decode(new(any)) != io.EOF {
		return websiteapi.PageCustomFields{}, websiteapi.ErrInvalid
	}
	return canonicalPageCustomFields(fields)
}

func validatePageCustomFieldsMetadata(raw json.RawMessage) bool {
	var metadata map[string]json.RawMessage
	if json.Unmarshal(raw, &metadata) != nil || metadata == nil {
		return false
	}
	pagesRaw, exists := metadata["pages"]
	if !exists {
		return true
	}
	var pages map[string]json.RawMessage
	if json.Unmarshal(pagesRaw, &pages) != nil || pages == nil {
		return false
	}
	for _, pageRaw := range pages {
		var page map[string]json.RawMessage
		if json.Unmarshal(pageRaw, &page) != nil || page == nil {
			return false
		}
		customFieldsRaw, exists := page["customFields"]
		if !exists {
			continue
		}
		if _, err := decodePageCustomFields(customFieldsRaw); err != nil {
			return false
		}
	}
	return true
}

func materializePageCustomFields(metadataRaw json.RawMessage, pageID string, fields *websiteapi.PageCustomFields) (json.RawMessage, error) {
	if fields == nil || !snapshotIDPattern.MatchString(pageID) {
		return nil, websiteapi.ErrInvalid
	}
	canonical, err := canonicalPageCustomFields(*fields)
	if err != nil {
		return nil, err
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(metadataRaw, &metadata); err != nil || metadata == nil {
		return nil, websiteapi.ErrInvalid
	}
	pages := make(map[string]json.RawMessage)
	if raw, exists := metadata["pages"]; exists {
		if err := json.Unmarshal(raw, &pages); err != nil || pages == nil {
			return nil, websiteapi.ErrInvalid
		}
	}
	page := make(map[string]json.RawMessage)
	if raw, exists := pages[pageID]; exists {
		if err := json.Unmarshal(raw, &page); err != nil || page == nil {
			return nil, websiteapi.ErrInvalid
		}
	}
	pageFields, err := json.Marshal(canonical)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	page["customFields"] = pageFields
	pages[pageID], err = json.Marshal(page)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	metadata["pages"], err = json.Marshal(pages)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	encoded, err := json.Marshal(metadata)
	if err != nil || len(encoded) > maxSnapshotMetadataBytes {
		return nil, websiteapi.ErrTooLarge
	}
	return encoded, nil
}

// inheritPageCustomFields copies only the pinned parent's editor fields. SEO
// remains local to the new page and never follows the parent.
func inheritPageCustomFields(metadata json.RawMessage, pageID string, parent websiteapi.SnapshotPayload, parentID string) (json.RawMessage, error) {
	var root struct {
		Pages map[string]struct {
			CustomFields *websiteapi.PageCustomFields `json:"customFields"`
		} `json:"pages"`
	}
	if json.Unmarshal(parent.Metadata, &root) != nil {
		return nil, websiteapi.ErrInvalid
	}
	fields := root.Pages[parentID].CustomFields
	if fields == nil {
		return metadata, nil
	}
	return materializePageCustomFields(metadata, pageID, fields)
}
