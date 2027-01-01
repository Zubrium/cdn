package application

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
)

func TestPageTemplateConfigurationAcceptsTypedCustomFields(t *testing.T) {
	var configuration websiteapi.PageTemplateConfiguration
	raw := json.RawMessage(`{"schema_version":3,"payload":{"config":{"format_version":3,"page":{"id":"template-page","name":"Landing","placements":[]}},"metadata":{"formatVersion":1,"siteName":"Landing","pages":{}}},"feature_pins":{},"placement_slots":[],"custom_fields":{"schema":[{"key":"eyebrow","label":"Надзаголовок","type":"text"},{"key":"show_cta","label":"Показывать кнопку","type":"boolean","required":true}],"values":{"eyebrow":"Лето","show_cta":false}},"document_shell":{"format_version":1,"head":[{"kind":"seo"}],"body":[{"kind":"element","tag":"main","children":[{"kind":"main_placements"}]},{"kind":"outside_placements"}]}}`)
	if err := json.Unmarshal(raw, &configuration); err != nil {
		t.Fatal(err)
	}
	canonical, err := validatePageTemplateConfiguration(configuration)
	if err != nil {
		t.Fatalf("valid schema v3 configuration: %v", err)
	}
	if canonical.SchemaVersion != 3 {
		t.Fatalf("canonical schema version = %d, want 3", canonical.SchemaVersion)
	}
	if got := string(canonical.CustomFields.Values["show_cta"]); got != "false" {
		t.Fatalf("false boolean value canonicalized to %q", got)
	}
}

