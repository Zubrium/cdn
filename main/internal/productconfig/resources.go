// Package productconfig maps managed CDN resources to product application APIs.
// It never receives a Core runtime or direct database access.
package productconfig

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"sort"
	"strings"

	content "github.com/Zubrium/cdn/engines/content/domain"
	forms "github.com/Zubrium/cdn/engines/forms/features/schemas/model"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type FormsAPI interface {
	ListSchemas(context.Context, string, int) (contracts.AdminFormsSchemaPage, error)
	SaveSchema(context.Context, contracts.AdminFormsSaveSchemaRequest) (contracts.AdminFormsSchema, error)
}
type ContentAPI interface {
	GetLocaleConfig(context.Context) (contracts.AdminContentLocaleConfig, error)
	ReplaceLocaleConfig(context.Context, contracts.AdminContentReplaceLocaleConfigRequest) (contracts.AdminContentLocaleConfig, error)
}
type Forms struct {
	API                FormsAPI
	PageSize, MaxPages int
}
type Locales struct{ API ContentAPI }

func scalar(t string, required bool) core.ConfigurationField {
	return core.ConfigurationField{Type: t, Required: required}
}
func list(element core.ConfigurationField, block bool) core.ConfigurationField {
	return core.ConfigurationField{Type: "list", Required: true, Block: block, Element: &element}
}
func object(fields map[string]core.ConfigurationField, block bool) core.ConfigurationField {
	return core.ConfigurationField{Type: "object", Required: true, Block: block, Fields: fields}
}
func descriptor(name, group string, fields, outputs map[string]core.ConfigurationField) (core.ConfigurationDescriptor, error) {
	schema, err := core.ConfigurationSchema(fields)
	if err != nil {
		return core.ConfigurationDescriptor{}, err
	}
	return core.ConfigurationDescriptor{Type: name, Fields: fields, Outputs: outputs, JSONSchema: schema,
		Operations: []string{"create", "update", "adopt"}, Access: core.ConfigurationAccess{ReadGroup: group, WriteGroup: group}}, nil
}
func (f *Forms) Descriptor() (core.ConfigurationDescriptor, error) {
	definition := object(map[string]core.ConfigurationField{
		"type": scalar("string", true), "required": scalar("boolean", true),
		"min_length": scalar("number", false), "max_length": scalar("number", false), "pattern": scalar("string", false),
		"minimum": scalar("number", false), "maximum": scalar("number", false),
		"options":   {Type: "list", Element: fieldPtr(scalar("string", true))},
		"max_files": scalar("number", false), "max_file_bytes": scalar("number", false),
		"allowed_content_types": {Type: "list", Element: fieldPtr(scalar("string", true))},
	}, false)
	entry := object(map[string]core.ConfigurationField{"name": scalar("string", true), "definition": definition}, false)
	return descriptor("forms_schema", "forms_schemas", map[string]core.ConfigurationField{"fields": list(entry, false)},
		map[string]core.ConfigurationField{"id": scalar("string", true), "revision": scalar("number", true), "version": scalar("number", true)})
}
func fieldPtr(f core.ConfigurationField) *core.ConfigurationField { return &f }
func (l *Locales) Descriptor() (core.ConfigurationDescriptor, error) {
	return descriptor("content_locales", "content", map[string]core.ConfigurationField{
		"locales": list(scalar("string", true), false), "default_locale": scalar("string", true),
	}, map[string]core.ConfigurationField{"revision": scalar("number", true)})
}
func jsonValue(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}
func addressName(address, kind string) (string, bool) {
	typ, name, ok := strings.Cut(address, ".")
	return name, ok && typ == kind && name != "" && !strings.Contains(name, ".")
}
func diagnostic(code, path string) []core.ConfigurationDiagnostic {
	return []core.ConfigurationDiagnostic{{Code: code, Path: path, Level: "error"}}
}
func (f *Forms) find(ctx context.Context, key string) (contracts.AdminFormsSchema, bool, error) {
	if f == nil || f.API == nil || f.PageSize < 1 || f.MaxPages < 1 {
		return contracts.AdminFormsSchema{}, false, errors.New("forms configuration unavailable")
	}
	cursor := ""
	for page := 0; page < f.MaxPages; page++ {
		result, err := f.API.ListSchemas(ctx, cursor, f.PageSize)
		if err != nil {
			return contracts.AdminFormsSchema{}, false, err
		}
		for _, item := range result.Items {
			if item.Key == key {
				return item, true, nil
			}
		}
		if result.NextCursor == "" {
			return contracts.AdminFormsSchema{}, false, nil
		}
		if result.NextCursor == cursor {
			break
		}
		cursor = result.NextCursor
	}
	return contracts.AdminFormsSchema{}, false, errors.New("forms configuration lookup limit")
}
func formFields(desired map[string]any) (map[string]any, bool) {
	entries, ok := desired["fields"].([]any)
	if !ok || len(entries) == 0 {
		return nil, false
	}
	result := map[string]any{}
	previous := ""
	for _, v := range entries {
		entry, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		name, ok := entry["name"].(string)
		if !ok || name <= previous {
			return nil, false
		}
		definition, ok := entry["definition"].(map[string]any)
		if !ok {
			return nil, false
		}
		result[name] = definition
		previous = name
	}
	_, err := forms.ParseFieldDefinitions(result)
	return result, err == nil
}
func formActual(s contracts.AdminFormsSchema) core.ConfigurationActual {
	names := make([]string, 0, len(s.Fields))
	for k := range s.Fields {
		names = append(names, k)
	}
	sort.Strings(names)
	entries := make([]any, 0, len(names))
	for _, name := range names {
		entries = append(entries, map[string]any{"name": name, "definition": jsonValue(s.Fields[name])})
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"fields": entries},
		Outputs: map[string]any{"id": s.ID, "revision": float64(s.Revision), "version": float64(s.Version)}}
}
func (f *Forms) Read(ctx context.Context, _ string, address string) (core.ConfigurationActual, error) {
	name, ok := addressName(address, "forms_schema")
	if !ok {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	value, found, err := f.find(ctx, name)
	if err != nil || !found {
		return core.ConfigurationActual{}, err
	}
	return formActual(value), nil
}
func (f *Forms) Validate(_ context.Context, _ string, address string, desired map[string]any) []core.ConfigurationDiagnostic {
	if _, ok := addressName(address, "forms_schema"); !ok {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := formFields(desired); !ok {
		return diagnostic("INVALID_FORM_FIELDS", "fields")
	}
	return nil
}

// verifiedRevision requires the native revision carried by Core's verified
// product state. A fresh read must never silently replace the planned revision.
func verifiedRevision(actual core.ConfigurationActual) (int64, bool) {
	value, ok := actual.Outputs["revision"].(float64)
	if !actual.Exists || !ok || value < 1 || value >= float64(math.MaxInt64) || math.Trunc(value) != value || value > 1<<53-1 {
		return 0, false
	}
	return int64(value), true
}

func (f *Forms) Apply(ctx context.Context, c core.ConfigurationChange) (map[string]any, error) {
	name, ok := addressName(c.Address, "forms_schema")
	fields, valid := formFields(c.Desired)
	if !ok || !valid {
		return nil, core.ErrConfigurationRejected
	}
	current, found, err := f.find(ctx, name)
	if err != nil {
		return nil, err
	}
	if (c.Action == "create" && found) || (c.Action == "update" && !found) || (c.Action != "create" && c.Action != "update") {
		return nil, core.ErrConfigurationRejected
	}
	req := contracts.AdminFormsSaveSchemaRequest{Key: name, Fields: fields}
	if c.Action == "create" && c.Actual.Exists {
		return nil, core.ErrConfigurationRejected
	}
	if found {
		revision, ok := verifiedRevision(c.Actual)
		id, idOK := c.Actual.Outputs["id"].(string)
		if !ok || !idOK || id == "" || id != current.ID || revision != current.Revision {
			return nil, core.ErrConfigurationRejected
		}
		req.SchemaID = id
		req.ExpectedRevision = revision
	}
	saved, err := f.API.SaveSchema(ctx, req)
	if err != nil {
		return nil, err
	}
	return formActual(saved).Outputs, nil
}
func localeInput(v map[string]any) (contracts.AdminContentReplaceLocaleConfigRequest, bool) {
	raw, ok := v["locales"].([]any)
	if !ok {
		return contracts.AdminContentReplaceLocaleConfigRequest{}, false
	}
	locales := make([]string, 0, len(raw))
	for _, item := range raw {
		s, ok := item.(string)
		if !ok {
			return contracts.AdminContentReplaceLocaleConfigRequest{}, false
		}
		locales = append(locales, s)
	}
	def, ok := v["default_locale"].(string)
	if !ok {
		return contracts.AdminContentReplaceLocaleConfigRequest{}, false
	}
	req := contracts.AdminContentReplaceLocaleConfigRequest{Locales: locales, DefaultLocale: def}
	norm, err := content.NormalizeLocaleConfig(req, 0)
	return req, err == nil && reflect.DeepEqual(norm.Locales, locales) && norm.DefaultLocale == def
}
func (l *Locales) Read(ctx context.Context, _ string, address string) (core.ConfigurationActual, error) {
	name, ok := addressName(address, "content_locales")
	if !ok || name != "global" {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	if l == nil || l.API == nil {
		return core.ConfigurationActual{}, errors.New("content configuration unavailable")
	}
	v, err := l.API.GetLocaleConfig(ctx)
	if errors.Is(err, contracts.ErrAdminContentNotFound) {
		return core.ConfigurationActual{}, nil
	}
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	return core.ConfigurationActual{Exists: true, Value: map[string]any{"locales": jsonValue(v.Locales), "default_locale": v.DefaultLocale}, Outputs: map[string]any{"revision": float64(v.Revision)}}, nil
}
func (l *Locales) Validate(_ context.Context, _ string, address string, desired map[string]any) []core.ConfigurationDiagnostic {
	name, ok := addressName(address, "content_locales")
	if !ok || name != "global" {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := localeInput(desired); !ok {
		return diagnostic("INVALID_LOCALES", "locales")
	}
	return nil
}
func (l *Locales) Apply(ctx context.Context, c core.ConfigurationChange) (map[string]any, error) {
	name, ok := addressName(c.Address, "content_locales")
	req, valid := localeInput(c.Desired)
	if l == nil || l.API == nil || !ok || name != "global" || !valid || (c.Action != "create" && c.Action != "update") {
		return nil, core.ErrConfigurationRejected
	}
	current, err := l.API.GetLocaleConfig(ctx)
	if err != nil && !errors.Is(err, contracts.ErrAdminContentNotFound) {
		return nil, err
	}
	if (c.Action == "create" && err == nil) || (c.Action == "update" && err != nil) {
		return nil, core.ErrConfigurationRejected
	}
	if c.Action == "create" {
		if c.Actual.Exists {
			return nil, core.ErrConfigurationRejected
		}
	} else {
		revision, ok := verifiedRevision(c.Actual)
		if !ok || revision != current.Revision {
			return nil, core.ErrConfigurationRejected
		}
		req.ExpectedRevision = revision
	}
	req.IdempotencyKey = c.OperationID
	saved, err := l.API.ReplaceLocaleConfig(ctx, req)
	if err != nil {
		return nil, err
	}
	return map[string]any{"revision": float64(saved.Revision)}, nil
}

var _ core.ConfigurationHandler = (*Forms)(nil)
var _ core.ConfigurationHandler = (*Locales)(nil)

func positiveRevision(v any) (int64, bool) {
	n, ok := v.(float64)
	if !ok || n <= 0 || n > 1<<53-1 || n != float64(int64(n)) {
		return 0, false
	}
	return int64(n), true
}
