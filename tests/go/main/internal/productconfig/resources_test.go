package productconfig

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type fakeForms struct {
	items []contracts.AdminFormsSchema
	saves int
	fail  bool
}

func (f *fakeForms) ListSchemas(_ context.Context, cursor string, _ int) (contracts.AdminFormsSchemaPage, error) {
	if f.fail {
		return contracts.AdminFormsSchemaPage{}, errors.New("unavailable")
	}
	if cursor == "" && len(f.items) > 1 {
		return contracts.AdminFormsSchemaPage{Items: f.items[:1], NextCursor: "next"}, nil
	}
	if cursor == "next" {
		return contracts.AdminFormsSchemaPage{Items: f.items[1:]}, nil
	}
	return contracts.AdminFormsSchemaPage{Items: f.items}, nil
}
func (f *fakeForms) SaveSchema(_ context.Context, r contracts.AdminFormsSaveSchemaRequest) (contracts.AdminFormsSchema, error) {
	f.saves++
	v := contracts.AdminFormsSchema{ID: "id-" + r.Key, Key: r.Key, Revision: r.ExpectedRevision + 1, Fields: r.Fields}
	for i, old := range f.items {
		if old.Key == r.Key {
			f.items[i] = v
			return v, nil
		}
	}
	f.items = append(f.items, v)
	return v, nil
}
func TestFormsLifecycle(t *testing.T) {
	ctx := context.Background()
	backend := &fakeForms{}
	h := &Forms{API: backend, PageSize: 1, MaxPages: 3}
	d, err := h.Descriptor()
	if err != nil || d.Type != "forms_schema" || len(d.JSONSchema) == 0 {
		t.Fatal(d, err)
	}
	desired := map[string]any{"fields": []any{map[string]any{"name": "email", "definition": map[string]any{"type": "email", "required": true}}}}
	if v := h.Validate(ctx, "actor", "forms_schema.contact", desired); len(v) != 0 {
		t.Fatal(v)
	}
	out, err := h.Apply(ctx, core.ConfigurationChange{Address: "forms_schema.contact", Action: "create", Desired: desired})
	if err != nil || out["id"] != "id-contact" || backend.saves != 1 {
		t.Fatal(out, err)
	}
	actual, err := h.Read(ctx, "actor", "forms_schema.contact")
	if err != nil || !actual.Exists || !reflect.DeepEqual(actual.Value, desired) {
		t.Fatal(actual, err)
	}
	_, err = h.Apply(ctx, core.ConfigurationChange{Address: "forms_schema.contact", Action: "create", Desired: desired})
	if !errors.Is(err, core.ErrConfigurationRejected) || backend.saves != 1 {
		t.Fatal(err, backend.saves)
	}
	backend.items = append([]contracts.AdminFormsSchema{{Key: "other"}}, backend.items...)
	actual, err = h.Read(ctx, "actor", "forms_schema.contact")
	if err != nil || !actual.Exists {
		t.Fatal(actual, err)
	}
	h.MaxPages = 1
	if _, err = h.Read(ctx, "actor", "forms_schema.contact"); err == nil {
		t.Fatal("lookup limit not enforced")
	}
	bad := map[string]any{"fields": []any{map[string]any{"name": "email", "definition": map[string]any{"type": "unknown", "required": true}}}}
	if len(h.Validate(ctx, "actor", "forms_schema.contact", bad)) == 0 {
		t.Fatal("invalid field accepted")
	}
	backend.fail = true
	if _, err = h.Read(ctx, "actor", "forms_schema.contact"); err == nil {
		t.Fatal("unavailable store accepted")
	}
}

type fakeLocales struct {
	value  contracts.AdminContentLocaleConfig
	exists bool
	writes int
}

func (f *fakeLocales) GetLocaleConfig(context.Context) (contracts.AdminContentLocaleConfig, error) {
	if !f.exists {
		return contracts.AdminContentLocaleConfig{}, contracts.ErrAdminContentNotFound
	}
	return f.value, nil
}
func (f *fakeLocales) ReplaceLocaleConfig(_ context.Context, r contracts.AdminContentReplaceLocaleConfigRequest) (contracts.AdminContentLocaleConfig, error) {
	if r.IdempotencyKey == "" || r.ExpectedRevision != f.value.Revision {
		return contracts.AdminContentLocaleConfig{}, errors.New("conflict")
	}
	f.writes++
	f.exists = true
	f.value = contracts.AdminContentLocaleConfig{Revision: r.ExpectedRevision + 1, Locales: r.Locales, DefaultLocale: r.DefaultLocale}
	return f.value, nil
}
func TestLocalesLifecycle(t *testing.T) {
	ctx := context.Background()
	b := &fakeLocales{}
	h := &Locales{API: b}
	desired := map[string]any{"locales": []any{"en-US", "ru-RU"}, "default_locale": "en-US"}
	if v := h.Validate(ctx, "actor", "content_locales.global", desired); len(v) != 0 {
		t.Fatal(v)
	}
	if _, err := h.Apply(ctx, core.ConfigurationChange{Address: "content_locales.global", Action: "create", OperationID: "operation", Desired: desired}); err != nil {
		t.Fatal(err)
	}
	actual, err := h.Read(ctx, "actor", "content_locales.global")
	if err != nil || !actual.Exists || !reflect.DeepEqual(actual.Value, desired) || b.writes != 1 {
		t.Fatal(actual, err)
	}
	bad := map[string]any{"locales": []any{"en-US", "en-US"}, "default_locale": "en-US"}
	if len(h.Validate(ctx, "actor", "content_locales.global", bad)) == 0 {
		t.Fatal("duplicate locale accepted")
	}
	if len(h.Validate(ctx, "actor", "content_locales.other", desired)) == 0 {
		t.Fatal("invalid singleton address accepted")
	}
}
