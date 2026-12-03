package composition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	contentapi "github.com/Zubrium/cdn/engines/content/presentation"
	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	"github.com/google/uuid"
)

// websiteProjectionAPI is the narrow read-only Website capability used by the
// trusted Content projection provider. All calls use the authenticated service
// context captured at composition startup, never a request context.
type websiteProjectionAPI interface {
	GetSnapshot(context.Context, string) (websiteapi.Snapshot, error)
	GetContentModel(context.Context) (websiteapi.ContentModel, error)
	GetPagePlacementProjection(context.Context, string, string) (websiteapi.PagePlacementProjection, error)
	GetFeatureVersion(context.Context, string, string) (websiteapi.FeatureVersion, error)
}

type websitePageLookupAPI interface {
	GetPage(context.Context, string) (websiteapi.Page, error)
}

type websiteContentProjectionProvider struct {
	website websiteProjectionAPI
	ctx     context.Context
	locale  string
}

func newWebsiteContentProjectionProvider(website websiteProjectionAPI, ctx context.Context, locale string) (*websiteContentProjectionProvider, error) {
	if website == nil || ctx == nil || locale == "" {
		return nil, errors.New("Content projection dependencies are not initialized")
	}
	return &websiteContentProjectionProvider{website: website, ctx: ctx, locale: locale}, nil
}

func (provider *websiteContentProjectionProvider) GetContentProjections(ctx context.Context, pageSnapshotID string) (contentapi.Projections, error) {
	return provider.GetContentProjectionsForLocale(ctx, pageSnapshotID, provider.locale)
}

// GetContentProjectionsForPage resolves the current ready structural revision
// inside the Website-owned projection worker. Admin callers request this
// capability through the ContentProjection workflow bridge.
func (provider *websiteContentProjectionProvider) GetContentProjectionsForPage(ctx context.Context, pageID, locale string) (contentapi.Projections, error) {
	if provider == nil || provider.website == nil || provider.ctx == nil || ctx == nil || locale == "" || pageID == "" {
		return contentapi.Projections{}, contentapi.ErrUnavailable
	}
	pageAPI, supported := provider.website.(websitePageLookupAPI)
	if !supported {
		return contentapi.Projections{}, contentapi.ErrUnavailable
	}
	parsed, err := uuid.Parse(pageID)
	if err != nil || parsed.String() != pageID {
		return contentapi.Projections{}, contentapi.ErrInvalid
	}
	page, err := pageAPI.GetPage(provider.ctx, pageID)
	if err != nil {
		return contentapi.Projections{}, fmt.Errorf("load Website page for Content selection: %w", err)
	}
	if page.ID != pageID || page.LifecycleState != "active" || page.LatestSnapshotState != "ready" || page.LatestSnapshotID == "" {
		return contentapi.Projections{}, contentapi.ErrNotFound
	}
	return provider.getContentProjectionsForLocaleAllowState(ctx, page.LatestSnapshotID, locale, false)
}

func (provider *websiteContentProjectionProvider) GetContentProjectionsForLocale(ctx context.Context, pageSnapshotID, locale string) (contentapi.Projections, error) {
	return provider.getContentProjectionsForLocaleAllowState(ctx, pageSnapshotID, locale, false)
}

