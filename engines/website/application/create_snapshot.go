package application

import recorddata "github.com/Zubrium/cdn/pkg/contracts"

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	"github.com/Zubrium/cdn/pkg/contracts/designtokens"
	wire "github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

var snapshotIdempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{16,128}$`)

const maxSnapshotConfigBytes = 8 << 20
const maxSnapshotMetadataBytes = 1 << 20

type snapshotCreateFingerprintInput struct {
	PageID             string                     `json:"page_id"`
	ParentID           string                     `json:"parent_id,omitempty"`
	Name               string                     `json:"name"`
	ExpectedRevision   int64                      `json:"expected_revision"`
	DetachFromTemplate bool                       `json:"detach_from_template,omitempty"`
	TemplateEnabled    *bool                      `json:"template_enabled,omitempty"`
	Payload            websiteapi.SnapshotPayload `json:"payload"`
}

type snapshotCreateReceipt struct {
	Fingerprint string `json:"fingerprint"`
	SnapshotID  string `json:"snapshot_id"`
}

type snapshotInitiatorRecord struct {
	PrincipalID string `json:"principal_id"`
}

func (s *Service) CreateSnapshot(ctx context.Context, request websiteapi.CreateSnapshotRequest) (websiteapi.Snapshot, error) {
	return s.createSnapshot(ctx, request, false)
}

func (s *Service) createSnapshot(ctx context.Context, request websiteapi.CreateSnapshotRequest, explicitUpgrade bool) (websiteapi.Snapshot, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return websiteapi.Snapshot{}, err
	}
	if !identifierPattern.MatchString(request.PageID) {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	pageRecordValue, pageRecord, err := s.loadPage(ctx, request.PageID)
	if err != nil {
		return websiteapi.Snapshot{}, err
	}
	request.PageID = pageRecordValue.ID
	if !validSnapshotName(request.Name) || !snapshotIdempotencyKeyPattern.MatchString(request.IdempotencyKey) ||
		!validJSONObjectWithin(request.Payload.Config, maxSnapshotConfigBytes) || !validDomainIndependentMetadata(request.Payload.Metadata) {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	if request.ParentID == "" {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	if !snapshotIDPattern.MatchString(request.ParentID) || request.ExpectedRevision < 1 {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	request.ParentID = strings.ToLower(request.ParentID)
	if config, ok, err := decodeFeaturePage(request.Payload.Config); ok {
		if err != nil || config.Page.ID != request.PageID {
			return websiteapi.Snapshot{}, websiteapi.ErrInvalid
		}
		if err := s.validateFeaturePage(ctx, config); err != nil {
			return websiteapi.Snapshot{}, err
		}
	} else if err != nil {
		return websiteapi.Snapshot{}, err
	} else {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	page, err := snapshotPageFromConfig(request.Payload.Config)
	if err != nil || (page.ID != "" && page.ID != request.PageID) {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	fingerprint, err := snapshotCreateFingerprint(request)
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}

	if existing, found, err := s.readSnapshotCreateReceipt(ctx, request.PageID, request.IdempotencyKey, fingerprint); err != nil {
		return websiteapi.Snapshot{}, err
	} else if found {
		return existing, nil
	}
	if s.store.MaxBatchSize() < 5 {
		return websiteapi.Snapshot{}, websiteapi.ErrTooLarge
	}
	if pageRecordValue.LifecycleState != "active" {
		return websiteapi.Snapshot{}, websiteapi.ErrConflict
	}
	if pageRecord.Revision == math.MaxInt64 {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	registryRecord, registryState, err := s.loadPageTreeRegistry(ctx, request.PageID)
	if err != nil {
		return websiteapi.Snapshot{}, err
	}
	registryState.LastSequence, err = s.ensurePageTreeSequence(ctx, request.PageID, registryState)
	if err != nil {
		return websiteapi.Snapshot{}, err
	}
	if registryState.LastSequence == math.MaxInt64 {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}

	var parent *websiteapi.Snapshot
	if request.ParentID != "" {
		value, record, err := s.snapshotInPage(ctx, request.PageID, request.ParentID)
		if err != nil {
			return websiteapi.Snapshot{}, err
		}
		if value.State != "ready" || record.Revision != request.ExpectedRevision {
			return websiteapi.Snapshot{}, websiteapi.ErrConflict
		}
		if pageRecordValue.LatestSnapshotID != request.ParentID {
			return websiteapi.Snapshot{}, websiteapi.ErrConflict
		}
		if err := validateFeaturePageTransition(value, request); err != nil {
			return websiteapi.Snapshot{}, err
		}
		parent = &value
	}
	var savedTree *wire.PageConfig
	if config, tree, err := decodeFeaturePage(request.Payload.Config); err != nil {
		return websiteapi.Snapshot{}, err
	} else if tree {
		var previous *wire.PageConfig
		if parent != nil && parent.Payload != nil {
			old, ok, decodeErr := decodeFeaturePage(parent.Payload.Config)
			if decodeErr != nil || !ok {
				return websiteapi.Snapshot{}, websiteapi.ErrConflict
			}
			previous = &old
		}
		if err := allocatePlacementIDs(&config, previous); err != nil {
			return websiteapi.Snapshot{}, err
		}
		if explicitUpgrade {
			if err := validatePinnedFeatureLibraries(ctx, s.store, config); err != nil {
				return websiteapi.Snapshot{}, err
			}
		} else if err := s.lockFeaturePage(ctx, &config, previous); err != nil {
			return websiteapi.Snapshot{}, err
		}
		request.Payload.Config, err = json.Marshal(config)
		if err != nil {
			return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
		}
		savedTree = &config
	}
	if request.TemplateEnabled != nil {
		if savedTree == nil {
			return websiteapi.Snapshot{}, websiteapi.ErrInvalid
		}
		if pageRecordValue.TemplateEnabled && !*request.TemplateEnabled {
			referenced, err := s.hasTemplateChildren(ctx, request.PageID)
			if err != nil {
				return websiteapi.Snapshot{}, err
			}
			if referenced {
				return websiteapi.Snapshot{}, websiteapi.ErrConflict
			}
		}
		pageRecordValue.TemplateEnabled = *request.TemplateEnabled
	}
	featurePins, err := featurePinsFromConfig(request.Payload.Config)
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrInvalid
	}
	request.Payload.DesignSystem, err = s.prepareSnapshotDesign(ctx, request.Payload.DesignSystem, parent, featurePins)
	if err != nil {
		return websiteapi.Snapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return websiteapi.Snapshot{}, err
	}
	snapshotID, err := randomUUID()
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	now := time.Now().UTC()
	state := "ready"
	if parent != nil {
		state = "provisioning"
	}
	snapshot := websiteapi.Snapshot{
		ID: snapshotID, PageID: request.PageID, ParentID: request.ParentID, Name: request.Name,
		Sequence: registryState.LastSequence + 1, Revision: 1, FeaturePins: featurePins, State: state, CreatedAt: now,
		Payload: cloneSnapshotPayload(request.Payload),
	}
	if parent != nil {
		snapshot.ParentName = parent.Name
		snapshot.ParentSequence = parent.Sequence
	}
	snapshot.Digest, err = snapshotContentDigest(snapshot)
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	snapshotPayload, err := json.Marshal(snapshot)
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	if len(snapshotPayload) > s.store.MaxPayloadBytes() {
		return websiteapi.Snapshot{}, websiteapi.ErrTooLarge
	}
	snapshotIndex, err := json.Marshal(map[string]any{
		"record_type": "snapshot", "snapshot_id": snapshot.ID, "page_id": snapshot.PageID, "state": state, "revision": int64(1), "parent_id": request.ParentID, "digest": snapshot.Digest,
	})
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	receipt := snapshotCreateReceipt{Fingerprint: fingerprint, SnapshotID: snapshot.ID}
	receiptPayload, err := json.Marshal(receipt)
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	receiptIndex, err := json.Marshal(map[string]any{
		"record_type": "snapshot_idempotency", "state": "created", "snapshot_id": snapshot.ID, "revision": int64(1),
	})
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	registryMutation, err := pageTreeRegistryMutation(request.PageID, registryRecord, snapshot.Sequence)
	if err != nil {
		return websiteapi.Snapshot{}, err
	}
	pageRecordValue.Name = snapshot.Name
	pageRecordValue.LatestSnapshotID = snapshot.ID
	pageRecordValue.LatestSnapshotState = snapshot.State
	pageValue, err := pageModuleDataValue(pageRecordValue, pageRecord.Revision+1)
	if err != nil {
		return websiteapi.Snapshot{}, err
	}
	snapshotRecordKey := snapshotKey(request.PageID, snapshot.ID)
	initiatorKey := websiterepo.SnapshotInitiatorKey(snapshot.ID)
	receiptKey := snapshotCreateReceiptKey(request.PageID, request.IdempotencyKey)
	initiatorID := principalIDFromContext(ctx)
	if !validPrincipalUUID(initiatorID) {
		return websiteapi.Snapshot{}, websiteapi.ErrUnauthorized
	}
	initiatorPayload, err := json.Marshal(snapshotInitiatorRecord{PrincipalID: initiatorID})
	if err != nil {
		return websiteapi.Snapshot{}, websiteapi.ErrUnavailable
	}
	mutations := []recorddata.RecordMutation{
		{Key: snapshotRecordKey, ExpectedRevision: 0, Value: &recorddata.RecordValue{Payload: snapshotPayload, PayloadVersion: 1, IndexData: snapshotIndex}},
		{Key: initiatorKey, ExpectedRevision: 0, Value: &recorddata.RecordValue{
			Payload: initiatorPayload, PayloadVersion: 1, IndexData: json.RawMessage(`{}`),
		}},
		{Key: receiptKey, ExpectedRevision: 0, Value: &recorddata.RecordValue{Payload: receiptPayload, PayloadVersion: 1, IndexData: receiptIndex}},
		registryMutation,
		{Key: websiterepo.PageKey(request.PageID), ExpectedRevision: pageRecord.Revision, Value: pageValue},
	}
	if savedTree != nil {
		fence, err := s.templateParentFence(ctx, *savedTree)
		if err != nil {
			return websiteapi.Snapshot{}, err
		}
		if fence != nil {
			mutations = append(mutations, *fence)
		}
	}
	if len(mutations) > s.store.MaxBatchSize() {
		return websiteapi.Snapshot{}, websiteapi.ErrTooLarge
	}
	if err := s.store.Batch(ctx, mutations); err != nil {
		mapped := mapCoreError(err)
		if errors.Is(mapped, websiteapi.ErrConflict) {
			if existing, found, readErr := s.readSnapshotCreateReceipt(ctx, request.PageID, request.IdempotencyKey, fingerprint); readErr != nil {
				return websiteapi.Snapshot{}, readErr
			} else if found {
				return existing, nil
			}
		}
		return websiteapi.Snapshot{}, mapped
	}
	created, _, err := s.snapshotInPage(ctx, request.PageID, snapshot.ID)
	if err != nil {
		return websiteapi.Snapshot{}, err
	}
	return created, nil
}

func validDomainIndependentMetadata(raw json.RawMessage) bool {
	if !validJSONObjectWithin(raw, maxSnapshotMetadataBytes) || !validatePageCustomFieldsMetadata(raw) {
		return false
	}
	var metadata map[string]json.RawMessage
	if json.Unmarshal(raw, &metadata) != nil || hasDomainBoundMetadataKey(metadata) {
		return false
	}
	pagesRaw, exists := metadata["pages"]
	if !exists {
		return true
	}
	var pages map[string]json.RawMessage
	if json.Unmarshal(pagesRaw, &pages) != nil {
		return true
	}
	for _, pageRaw := range pages {
		var page map[string]json.RawMessage
		if json.Unmarshal(pageRaw, &page) == nil && hasDomainBoundMetadataKey(page) {
			return false
		}
	}
	return true
}

func hasDomainBoundMetadataKey(fields map[string]json.RawMessage) bool {
	for key := range fields {
		normalized := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(key))
		switch normalized {
		case "canonicaldomain", "canonicalorigin", "canonicalurl", "domain", "domains", "hostname", "publicdomain", "publicorigin", "publicurl":
			return true
		}
	}
	return false
}

func (s *Service) readSnapshotCreateReceipt(ctx context.Context, pageID, idempotencyKey, fingerprint string) (websiteapi.Snapshot, bool, error) {
	key := snapshotCreateReceiptKey(pageID, idempotencyKey)
	record, err := s.store.Get(ctx, key)
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return websiteapi.Snapshot{}, false, nil
		}
		return websiteapi.Snapshot{}, false, mapCoreError(err)
	}
	var receipt snapshotCreateReceipt
	var index struct {
		RecordType string `json:"record_type"`
		State      string `json:"state"`
		SnapshotID string `json:"snapshot_id"`
		Revision   int64  `json:"revision"`
	}
	if record.PayloadVersion != 1 || record.Revision < 1 || json.Unmarshal(record.Payload, &receipt) != nil || json.Unmarshal(record.IndexData, &index) != nil ||
		index.RecordType != "snapshot_idempotency" || index.State != "created" || index.Revision < 1 || index.SnapshotID != receipt.SnapshotID ||
		!snapshotIDPattern.MatchString(receipt.SnapshotID) || !sha256HexPattern.MatchString(receipt.Fingerprint) {
		return websiteapi.Snapshot{}, false, websiteapi.ErrUnavailable
	}
	if receipt.Fingerprint != fingerprint {
		return websiteapi.Snapshot{}, false, websiteapi.ErrConflict
	}
	snapshot, _, err := s.snapshotInPage(ctx, pageID, receipt.SnapshotID)
	if err != nil {
		if errors.Is(err, websiteapi.ErrNotFound) {
			return websiteapi.Snapshot{}, false, websiteapi.ErrConflict
		}
		return websiteapi.Snapshot{}, false, err
	}
	return snapshot, true, nil
}

func (s *Service) maxSnapshotSequence(ctx context.Context, pageID string) (int64, error) {
	selectors := []recorddata.RecordSelector{
		{Field: "record_type", Operator: recorddata.RecordSelectorEqual, Values: []any{"snapshot"}},
		{Field: "page_id", Operator: recorddata.RecordSelectorEqual, Values: []any{pageID}},
	}
	after := ""
	var maximum int64
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		keys, records, next, err := s.store.List(ctx, snapshotsNamespace, "global", "global", after, selectors, s.store.MaxPageSize())
		if err != nil {
			return 0, mapCoreError(err)
		}
		if len(keys) != len(records) {
			return 0, websiteapi.ErrUnavailable
		}
		for i, record := range records {
			snapshot, err := decodeSnapshotRecord(keys[i], record)
			if err != nil {
				return 0, err
			}
			if snapshot.Sequence > maximum {
				maximum = snapshot.Sequence
			}
		}
		if next == "" {
			return maximum, nil
		}
		if next == after {
			return 0, websiteapi.ErrUnavailable
		}
		after = next
	}
}

func snapshotCreateFingerprint(request websiteapi.CreateSnapshotRequest) (string, error) {
	canonicalPayload := request.Payload
	var err error
	if canonicalPayload.Config, err = canonicalJSONObject(request.Payload.Config); err != nil {
		return "", err
	}
	if canonicalPayload.Metadata, err = canonicalJSONObject(request.Payload.Metadata); err != nil {
		return "", err
	}
	data, err := json.Marshal(snapshotCreateFingerprintInput{
		PageID: request.PageID, ParentID: request.ParentID, Name: request.Name,
		ExpectedRevision: request.ExpectedRevision, DetachFromTemplate: request.DetachFromTemplate,
		TemplateEnabled: request.TemplateEnabled, Payload: canonicalPayload,
	})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func canonicalJSONObject(raw json.RawMessage) (json.RawMessage, error) {
	if !validJSONObject(raw) {
		return nil, websiteapi.ErrInvalid
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func snapshotContentDigest(snapshot websiteapi.Snapshot) (string, error) {
	if snapshot.Payload == nil {
		return "", websiteapi.ErrInvalid
	}
	config, err := canonicalJSONObject(snapshot.Payload.Config)
	if err != nil {
		return "", err
	}
	metadata, err := canonicalJSONObject(snapshot.Payload.Metadata)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(struct {
		ID             string            `json:"id"`
		PageID         string            `json:"page_id"`
		ParentID       string            `json:"parent_id,omitempty"`
		ParentName     string            `json:"parent_name,omitempty"`
		ParentSequence int64             `json:"parent_sequence,omitempty"`
		Name           string            `json:"name"`
		Sequence       int64             `json:"sequence"`
		FeaturePins    map[string]string `json:"feature_pins"`
		Payload        struct {
			Config       json.RawMessage     `json:"config"`
			Metadata     json.RawMessage     `json:"metadata"`
			DesignSystem *designtokens.Theme `json:"designSystem,omitempty"`
		} `json:"payload"`
	}{
		ID: snapshot.ID, PageID: snapshot.PageID, ParentID: snapshot.ParentID,
		ParentName: snapshot.ParentName, ParentSequence: snapshot.ParentSequence,
		Name: snapshot.Name, Sequence: snapshot.Sequence, FeaturePins: snapshot.FeaturePins,
		Payload: struct {
			Config       json.RawMessage     `json:"config"`
			Metadata     json.RawMessage     `json:"metadata"`
			DesignSystem *designtokens.Theme `json:"designSystem,omitempty"`
		}{Config: config, Metadata: metadata, DesignSystem: snapshot.Payload.DesignSystem},
	})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func validJSONObjectWithin(raw json.RawMessage, maximum int) bool {
	return len(raw) <= maximum && validJSONObject(raw)
}

func cloneSnapshotPayload(payload websiteapi.SnapshotPayload) *websiteapi.SnapshotPayload {
	return &websiteapi.SnapshotPayload{
		Config: append(json.RawMessage(nil), payload.Config...), Metadata: append(json.RawMessage(nil), payload.Metadata...),
		DesignSystem: payload.DesignSystem,
	}
}

func snapshotCreateReceiptKey(pageID, idempotencyKey string) recorddata.RecordKey {
	digest := sha256.Sum256([]byte(idempotencyKey))
	return recorddata.RecordKey{Namespace: snapshotsNamespace, ScopeType: "global", ScopeID: "global",
		RecordKey: "idempotency/" + pageID + "/" + hex.EncodeToString(digest[:])}
}

func randomUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	var text [36]byte
	hex.Encode(text[0:8], value[0:4])
	text[8] = '-'
	hex.Encode(text[9:13], value[4:6])
	text[13] = '-'
	hex.Encode(text[14:18], value[6:8])
	text[18] = '-'
	hex.Encode(text[19:23], value[8:10])
	text[23] = '-'
	hex.Encode(text[24:36], value[10:16])
	return string(text[:]), nil
}

var sha256HexPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
