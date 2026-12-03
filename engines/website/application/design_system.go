package application

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"slices"

	"github.com/Zubrium/cdn/engines/website/application/platform"
	"github.com/Zubrium/cdn/engines/website/features/design"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
)

func (s *Service) GetSnapshotDesignSystem(ctx context.Context, id string) (contracts.AdminWebsiteSnapshotDesignSystem, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return contracts.AdminWebsiteSnapshotDesignSystem{}, err
	}
	snapshot, _, _, err := s.findSnapshot(ctx, id)
	if err != nil {
		return contracts.AdminWebsiteSnapshotDesignSystem{}, err
	}
	definitions, err := s.snapshotFeatureTokens(ctx, snapshot.FeaturePins)
	if err != nil {
		return contracts.AdminWebsiteSnapshotDesignSystem{}, err
	}
	theme := designtokens.EmptyTheme()
	if snapshot.Payload.DesignSystem != nil {
		theme = *snapshot.Payload.DesignSystem
	}
	if _, err := design.CSS(theme, definitions); err != nil {
		return contracts.AdminWebsiteSnapshotDesignSystem{}, websiteapi.ErrUnavailable
	}
	return contracts.AdminWebsiteSnapshotDesignSystem{Snapshot: snapshot, DesignSystem: theme, FeatureTokens: definitions}, nil
}

func (s *Service) prepareSnapshotDesign(ctx context.Context, requested *designtokens.Theme, parent *websiteapi.Snapshot, pins map[string]string) (*designtokens.Theme, error) {
	if requested == nil && (parent == nil || parent.Payload.DesignSystem == nil) {
		return nil, nil
	}
	definitions, err := s.snapshotFeatureTokens(ctx, pins)
	if err != nil {
		return nil, err
	}
	if requested == nil {
		previous := definitions
		if !maps.Equal(parent.FeaturePins, pins) {
			previous, err = s.snapshotFeatureTokens(ctx, parent.FeaturePins)
			if err != nil {
				return nil, err
			}
		}
		inherited := design.Reconcile(*parent.Payload.DesignSystem, previous, definitions)
		requested = &inherited
	}
	if _, err := design.CSS(*requested, definitions); err != nil {
		return nil, fmt.Errorf("%w: %v", websiteapi.ErrInvalid, err)
	}
	if err := s.validateDesignFiles(ctx, *requested); err != nil {
		return nil, err
	}
	return requested, nil
}

func (s *Service) snapshotFeatureTokens(ctx context.Context, pins map[string]string) ([]designtokens.FeatureToken, error) {
	tokens := []designtokens.FeatureToken{}
	for _, key := range slices.Sorted(maps.Keys(pins)) {
		build, err := s.GetFeatureVersion(ctx, key, pins[key])
		if err != nil {
			return nil, err
		}
		// GetFeatureVersion already checks the full manifest against its archive.
		var manifest featureruntime.Manifest
		if err := json.Unmarshal(build.Manifest, &manifest); err != nil {
			return nil, websiteapi.ErrUnavailable
		}
		for _, definition := range manifest.DesignTokens {
			tokens = append(tokens, designtokens.FeatureToken{FeatureKey: key, FeatureName: manifest.Name, Definition: definition})
		}
	}
	return tokens, nil
}

func (s *Service) validateDesignFiles(ctx context.Context, theme designtokens.Theme) error {
	if len(theme.Fonts) == 0 && theme.BrandLogoMediaID == "" {
		return nil
	}
	if s.config.DesignFiles == nil {
		return websiteapi.ErrUnavailable
	}
	session, ok := importSession(ctx)
	if !ok {
		return websiteapi.ErrUnauthorized
	}
	contentType := func(id string) (string, error) {
		file, err := s.config.DesignFiles.StatFile(ctx, session, id)
		if err != nil {
			return "", mapCoreError(err)
		}
		kind, _, err := mime.ParseMediaType(file.ContentType)
		if err != nil || file.ID != id || file.Size <= 0 || !sha256HexPattern.MatchString(file.SHA256) {
			return "", websiteapi.ErrInvalid
		}
		return kind, nil
	}
	for _, font := range theme.Fonts {
		kind, err := contentType(font.MediaID)
		if err != nil {
			return err
		}
		if kind != "font/woff2" {
			return websiteapi.ErrInvalid
		}
	}
	if id := theme.BrandLogoMediaID; id != "" {
		kind, err := contentType(id)
		if err != nil {
			return err
		}
		switch kind {
		case "image/png", "image/jpeg", "image/webp":
		default:
			return websiteapi.ErrInvalid
		}
	}
	return nil
}
