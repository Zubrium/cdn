package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

const legacyTemplateID = "44444444-4444-4444-8444-444444444444"

func legacyTemplateConfiguration(t *testing.T) websiteapi.PageTemplateConfiguration {
	t.Helper()
	var configuration websiteapi.PageTemplateConfiguration
	raw := json.RawMessage(`{"schema_version":2,"payload":{"config":{"format_version":3,"page":{"id":"template-page","name":"Landing","placements":[]}},"metadata":{"formatVersion":1,"siteName":"Landing","pages":{}}},"feature_pins":{},"placement_slots":[],"custom_fields":{"schema":[{"key":"eyebrow","label":"Надзаголовок","type":"text"}],"values":{"eyebrow":"Сохранить"}}}`)
	if err := json.Unmarshal(raw, &configuration); err != nil {
		t.Fatal(err)
	}
	return configuration
}

func persistLegacyTemplate(t *testing.T, store *shellTestStore, revision int64, configuration websiteapi.PageTemplateConfiguration) websiteapi.PageTemplate {
	t.Helper()
	template := websiteapi.PageTemplate{ID: legacyTemplateID, Name: "Legacy", Description: "Keep page config", Revision: revision,
		Configuration: configuration, UpdatedAt: time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)}
	digest, err := pageTemplateDigest(template)
	if err != nil {
		t.Fatal(err)
	}
	template.Digest = digest
	value, err := pageTemplateModuleDataValue(template)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Batch(context.Background(), []recorddata.RecordMutation{{Key: websiterepo.PageTemplateKey(template.ID), ExpectedRevision: 0, Value: value}}); err != nil {
		t.Fatal(err)
	}
	return template
}

type migrationRaceStore struct {
	*shellTestStore
	beforeNextBatch func(context.Context) error
}

func (s *migrationRaceStore) Batch(ctx context.Context, mutations []recorddata.RecordMutation) error {
	if s.beforeNextBatch != nil {
		hook := s.beforeNextBatch
		s.beforeNextBatch = nil
		if err := hook(ctx); err != nil {
			return err
		}
	}
	return s.shellTestStore.Batch(ctx, mutations)
}

func newMigrationTestService(t *testing.T, store RecordStore) (*Service, context.Context) {
	t.Helper()
	service, err := NewService(Config{AccessGroup: "features", CoordinatorAccessGroup: "coordinator"}, store, shellTestAuthority{}, shellTestSessions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}
	return service, ctx
}