func (provider *websiteContentProjectionProvider) getContentProjectionsForLocaleAllowState(ctx context.Context, pageSnapshotID, locale string, allowProvisioning bool) (contentapi.Projections, error) {
	if provider == nil || provider.website == nil || provider.ctx == nil || ctx == nil || locale == "" {
		return contentapi.Projections{}, contentapi.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return contentapi.Projections{}, err
	}
	if err := provider.ctx.Err(); err != nil {
		return contentapi.Projections{}, err
	}
	model, err := provider.website.GetContentModel(provider.ctx)
	if err != nil {
		return contentapi.Projections{}, fmt.Errorf("load content model: %w", err)
	}
	contentModel := contentapi.ContentModelProjection{
		Version: model.Version, ModelRevision: model.ModelRevision, Digest: model.Digest, DataModel: model.DataModel,
	}
	if !contentModel.VerifyDigest() {
		return contentapi.Projections{}, fmt.Errorf("%w: invalid content model projection", contentapi.ErrUnavailable)
	}
	if pageSnapshotID == "" {
		projections := contentapi.Projections{ContentModel: contentModel, Locale: locale}
		if !projections.VerifyScope("") {
			return contentapi.Projections{}, fmt.Errorf("%w: system model projection verification failed", contentapi.ErrUnavailable)
		}
		return projections, nil
	}
	parsed, err := uuid.Parse(pageSnapshotID)
	if err != nil || parsed.String() != pageSnapshotID {
		return contentapi.Projections{}, fmt.Errorf("%w: non-canonical page snapshot ID", contentapi.ErrInvalid)
	}
	snapshot, err := provider.website.GetSnapshot(provider.ctx, pageSnapshotID)
	if err != nil {
		return contentapi.Projections{}, fmt.Errorf("load snapshot: %w", err)
	}
	if snapshot.PageID == "" || (snapshot.State != "ready" && !(allowProvisioning && snapshot.State == "provisioning")) {
		return contentapi.Projections{}, fmt.Errorf("%w: page snapshot is not ready", contentapi.ErrNotFound)
	}
	if err := ctx.Err(); err != nil {
		return contentapi.Projections{}, err
	}
	page, err := provider.website.GetPagePlacementProjection(provider.ctx, snapshot.PageID, pageSnapshotID)
	if err != nil {
		return contentapi.Projections{}, fmt.Errorf("load page placement: %w", err)
	}
	if page.PageSnapshotID != pageSnapshotID || page.PageID != snapshot.PageID || (page.State != "ready" && !(allowProvisioning && page.State == "provisioning")) {
		return contentapi.Projections{}, fmt.Errorf("%w: page placement projection scope or state", contentapi.ErrNotFound)
	}
	placements, err := provider.buildPlacements(ctx, page.Placements, snapshot.FeaturePins)
	if err != nil {
		return contentapi.Projections{}, err
	}
	pageProjection := contentapi.PagePlacementProjection{
		Version: page.Version, PageID: page.PageID, PageSnapshotID: page.PageSnapshotID,
		Revision: page.Revision, Digest: page.Digest, State: page.State, Placements: placements,
	}
	digest, err := pageProjection.ComputeDigest()
	if err != nil {
		return contentapi.Projections{}, err
	}
	pageProjection.Digest = digest
	projections := contentapi.Projections{ContentModel: contentModel, Page: pageProjection, Locale: locale}
	if !projections.VerifyScope(pageSnapshotID) {
		return contentapi.Projections{}, fmt.Errorf("%w: projected scope verification failed", contentapi.ErrUnavailable)
	}
	return projections, nil
}

