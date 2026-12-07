package application

import (
	"context"
	"math"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
)

// MigratePageTemplateShell explicitly upgrades one legacy template from the
// exact global draft revision supplied by the caller. The template's page
// data is retained and its public revision/digest advance by one.
func (s *Service) MigratePageTemplateShell(ctx context.Context, request websiteapi.MigratePageTemplateShellRequest) (websiteapi.PageTemplate, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return websiteapi.PageTemplate{}, err
	}
	if !snapshotIDPattern.MatchString(request.TemplateID) || request.ExpectedRevision < 1 || request.ExpectedShellDraftRevision < 0 || !sha256HexPattern.MatchString(request.ExpectedShellDraftDigest) {
		return websiteapi.PageTemplate{}, websiteapi.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return websiteapi.PageTemplate{}, err
	}
	current, record, err := s.loadPageTemplate(ctx, request.TemplateID)
	if err != nil {
		return websiteapi.PageTemplate{}, err
	}
	if current.Revision != request.ExpectedRevision || current.Configuration.SchemaVersion != pageTemplateLegacyVersion {
		return websiteapi.PageTemplate{}, websiteapi.ErrConflict
	}
	shell, _, err := s.loadDocumentShellCurrent(ctx)
	if err != nil {
		return websiteapi.PageTemplate{}, err
	}
	if shell.DraftRevision != request.ExpectedShellDraftRevision || shell.DraftDigest != request.ExpectedShellDraftDigest {
		return websiteapi.PageTemplate{}, websiteapi.ErrConflict
	}
	if err := s.validateDocumentShellAssets(ctx, shell.Configuration); err != nil {
		return websiteapi.PageTemplate{}, err
	}
	if current.Revision == math.MaxInt64 {
		return websiteapi.PageTemplate{}, websiteapi.ErrUnavailable
	}
	configuration := current.Configuration
	configuration.SchemaVersion = pageTemplateConfigVersion
	documentShell := shell.Configuration
	configuration.DocumentShell = &documentShell
	configuration, err = validatePageTemplateConfiguration(configuration)
	if err != nil {
		return websiteapi.PageTemplate{}, websiteapi.ErrUnavailable
	}
	value := websiteapi.PageTemplate{
		ID: current.ID, Name: current.Name, Description: current.Description,
		Revision: current.Revision + 1, Configuration: configuration, UpdatedAt: time.Now().UTC(),
	}
	value.Digest, err = pageTemplateDigest(value)
	if err != nil {
		return websiteapi.PageTemplate{}, websiteapi.ErrUnavailable
	}
	moduleValue, err := pageTemplateModuleDataValue(value)
	if err != nil {
		return websiteapi.PageTemplate{}, err
	}
	if len(moduleValue.Payload) > s.store.MaxPayloadBytes() {
		return websiteapi.PageTemplate{}, websiteapi.ErrTooLarge
	}
	if err := s.store.Batch(ctx, []recorddata.RecordMutation{{
		Key: websiterepo.PageTemplateKey(request.TemplateID), ExpectedRevision: record.Revision, Value: moduleValue,
	}}); err != nil {
		return websiteapi.PageTemplate{}, mapCoreError(err)
	}
	return value, nil
}