func saveMigrationSourceShell(t *testing.T, service *Service, ctx context.Context) websiteapi.DocumentShell {
	t.Helper()
	shell := documentshell.Standard()
	shell.Head = append(shell.Head, documentshell.HeadNode{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#123456"})
	saved, err := service.SaveDocumentShell(ctx, websiteapi.SaveDocumentShellRequest{ExpectedRevision: 0,
		IdempotencyKey: "template-shell-save-0001", Configuration: shell})
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestMigratePageTemplateShellPreservesPageAndCustomFields(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	configuration := legacyTemplateConfiguration(t)
	originalConfig := append(json.RawMessage(nil), configuration.Payload.Config...)
	originalFields := append(json.RawMessage(nil), configuration.CustomFields.Values["eyebrow"]...)
	legacy := persistLegacyTemplate(t, store, 4, configuration)
	shell := saveMigrationSourceShell(t, service, ctx)

	migrated, err := service.MigratePageTemplateShell(ctx, websiteapi.MigratePageTemplateShellRequest{
		TemplateID: legacy.ID, ExpectedRevision: legacy.Revision,
		ExpectedShellDraftRevision: shell.DraftRevision, ExpectedShellDraftDigest: shell.DraftDigest,
	})
	if err != nil {
		t.Fatalf("migrate template shell: %v", err)
	}
	if migrated.Revision != legacy.Revision+1 || migrated.Configuration.SchemaVersion != 3 || migrated.Configuration.DocumentShell == nil {
		t.Fatalf("migrated template revision/config = revision %d, configuration %#v", migrated.Revision, migrated.Configuration)
	}
	if string(migrated.Configuration.Payload.Config) != string(originalConfig) || string(migrated.Configuration.CustomFields.Values["eyebrow"]) != string(originalFields) {
		t.Fatalf("migration changed page data: config %s, fields %s", migrated.Configuration.Payload.Config, migrated.Configuration.CustomFields.Values["eyebrow"])
	}
	if migrated.Configuration.DocumentShell.FormatVersion != shell.Configuration.FormatVersion || migrated.Configuration.DocumentShell.Head[1].Content != "#123456" {
		t.Fatalf("migration did not copy pinned shell revision %d: %#v", shell.DraftRevision, migrated.Configuration.DocumentShell)
	}
	if migrated.Digest == legacy.Digest {
		t.Fatalf("template digest remained unchanged after shell migration: %s", migrated.Digest)
	}
}

func TestMigratePageTemplateShellRejectsStaleTemplateOrShellPinsWithoutWrites(t *testing.T) {
	for _, test := range []struct {
		name             string
		templateRevision int64
		shellRevision    int64
		shellDigest      string
	}{
		{name: "template revision", templateRevision: 2, shellRevision: 0},
		{name: "shell draft revision", templateRevision: 3, shellRevision: 1},
		{name: "shell draft digest", templateRevision: 3, shellRevision: 0, shellDigest: strings.Repeat("b", 64)},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newShellTestStore()
			service, ctx := newShellTestService(t, store)
			legacy := persistLegacyTemplate(t, store, 3, legacyTemplateConfiguration(t))
			beforeWrites := store.writes
			shell, err := service.GetDocumentShell(ctx)
			if err != nil {
				t.Fatal(err)
			}
			shellDigest := shell.DraftDigest
			if test.shellDigest != "" {
				shellDigest = test.shellDigest
			}
			_, err = service.MigratePageTemplateShell(ctx, websiteapi.MigratePageTemplateShellRequest{
				TemplateID: legacy.ID, ExpectedRevision: test.templateRevision,
				ExpectedShellDraftRevision: test.shellRevision, ExpectedShellDraftDigest: shellDigest,
			})
			if !errors.Is(err, websiteapi.ErrConflict) {
				t.Fatalf("stale %s pin = %v, want conflict", test.name, err)
			}
			if store.writes != beforeWrites {
				t.Fatalf("stale %s pin wrote records: %d -> %d", test.name, beforeWrites, store.writes)
			}
		})
	}
}

func TestMigratePageTemplateShellCASRacePreservesCompetingTemplateAndRetries(t *testing.T) {
	base := newShellTestStore()
	store := &migrationRaceStore{shellTestStore: base}
	service, ctx := newMigrationTestService(t, store)
	legacy := persistLegacyTemplate(t, base, 3, legacyTemplateConfiguration(t))
	shell, err := service.GetDocumentShell(ctx)
	if err != nil {
		t.Fatal(err)
	}
	beforeRaceWrites := base.writes
	competing := legacy
	competing.Revision++
	competing.Name = "Concurrent update"
	competing.Digest, err = pageTemplateDigest(competing)
	if err != nil {
		t.Fatal(err)
	}
	competingValue, err := pageTemplateModuleDataValue(competing)
	if err != nil {
		t.Fatal(err)
	}
	store.beforeNextBatch = func(ctx context.Context) error {
		return base.Batch(ctx, []recorddata.RecordMutation{{
			Key: websiterepo.PageTemplateKey(legacy.ID), ExpectedRevision: 1, Value: competingValue,
		}})
	}
	_, err = service.MigratePageTemplateShell(ctx, websiteapi.MigratePageTemplateShellRequest{
		TemplateID: legacy.ID, ExpectedRevision: legacy.Revision,
		ExpectedShellDraftRevision: shell.DraftRevision, ExpectedShellDraftDigest: shell.DraftDigest,
	})
	if !errors.Is(err, websiteapi.ErrConflict) {
		t.Fatalf("migration racing a competing template write = %v, want conflict", err)
	}
	if base.writes != beforeRaceWrites+1 {
		t.Fatalf("CAS race wrote beyond the competing template update: %d -> %d", beforeRaceWrites, base.writes)
	}
	current, _, err := service.loadPageTemplate(ctx, legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Name != competing.Name || current.Revision != competing.Revision || current.Configuration.SchemaVersion != pageTemplateLegacyVersion {
		t.Fatalf("migration overwrote competing template: %#v", current)
	}

	retried, err := service.MigratePageTemplateShell(ctx, websiteapi.MigratePageTemplateShellRequest{
		TemplateID: current.ID, ExpectedRevision: current.Revision,
		ExpectedShellDraftRevision: shell.DraftRevision, ExpectedShellDraftDigest: shell.DraftDigest,
	})
	if err != nil {
		t.Fatalf("retry with refreshed template revision: %v", err)
	}
	if retried.Name != competing.Name || retried.Revision != competing.Revision+1 || retried.Configuration.SchemaVersion != pageTemplateConfigVersion || retried.Configuration.DocumentShell == nil {
		t.Fatalf("retry did not migrate the competing template revision: %#v", retried)
	}
}

func TestMigratePageTemplateShellExplicitlyUpgradesStoredV1(t *testing.T) {
	store := newShellTestStore()
	service, ctx := newShellTestService(t, store)
	configuration := legacyTemplateConfiguration(t)
	configuration.SchemaVersion = 1
	configuration.CustomFields = nil
	configuration.Payload.Config = json.RawMessage(`{"format_version":3,"page":{"id":"template-page","name":"Legacy","placements":[]}}`)
	legacy := persistLegacyTemplate(t, store, 2, configuration)
	shell, err := service.GetDocumentShell(ctx)
	if err != nil {
		t.Fatal(err)
	}

	migrated, err := service.MigratePageTemplateShell(ctx, websiteapi.MigratePageTemplateShellRequest{
		TemplateID: legacy.ID, ExpectedRevision: legacy.Revision,
		ExpectedShellDraftRevision: shell.DraftRevision, ExpectedShellDraftDigest: shell.DraftDigest,
	})
	if err != nil {
		t.Fatalf("migrate stored v1 template: %v", err)
	}
	if migrated.Revision != legacy.Revision+1 || migrated.Configuration.SchemaVersion != 3 || migrated.Configuration.DocumentShell == nil ||
		migrated.Configuration.CustomFields == nil || len(migrated.Configuration.CustomFields.Schema) != 0 || len(migrated.Configuration.CustomFields.Values) != 0 {
		t.Fatalf("v1 migration did not preserve the explicit empty-field upcast: %#v", migrated)
	}
}

func TestPageTemplateShellAcceptance(t *testing.T) {
	t.Run("TEMPLATE-SHELL-001", func(t *testing.T) {
		TestPageTemplateConfigurationV3KeepsAnIndependentValidatedDocumentShell(t)
		TestPageTemplateDigestChangesWhenOnlyTheShellSnapshotChanges(t)
	})
	t.Run("TEMPLATE-SHELL-002", func(t *testing.T) {
		TestMigratePageTemplateShellPreservesPageAndCustomFields(t)
		TestMigratePageTemplateShellExplicitlyUpgradesStoredV1(t)
	})
	t.Run("TEMPLATE-SHELL-003", func(t *testing.T) {
		TestMigratePageTemplateShellRejectsStaleTemplateOrShellPinsWithoutWrites(t)
		TestMigratePageTemplateShellCASRacePreservesCompetingTemplateAndRetries(t)
	})
	t.Run("TEMPLATE-SHELL-004", func(t *testing.T) {
		store := newShellTestStore()
		service, ctx := newShellTestService(t, store)
		globalConfiguration := documentshell.Standard()
		globalConfiguration.Head = append(globalConfiguration.Head, documentshell.HeadNode{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#111111"})
		globalBefore, err := service.SaveDocumentShell(ctx, websiteapi.SaveDocumentShellRequest{
			ExpectedRevision: 0, IdempotencyKey: "template-shell-global-save-0001", Configuration: globalConfiguration,
		})
		if err != nil {
			t.Fatal(err)
		}

		configuration := legacyTemplateConfiguration(t)
		configuration.SchemaVersion = 3
		templateConfiguration := documentshell.Standard()
		templateConfiguration.Head = append(templateConfiguration.Head, documentshell.HeadNode{Kind: documentshell.HeadMeta, Name: "theme-color", Content: "#222222"})
		configuration.DocumentShell = &templateConfiguration
		template, err := service.CreatePageTemplate(ctx, websiteapi.CreatePageTemplateRequest{
			Name: "Shell snapshot", Description: "Page and shell are separate", Configuration: configuration,
			IdempotencyKey: "template-shell-create-0001",
		})
		if err != nil {
			t.Fatal(err)
		}
		if template.Configuration.DocumentShell == nil || template.Configuration.DocumentShell.Head[1].Content == globalBefore.Configuration.Head[1].Content {
			t.Fatalf("template did not retain its independent shell snapshot: %#v", template.Configuration.DocumentShell)
		}

		page, err := service.CreatePage(ctx, websiteapi.CreatePageRequest{
			Name: "Materialized", TemplateID: template.ID, TemplateRevision: template.Revision,
			IdempotencyKey: "template-shell-page-create-0001",
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.ApplyPageTemplate(ctx, websiteapi.ApplyPageTemplateRequest{
			PageID: page.ID, TemplateID: template.ID, TemplateRevision: template.Revision,
			ExpectedSnapshotID: page.LatestSnapshotID, ExpectedSnapshotRevision: 1,
			Confirmed: true, IdempotencyKey: "template-shell-page-apply-0001",
		})
		if err != nil {
			t.Fatal(err)
		}
		globalAfter, err := service.GetDocumentShell(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if globalAfter.DraftRevision != globalBefore.DraftRevision || globalAfter.DraftDigest != globalBefore.DraftDigest {
			t.Fatalf("template materialization/application changed global shell: before=%#v after=%#v", globalBefore, globalAfter)
		}
	})
}