func (provider *websiteContentProjectionProvider) buildPlacements(ctx context.Context, source []websiteapi.PagePlacement, pins map[string]string) ([]contentapi.Placement, error) {
	placements := make([]contentapi.Placement, 0, len(source))
	for _, placement := range source {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pin, pinned := pins[placement.FeatureKey]
		if !pinned || pin == "" || placement.Version != pin {
			return nil, fmt.Errorf("%w: placement %s is not pinned to its feature version", contentapi.ErrInvalid, placement.FeatureKey)
		}
		feature, err := provider.website.GetFeatureVersion(provider.ctx, placement.FeatureKey, pin)
		if err != nil {
			return nil, fmt.Errorf("load feature version: %w", err)
		}
		if feature.FeatureID != placement.FeatureKey || feature.Version != pin || feature.State != "ready" {
			return nil, fmt.Errorf("%w: feature version %s@%s is not ready", contentapi.ErrNotFound, placement.FeatureKey, pin)
		}
		files := make(map[string]struct{}, len(feature.Files))
		for name := range feature.Files {
			files[name] = struct{}{}
		}
		manifest, err := featureruntime.ValidateManifest(feature.Manifest, files)
		if err != nil {
			return nil, fmt.Errorf("%w: %s@%s manifest: %v", contentapi.ErrUnavailable, placement.FeatureKey, pin, err)
		}
		if manifest.Key != placement.FeatureKey || manifest.Version != pin {
			return nil, fmt.Errorf("%w: manifest identity does not match %s@%s", contentapi.ErrInvalid, placement.FeatureKey, pin)
		}
		kinds, err := dataInputKinds(manifest.DataInputs)
		if err != nil {
			return nil, err
		}
		mediaAccepts, err := dataInputMediaAccepts(manifest.DataInputs)
		if err != nil {
			return nil, err
		}
		inputs := make([]contentapi.PlacementInput, 0, len(placement.Bindings))
		for _, binding := range placement.Bindings {
			kind, known := kinds[binding.InputKey]
			if !known || binding.EntityID == "" {
				return nil, fmt.Errorf("%w: unknown or unbound data input %q", contentapi.ErrInvalid, binding.InputKey)
			}
			input := contentapi.PlacementInput{InputKey: binding.InputKey, Kind: kind, EntityID: binding.EntityID}
			switch kind {
			case "scalar":
				if binding.FieldID == "" || len(binding.Fields) != 0 || binding.Lookup != nil {
					return nil, fmt.Errorf("%w: scalar input %q must bind one direct field", contentapi.ErrInvalid, binding.InputKey)
				}
				input.Fields = []contentapi.PlacementField{{InputPath: "value", FieldID: binding.FieldID, MediaAccept: mediaAccepts[binding.InputKey+"\x00"]}}
			case "record", "collection":
				if binding.FieldID != "" || len(binding.Fields) == 0 {
					return nil, fmt.Errorf("%w: %s input %q requires field bindings", contentapi.ErrInvalid, kind, binding.InputKey)
				}
				input.Fields = make([]contentapi.PlacementField, 0, len(binding.Fields))
				for _, field := range binding.Fields {
					if field.InputPath == "" || field.FieldID == "" {
						return nil, fmt.Errorf("%w: incomplete field binding for %q", contentapi.ErrInvalid, binding.InputKey)
					}
					input.Fields = append(input.Fields, contentapi.PlacementField{InputPath: field.InputPath, FieldID: field.FieldID, MediaAccept: mediaAccepts[binding.InputKey+"\x00"+strings.TrimPrefix(field.InputPath, "/")]})
				}
				if binding.Lookup != nil {
					input.Lookup = &contentapi.PlacementInputLookup{Argument: binding.Lookup.Argument, FieldID: binding.Lookup.FieldID}
				}
			default:
				return nil, fmt.Errorf("%w: unsupported data input kind %q", contentapi.ErrInvalid, kind)
			}
			if binding.DetailSEO != nil && binding.FieldID == "" && len(binding.Fields) == 0 && binding.Lookup == nil {
				return nil, fmt.Errorf("%w: detail SEO binding for %q has no converted input", contentapi.ErrInvalid, binding.InputKey)
			}
			inputs = append(inputs, input)
		}
		placements = append(placements, contentapi.Placement{
			ID: placement.ID, PageID: placement.PageID, PageName: placement.PageName,
			FeatureKey: placement.FeatureKey, FeatureName: placement.FeatureName,
			Version: placement.Version, Inputs: inputs,
		})
	}
	return placements, nil
}

func dataInputKinds(rawInputs []json.RawMessage) (map[string]string, error) {
	kinds := make(map[string]string, len(rawInputs))
	for _, raw := range rawInputs {
		var input struct {
			Key  string `json:"key"`
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, fmt.Errorf("%w: dataInput metadata: %v", contentapi.ErrInvalid, err)
		}
		if input.Key == "" {
			return nil, fmt.Errorf("%w: dataInput key is empty", contentapi.ErrInvalid)
		}
		if input.Kind != "scalar" && input.Kind != "record" && input.Kind != "collection" {
			return nil, fmt.Errorf("%w: dataInput %q has unsupported kind %q", contentapi.ErrInvalid, input.Key, input.Kind)
		}
		if _, exists := kinds[input.Key]; exists {
			return nil, fmt.Errorf("%w: duplicate dataInput key %q", contentapi.ErrInvalid, input.Key)
		}
		kinds[input.Key] = input.Kind
	}
	return kinds, nil
}

var _ contentapi.ProjectionsProvider = (*websiteContentProjectionProvider)(nil)

// dataInputMediaAccepts is populated only from a validated, pinned manifest.
func dataInputMediaAccepts(rawInputs []json.RawMessage) (map[string]string, error) {
	result := make(map[string]string)
	for _, raw := range rawInputs {
		var input struct {
			Key     string `json:"key"`
			Profile struct {
				Media *struct {
					Accept string `json:"accept"`
				} `json:"x-media"`
			} `json:"profile"`
			Fields []struct {
				Path    string `json:"path"`
				Profile struct {
					Media *struct {
						Accept string `json:"accept"`
					} `json:"x-media"`
				} `json:"profile"`
			} `json:"fields"`
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, fmt.Errorf("%w: invalid input media metadata", contentapi.ErrInvalid)
		}
		if input.Profile.Media != nil {
			result[input.Key+"\x00"] = input.Profile.Media.Accept
		}
		for _, field := range input.Fields {
			if field.Profile.Media != nil {
				result[input.Key+"\x00"+strings.TrimPrefix(field.Path, "/")] = field.Profile.Media.Accept
			}
		}
	}
	return result, nil
}
