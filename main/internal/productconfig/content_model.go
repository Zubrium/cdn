package productconfig

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"

	content "github.com/Zubrium/cdn/engines/content/domain"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type ModelAPI interface {
	GetContentModel(context.Context) (contracts.AdminWebsiteContentModel, error)
	SaveContentModel(context.Context, contracts.AdminWebsiteSaveContentModelRequest) (contracts.AdminWebsiteContentModel, error)
}
type ContentModel struct{ API ModelAPI }

func (h *ContentModel) Descriptor() (core.ConfigurationDescriptor, error) {
	field := object(map[string]core.ConfigurationField{
		"id": scalar("string", true), "key": scalar("string", true), "name": scalar("string", true),
		"type": scalar("string", true), "unique": scalar("boolean", true),
		"options": list(scalar("string", true), false),
	}, false)
	entity := object(map[string]core.ConfigurationField{
		"id": scalar("string", true), "key": scalar("string", true), "name": scalar("string", true),
		"cardinality": scalar("string", true), "fields": list(field, false),
	}, false)
	position := object(map[string]core.ConfigurationField{
		"entity_id": scalar("string", true), "x": scalar("number", true), "y": scalar("number", true),
	}, false)
	return descriptor("content_model", "content", map[string]core.ConfigurationField{
		"format_version": scalar("number", true), "entities": list(entity, false), "positions": list(position, false),
	}, map[string]core.ConfigurationField{"revision": scalar("number", true)})
}

func modelValue(m content.DataModel) map[string]any {
	entities := make([]any, 0, len(m.Entities))
	for _, e := range m.Entities {
		fields := make([]any, 0, len(e.Fields))
		for _, f := range e.Fields {
			options := make([]any, 0, len(f.Options))
			for _, o := range f.Options {
				options = append(options, o)
			}
			fields = append(fields, map[string]any{"id": f.ID, "key": f.Key, "name": f.Name, "type": f.Type, "unique": f.Unique, "options": options})
		}
		entities = append(entities, map[string]any{"id": e.ID, "key": e.Key, "name": e.Name, "cardinality": e.Cardinality, "fields": fields})
	}
	ids := make([]string, 0, len(m.Positions))
	for id := range m.Positions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	positions := make([]any, 0, len(ids))
	for _, id := range ids {
		p := m.Positions[id]
		positions = append(positions, map[string]any{"entity_id": id, "x": p.X, "y": p.Y})
	}
	return map[string]any{"format_version": float64(m.FormatVersion), "entities": entities, "positions": positions}
}

// modelInput converts the typed HCL representation to the native model and
// verifies that projection back to HCL is lossless and canonical.
func modelInput(v map[string]any) (json.RawMessage, bool) {
	version, ok := v["format_version"].(float64)
	if !ok || version != 1 {
		return nil, false
	}
	entities, ok := v["entities"].([]any)
	if !ok {
		return nil, false
	}
	positions, ok := v["positions"].([]any)
	if !ok {
		return nil, false
	}
	m := content.DataModel{FormatVersion: 1, Entities: []content.Entity{}, Positions: map[string]content.Position{}}
	for _, raw := range entities {
		e, ok := raw.(map[string]any)
		if !ok {
			return nil, false
		}
		id, a := e["id"].(string)
		key, b := e["key"].(string)
		name, c := e["name"].(string)
		card, d := e["cardinality"].(string)
		fields, f := e["fields"].([]any)
		if !(a && b && c && d && f) {
			return nil, false
		}
		entity := content.Entity{ID: id, Key: key, Name: name, Cardinality: card, Fields: []content.Field{}}
		for _, rawField := range fields {
			field, ok := rawField.(map[string]any)
			if !ok {
				return nil, false
			}
			fid, a := field["id"].(string)
			fk, b := field["key"].(string)
			fn, c := field["name"].(string)
			ft, d := field["type"].(string)
			unique, e := field["unique"].(bool)
			options, f := field["options"].([]any)
			if !(a && b && c && d && e && f) {
				return nil, false
			}
			native := content.Field{ID: fid, Key: fk, Name: fn, Type: ft, Unique: unique}
			for _, o := range options {
				value, ok := o.(string)
				if !ok {
					return nil, false
				}
				native.Options = append(native.Options, value)
			}
			entity.Fields = append(entity.Fields, native)
		}
		m.Entities = append(m.Entities, entity)
	}
	for _, raw := range positions {
		p, ok := raw.(map[string]any)
		if !ok {
			return nil, false
		}
		id, a := p["entity_id"].(string)
		x, b := p["x"].(float64)
		y, c := p["y"].(float64)
		if !(a && b && c) {
			return nil, false
		}
		if _, exists := m.Positions[id]; exists {
			return nil, false
		}
		m.Positions[id] = content.Position{X: x, Y: y}
	}
	if m.Validate() != nil || !reflect.DeepEqual(modelValue(m), v) {
		return nil, false
	}
	raw, err := json.Marshal(m)
	return raw, err == nil
}
func (h *ContentModel) Read(ctx context.Context, _ string, address string) (core.ConfigurationActual, error) {
	name, ok := addressName(address, "content_model")
	if !ok || name != "global" || h == nil || h.API == nil {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	value, err := h.API.GetContentModel(ctx)
	if errors.Is(err, contracts.ErrAdminWebsiteNotFound) {
		return core.ConfigurationActual{}, nil
	}
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	model, err := content.ParseDataModel(value.DataModel)
	if err != nil {
		return core.ConfigurationActual{}, err
	}
	return core.ConfigurationActual{Exists: true, Value: modelValue(model), Outputs: map[string]any{"revision": float64(value.ModelRevision)}}, nil
}
func (h *ContentModel) Validate(_ context.Context, _ string, address string, desired map[string]any) []core.ConfigurationDiagnostic {
	name, ok := addressName(address, "content_model")
	if !ok || name != "global" {
		return diagnostic("INVALID_ADDRESS", "")
	}
	if _, ok := modelInput(desired); !ok {
		return diagnostic("INVALID_CONTENT_MODEL", "")
	}
	return nil
}
func (h *ContentModel) Apply(ctx context.Context, c core.ConfigurationChange) (map[string]any, error) {
	name, ok := addressName(c.Address, "content_model")
	raw, valid := modelInput(c.Desired)
	if h == nil || h.API == nil || !ok || name != "global" || !valid {
		return nil, core.ErrConfigurationRejected
	}
	var rev int64
	switch c.Action {
	case "create":
		if c.Actual.Exists {
			return nil, core.ErrConfigurationRejected
		}
	case "update":
		var valid bool
		rev, valid = verifiedRevision(c.Actual)
		if !valid {
			return nil, core.ErrConfigurationRejected
		}
	default:
		return nil, core.ErrConfigurationRejected
	}
	result, err := h.API.SaveContentModel(ctx, contracts.AdminWebsiteSaveContentModelRequest{ExpectedRevision: rev, DataModel: raw})
	if errors.Is(err, contracts.ErrAdminWebsiteConflict) {
		return nil, core.ErrConfigurationRejected
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"revision": float64(result.ModelRevision)}, nil
}

var _ core.ConfigurationHandler = (*ContentModel)(nil)