func TestPageTemplateConfigurationV3KeepsAnIndependentValidatedDocumentShell(t *testing.T) {
	var configuration websiteapi.PageTemplateConfiguration
	raw := json.RawMessage(`{"schema_version":3,"payload":{"config":{"format_version":3,"page":{"id":"template-page","name":"Landing","placements":[]}},"metadata":{"formatVersion":1,"siteName":"Landing","pages":{}}},"feature_pins":{},"placement_slots":[],"custom_fields":{"schema":[],"values":{}},"document_shell":{"format_version":1,"head":[{"kind":"seo"},{"kind":"meta","name":"theme-color","content":"#fff"}],"body":[{"kind":"element","tag":"main","children":[{"kind":"main_placements"}]},{"kind":"outside_placements"}]}}`)
	if err := json.Unmarshal(raw, &configuration); err != nil {
		t.Fatal(err)
	}
	canonical, err := validatePageTemplateConfiguration(configuration)
	if err != nil {
		t.Fatalf("valid schema v3 template with a full shell snapshot: %v", err)
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	if got := string(result["document_shell"]); got != `{"format_version":1,"head":[{"kind":"seo"},{"kind":"meta","name":"theme-color","content":"#fff"}],"body":[{"kind":"element","tag":"main","children":[{"kind":"main_placements"}]},{"kind":"outside_placements"}]}` {
		t.Fatalf("validated template shell = %s", got)
	}
}

func TestPageTemplateDigestChangesWhenOnlyTheShellSnapshotChanges(t *testing.T) {
	const base = `{"schema_version":3,"payload":{"config":{"format_version":3,"page":{"id":"template-page","name":"Landing","placements":[]}},"metadata":{"formatVersion":1,"siteName":"Landing","pages":{}}},"feature_pins":{},"placement_slots":[],"custom_fields":{"schema":[],"values":{}},"document_shell":{"format_version":1,"head":[{"kind":"seo"}],"body":[{"kind":"element","tag":"main","children":[{"kind":"main_placements"}]},{"kind":"outside_placements"}]}}`
	withMetadata := strings.Replace(base, `"head":[{"kind":"seo"}]`, `"head":[{"kind":"seo"},{"kind":"meta","name":"theme-color","content":"#fff"}]`, 1)
	var first, second websiteapi.PageTemplateConfiguration
	if err := json.Unmarshal([]byte(base), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(withMetadata), &second); err != nil {
		t.Fatal(err)
	}
	firstDigest, err := pageTemplateDigest(websiteapi.PageTemplate{ID: "33333333-3333-4333-8333-333333333333", Name: "Landing", Revision: 1, Configuration: first})
	if err != nil {
		t.Fatal(err)
	}
	secondDigest, err := pageTemplateDigest(websiteapi.PageTemplate{ID: "33333333-3333-4333-8333-333333333333", Name: "Landing", Revision: 1, Configuration: second})
	if err != nil {
		t.Fatal(err)
	}
	if firstDigest == secondDigest {
		t.Fatalf("template digest %q did not change when the shell snapshot changed", firstDigest)
	}
}

func TestMaterializeTemplateCopiesCustomFieldsIntoPageMetadata(t *testing.T) {
	var configuration websiteapi.PageTemplateConfiguration
	raw := json.RawMessage(`{"schema_version":3,"payload":{"config":{"format_version":3,"page":{"id":"template-page","name":"Landing","placements":[]}},"metadata":{"formatVersion":1,"siteName":"Landing","pages":{}}},"feature_pins":{},"placement_slots":[],"custom_fields":{"schema":[{"key":"show_cta","label":"Показывать кнопку","type":"boolean","required":true}],"values":{"show_cta":false}},"document_shell":{"format_version":1,"head":[{"kind":"seo"}],"body":[{"kind":"element","tag":"main","children":[{"kind":"main_placements"}]},{"kind":"outside_placements"}]}}`)
	if err := json.Unmarshal(raw, &configuration); err != nil {
		t.Fatal(err)
	}
	const pageID = "11111111-1111-4111-8111-111111111111"
	payload, err := materializeTemplate(configuration, pageID, "Landing copy")
	if err != nil {
		t.Fatalf("materialize template: %v", err)
	}
	var metadata map[string]any
	if err := json.Unmarshal(payload.Metadata, &metadata); err != nil {
		t.Fatal(err)
	}
	pages, ok := metadata["pages"].(map[string]any)
	if !ok {
		t.Fatalf("metadata.pages = %#v", metadata["pages"])
	}
	page, ok := pages[pageID].(map[string]any)
	if !ok {
		t.Fatalf("page metadata for %s = %#v", pageID, pages[pageID])
	}
	fields, ok := page["customFields"].(map[string]any)
	if !ok || fields["values"].(map[string]any)["show_cta"] != false {
		t.Fatalf("materialized page custom fields = %#v", page["customFields"])
	}
	configuration.CustomFields.Values["show_cta"] = json.RawMessage(`true`)
	if fields["values"].(map[string]any)["show_cta"] != false {
		t.Fatal("mutating template values changed the already materialized page")
	}
}

func TestDecodePageTemplateUpcastsStoredSchemaV1(t *testing.T) {
	const templateID = "22222222-2222-4222-8222-222222222222"
	value := websiteapi.PageTemplate{
		ID: templateID, Name: "Legacy template", Description: "", Revision: 4, UpdatedAt: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC),
		Configuration: websiteapi.PageTemplateConfiguration{
			SchemaVersion: 1, FeaturePins: map[string]string{}, PlacementSlots: []websiteapi.PlacementSlot{},
			Payload: websiteapi.SnapshotPayload{
				Config:   json.RawMessage(`{"format_version":3,"page":{"id":"template-page","name":"Legacy","placements":[]}}`),
				Metadata: json.RawMessage(`{"formatVersion":1,"siteName":"Legacy"}`),
			},
		},
	}
	var err error
	value.Digest, err = pageTemplateDigest(value)
	if err != nil {
		t.Fatal(err)
	}
	moduleValue, err := pageTemplateModuleDataValue(value)
	if err != nil {
		t.Fatal(err)
	}
	index, err := json.Marshal(map[string]any{"record_type": "page_template", "template_id": templateID, "revision": value.Revision, "digest": value.Digest})
	if err != nil {
		t.Fatal(err)
	}
	moduleValue.IndexData = index
	record := recorddata.Record{Payload: moduleValue.Payload, PayloadVersion: moduleValue.PayloadVersion, IndexData: moduleValue.IndexData, Revision: 1}
	decoded, err := decodePageTemplate(websiterepo.PageTemplateKey(templateID), record)
	if err != nil {
		t.Fatalf("decode stored v1 template: %v", err)
	}
	if decoded.Configuration.SchemaVersion != 2 {
		t.Fatalf("decoded schema version = %d, want explicit v2 upcast", decoded.Configuration.SchemaVersion)
	}
	if decoded.Configuration.CustomFields == nil || len(decoded.Configuration.CustomFields.Schema) != 0 || len(decoded.Configuration.CustomFields.Values) != 0 {
		t.Fatalf("legacy fields did not upcast to explicit empty copy: %#v", decoded.Configuration.CustomFields)
	}
	if digest, err := pageTemplateDigest(decoded); err != nil || digest != decoded.Digest {
		t.Fatalf("upcast digest = %q, %v; stored public digest = %q", digest, err, decoded.Digest)
	}
}

func TestCanonicalPageCustomFieldsRejectsInvalidSchemasAndValues(t *testing.T) {
	selectOptions := []websiteapi.PageCustomFieldOption{{Value: "draft", Label: "Черновик"}}
	for _, test := range []struct {
		name   string
		fields websiteapi.PageCustomFields
	}{
		{name: "duplicate key", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "title", Label: "Title", Type: "text"}, {Key: "title", Label: "Other", Type: "text"}}, Values: map[string]json.RawMessage{}}},
		{name: "unknown field type", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "title", Label: "Title", Type: "json"}}, Values: map[string]json.RawMessage{}}},
		{name: "missing required value", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "enabled", Label: "Enabled", Type: "boolean", Required: true}}, Values: map[string]json.RawMessage{}}},
		{name: "wrong boolean type", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "enabled", Label: "Enabled", Type: "boolean"}}, Values: map[string]json.RawMessage{"enabled": json.RawMessage(`"false"`)}}},
		{name: "unknown select option", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "status", Label: "Status", Type: "select", Options: &selectOptions}}, Values: map[string]json.RawMessage{"status": json.RawMessage(`"published"`)}}},
		{name: "unsafe URL", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "link", Label: "Link", Type: "url", Required: true}}, Values: map[string]json.RawMessage{"link": json.RawMessage(`"javascript:alert(1)"`)}}},
		{name: "extra value", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{}, Values: map[string]json.RawMessage{"unused": json.RawMessage(`1`)}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := canonicalPageCustomFields(test.fields); !errors.Is(err, websiteapi.ErrInvalid) {
				t.Fatalf("canonicalize invalid fields = %v, want invalid", err)
			}
		})
	}
}

func TestPageCustomFieldsAcceptance(t *testing.T) {
	t.Run("WEB-043", func(t *testing.T) {
		selectOptions := []websiteapi.PageCustomFieldOption{{Value: "draft", Label: "Черновик"}, {Value: "published", Label: "Опубликовано"}}
		fields := websiteapi.PageCustomFields{
			Schema: []websiteapi.PageCustomField{
				{Key: "title", Label: "Заголовок", Type: "text", Required: true},
				{Key: "summary", Label: "Описание", Type: "textarea"},
				{Key: "rank", Label: "Порядок", Type: "number"},
				{Key: "enabled", Label: "Включено", Type: "boolean", Required: true},
				{Key: "status", Label: "Статус", Type: "select", Options: &selectOptions},
				{Key: "link", Label: "Ссылка", Type: "url"},
			},
			Values: map[string]json.RawMessage{
				"title":   json.RawMessage(`"Акция"`),
				"summary": json.RawMessage(`"Подробности"`),
				"rank":    json.RawMessage(`0`),
				"enabled": json.RawMessage(`false`),
				"status":  json.RawMessage(`"published"`),
				"link":    json.RawMessage(`"https://example.test/"`),
			},
		}
		canonical, err := canonicalPageCustomFields(fields)
		if err != nil {
			t.Fatalf("canonicalize all supported typed fields: %v", err)
		}
		if len(canonical.Schema) != 6 || string(canonical.Values["rank"]) != "0" || string(canonical.Values["enabled"]) != "false" {
			t.Fatalf("canonical fields lost type/value information: %#v", canonical)
		}

		invalid := []struct {
			name   string
			fields websiteapi.PageCustomFields
		}{
			{name: "missing required value", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "title", Label: "Title", Type: "text", Required: true}}, Values: map[string]json.RawMessage{}}},
			{name: "wrong value type", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "enabled", Label: "Enabled", Type: "boolean"}}, Values: map[string]json.RawMessage{"enabled": json.RawMessage(`"false"`)}}},
			{name: "duplicate option", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "status", Label: "Status", Type: "select", Options: &[]websiteapi.PageCustomFieldOption{{Value: "draft", Label: "Draft"}, {Value: "draft", Label: "Other"}}}}, Values: map[string]json.RawMessage{}}},
			{name: "unknown select option", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "status", Label: "Status", Type: "select", Options: &selectOptions}}, Values: map[string]json.RawMessage{"status": json.RawMessage(`"deleted"`)}}},
			{name: "unsafe URL", fields: websiteapi.PageCustomFields{Schema: []websiteapi.PageCustomField{{Key: "link", Label: "Link", Type: "url"}}, Values: map[string]json.RawMessage{"link": json.RawMessage(`"javascript:alert(1)"`)}}},
		}
		for _, test := range invalid {
			t.Run(test.name, func(t *testing.T) {
				if _, err := canonicalPageCustomFields(test.fields); !errors.Is(err, websiteapi.ErrInvalid) {
					t.Fatalf("canonicalize invalid fields = %v, want invalid", err)
				}
			})
		}
	})
}

func TestValidatePageCustomFieldsMetadataRejectsMalformedPageEntries(t *testing.T) {
	for _, raw := range []string{
		`{"formatVersion":1,"siteName":"Home","pages":null}`,
		`{"formatVersion":1,"siteName":"Home","pages":[]}`,
		`{"formatVersion":1,"siteName":"Home","pages":{"page-1":[]}}`,
		`{"formatVersion":1,"siteName":"Home","pages":{"page-1":{"customFields":{"schema":[],"values":null}}}}`,
	} {
		t.Run(raw, func(t *testing.T) {
			if validatePageCustomFieldsMetadata(json.RawMessage(raw)) {
				t.Fatalf("malformed page custom-field metadata accepted: %s", raw)
			}
		})
	}
}
