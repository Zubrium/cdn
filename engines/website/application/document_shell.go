package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"mime"
	"time"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/documentshell"
)

type documentShellCurrent struct {
	RecordType        string    `json:"record_type"`
	DraftRevision     int64     `json:"draft_revision"`
	DraftDigest       string    `json:"draft_digest"`
	PublishedRevision int64     `json:"published_revision"`
	PublishedDigest   string    `json:"published_digest"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type documentShellRevision struct {
	RecordType    string                      `json:"record_type"`
	Revision      int64                       `json:"revision"`
	Digest        string                      `json:"digest"`
	Configuration documentshell.DocumentShell `json:"configuration"`
	CreatedAt     time.Time                   `json:"created_at"`
}

type documentShellSaveReceipt struct {
	Fingerprint string `json:"fingerprint"`
	Revision    int64  `json:"revision"`
	Digest      string `json:"digest"`
}

type documentShellPublishReceipt struct {
	Fingerprint       string `json:"fingerprint"`
	PublishedRevision int64  `json:"published_revision"`
	PublishedDigest   string `json:"published_digest"`
}

func (s *Service) GetDocumentShell(ctx context.Context) (websiteapi.DocumentShell, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelRead); err != nil {
		return websiteapi.DocumentShell{}, err
	}
	current, _, err := s.loadDocumentShellCurrent(ctx)
	if err != nil {
		return websiteapi.DocumentShell{}, err
	}
	return current, nil
}

func (s *Service) SaveDocumentShell(ctx context.Context, request websiteapi.SaveDocumentShellRequest) (websiteapi.DocumentShell, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return websiteapi.DocumentShell{}, err
	}
	if request.ExpectedRevision < 0 || !snapshotIdempotencyKeyPattern.MatchString(request.IdempotencyKey) {
		return websiteapi.DocumentShell{}, websiteapi.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return websiteapi.DocumentShell{}, err
	}
	if err := documentshell.Validate(request.Configuration); err != nil {
		return websiteapi.DocumentShell{}, websiteapi.ErrInvalid
	}
	if err := s.validateDocumentShellAssets(ctx, request.Configuration); err != nil {
		return websiteapi.DocumentShell{}, err
	}
	digest, err := documentshell.Digest(request.Configuration)
	if err != nil {
		return websiteapi.DocumentShell{}, websiteapi.ErrInvalid
	}
	fingerprint, err := documentShellFingerprint(request.ExpectedRevision, request.Configuration)
	if err != nil {
		return websiteapi.DocumentShell{}, websiteapi.ErrUnavailable
	}
	if value, found, err := s.readDocumentShellReceipt(ctx, request.IdempotencyKey, fingerprint); err != nil {
		return websiteapi.DocumentShell{}, err
	} else if found {
		return value, nil
	}
	if s.store.MaxBatchSize() < 3 {
		return websiteapi.DocumentShell{}, websiteapi.ErrTooLarge
	}
	current, currentRecord, err := s.loadDocumentShellCurrent(ctx)
	if err != nil {
		return websiteapi.DocumentShell{}, err
	}
	if request.ExpectedRevision != current.DraftRevision {
		return websiteapi.DocumentShell{}, websiteapi.ErrConflict
	}
	if current.DraftRevision == math.MaxInt64 {
		return websiteapi.DocumentShell{}, websiteapi.ErrUnavailable
	}
	nextRevision := current.DraftRevision + 1
	now := time.Now().UTC()
	version := documentShellRevision{RecordType: "document_shell_revision", Revision: nextRevision, Digest: digest,
		Configuration: request.Configuration, CreatedAt: now}
	versionValue, err := documentShellRevisionValue(version)
	if err != nil {
		return websiteapi.DocumentShell{}, err
	}
	nextCurrent := documentShellCurrent{RecordType: "document_shell_current", DraftRevision: nextRevision, DraftDigest: digest,
		PublishedRevision: current.PublishedRevision, PublishedDigest: current.PublishedDigest, UpdatedAt: now}
	currentValue, err := documentShellCurrentValue(nextCurrent)
	if err != nil {
		return websiteapi.DocumentShell{}, err
	}
	receiptPayload, err := json.Marshal(documentShellSaveReceipt{Fingerprint: fingerprint, Revision: nextRevision, Digest: digest})
	if err != nil {
		return websiteapi.DocumentShell{}, websiteapi.ErrUnavailable
	}
	receiptIndex, _ := json.Marshal(map[string]any{"record_type": "document_shell_idempotency", "revision": nextRevision, "digest": digest})
	if len(receiptPayload) > s.store.MaxPayloadBytes() {
		return websiteapi.DocumentShell{}, websiteapi.ErrTooLarge
	}
	if len(versionValue.Payload) > s.store.MaxPayloadBytes() || len(currentValue.Payload) > s.store.MaxPayloadBytes() {
		return websiteapi.DocumentShell{}, websiteapi.ErrTooLarge
	}
	if err := s.store.Batch(ctx, []recorddata.RecordMutation{
		{Key: websiterepo.DocumentShellRevisionKey(nextRevision), ExpectedRevision: 0, Value: versionValue},
		{Key: websiterepo.DocumentShellCurrentKey(), ExpectedRevision: currentRecord.Revision, Value: currentValue},
		{Key: websiterepo.DocumentShellReceiptKey(request.IdempotencyKey), ExpectedRevision: 0, Value: &recorddata.RecordValue{Payload: receiptPayload, PayloadVersion: 1, IndexData: receiptIndex}},
	}); err != nil {
		mapped := mapCoreError(err)
		if errors.Is(mapped, websiteapi.ErrConflict) {
			if value, found, readErr := s.readDocumentShellReceipt(ctx, request.IdempotencyKey, fingerprint); readErr != nil {
				return websiteapi.DocumentShell{}, readErr
			} else if found {
				return value, nil
			}
		}
		return websiteapi.DocumentShell{}, mapped
	}
	return websiteapi.DocumentShell{DraftRevision: nextRevision, DraftDigest: digest, PublishedRevision: current.PublishedRevision,
		PublishedDigest: current.PublishedDigest, Configuration: request.Configuration, UpdatedAt: now}, nil
}

func (s *Service) PublishDocumentShell(ctx context.Context, request websiteapi.PublishDocumentShellRequest) (websiteapi.DocumentShell, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return websiteapi.DocumentShell{}, err
	}
	if request.ExpectedDraftRevision < 0 || request.ExpectedPublishedRevision < 0 ||
		!snapshotIdempotencyKeyPattern.MatchString(request.IdempotencyKey) {
		return websiteapi.DocumentShell{}, websiteapi.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return websiteapi.DocumentShell{}, err
	}
	fingerprint, err := documentShellPublishFingerprint(request.ExpectedDraftRevision, request.ExpectedPublishedRevision)
	if err != nil {
		return websiteapi.DocumentShell{}, websiteapi.ErrUnavailable
	}
	if value, found, err := s.readDocumentShellPublishReceipt(ctx, request.IdempotencyKey, fingerprint); err != nil {
		return websiteapi.DocumentShell{}, err
	} else if found {
		return value, nil
	}
	if s.store.MaxBatchSize() < 2 {
		return websiteapi.DocumentShell{}, websiteapi.ErrTooLarge
	}
	current, currentRecord, err := s.loadDocumentShellCurrent(ctx)
	if err != nil {
		return websiteapi.DocumentShell{}, err
	}
	if current.DraftRevision != request.ExpectedDraftRevision || current.PublishedRevision != request.ExpectedPublishedRevision || current.DraftRevision == 0 {
		return websiteapi.DocumentShell{}, websiteapi.ErrConflict
	}
	version, err := s.readDocumentShellRevision(ctx, current.DraftRevision)
	if err != nil || version.Digest != current.DraftDigest {
		return websiteapi.DocumentShell{}, websiteapi.ErrUnavailable
	}
	now := time.Now().UTC()
	updated := documentShellCurrent{RecordType: "document_shell_current", DraftRevision: current.DraftRevision,
		DraftDigest: current.DraftDigest, PublishedRevision: version.Revision, PublishedDigest: version.Digest, UpdatedAt: now}
	currentValue, err := documentShellCurrentValue(updated)
	if err != nil {
		return websiteapi.DocumentShell{}, err
	}
	receipt := documentShellPublishReceipt{Fingerprint: fingerprint, PublishedRevision: version.Revision, PublishedDigest: version.Digest}
	receiptPayload, err := json.Marshal(receipt)
	if err != nil {
		return websiteapi.DocumentShell{}, websiteapi.ErrUnavailable
	}
	receiptIndex, _ := json.Marshal(map[string]any{"record_type": "document_shell_publish_idempotency",
		"published_revision": receipt.PublishedRevision, "published_digest": receipt.PublishedDigest})
	if len(receiptPayload) > s.store.MaxPayloadBytes() || len(currentValue.Payload) > s.store.MaxPayloadBytes() {
		return websiteapi.DocumentShell{}, websiteapi.ErrTooLarge
	}
	if err := s.store.Batch(ctx, []recorddata.RecordMutation{
		{Key: websiterepo.DocumentShellCurrentKey(), ExpectedRevision: currentRecord.Revision, Value: currentValue},
		{Key: websiterepo.DocumentShellPublishReceiptKey(request.IdempotencyKey), ExpectedRevision: 0,
			Value: &recorddata.RecordValue{Payload: receiptPayload, PayloadVersion: 1, IndexData: receiptIndex}},
	}); err != nil {
		mapped := mapCoreError(err)
		if errors.Is(mapped, websiteapi.ErrConflict) {
			if value, found, readErr := s.readDocumentShellPublishReceipt(ctx, request.IdempotencyKey, fingerprint); readErr != nil {
				return websiteapi.DocumentShell{}, readErr
			} else if found {
				return value, nil
			}
		}
		return websiteapi.DocumentShell{}, mapped
	}
	return websiteapi.DocumentShell{DraftRevision: current.DraftRevision, DraftDigest: current.DraftDigest,
		PublishedRevision: version.Revision, PublishedDigest: version.Digest, Configuration: current.Configuration, UpdatedAt: now}, nil
}

// AuthorizeDocumentShellRetry confirms that a caller with Website write access
// may retry only the currently published shell and that the observed draft did
// not change while the Admin client prepared the action.
func (s *Service) AuthorizeDocumentShellRetry(ctx context.Context, publishedRevision, expectedDraftRevision int64) (websiteapi.DocumentShell, error) {
	if err := s.requireLevel(ctx, platform.AccessLevelWrite); err != nil {
		return websiteapi.DocumentShell{}, err
	}
	if publishedRevision < 0 || expectedDraftRevision < 0 {
		return websiteapi.DocumentShell{}, websiteapi.ErrInvalid
	}
	current, _, err := s.loadDocumentShellCurrent(ctx)
	if err != nil {
		return websiteapi.DocumentShell{}, err
	}
	if current.DraftRevision != expectedDraftRevision || current.PublishedRevision != publishedRevision {
		return websiteapi.DocumentShell{}, websiteapi.ErrConflict
	}
	return current, nil
}

func (s *Service) loadDocumentShellCurrent(ctx context.Context) (websiteapi.DocumentShell, recorddata.Record, error) {
	record, err := s.store.Get(ctx, websiterepo.DocumentShellCurrentKey())
	if err != nil {
		if !errors.Is(err, recorddata.ErrRecordNotFound) {
			return websiteapi.DocumentShell{}, recorddata.Record{}, mapCoreError(err)
		}
		configuration := documentshell.Standard()
		digest, digestErr := documentshell.Digest(configuration)
		if digestErr != nil {
			return websiteapi.DocumentShell{}, recorddata.Record{}, websiteapi.ErrUnavailable
		}
		return websiteapi.DocumentShell{DraftRevision: 0, DraftDigest: digest, PublishedRevision: 0,
			PublishedDigest: digest, Configuration: configuration}, recorddata.Record{}, nil
	}
	var stored documentShellCurrent
	var index struct {
		RecordType        string `json:"record_type"`
		Revision          int64  `json:"revision"`
		PublishedRevision int64  `json:"published_revision"`
		Digest            string `json:"digest"`
	}
	if record.PayloadVersion != 1 || record.Revision < 1 || json.Unmarshal(record.Payload, &stored) != nil ||
		json.Unmarshal(record.IndexData, &index) != nil || stored.RecordType != "document_shell_current" ||
		stored.DraftRevision < 1 || stored.PublishedRevision < 0 || stored.PublishedRevision > stored.DraftRevision ||
		!sha256HexPattern.MatchString(stored.DraftDigest) || !sha256HexPattern.MatchString(stored.PublishedDigest) ||
		stored.UpdatedAt.IsZero() || index.RecordType != stored.RecordType || index.Revision != stored.DraftRevision ||
		index.PublishedRevision != stored.PublishedRevision || index.Digest != stored.DraftDigest {
		return websiteapi.DocumentShell{}, recorddata.Record{}, websiteapi.ErrUnavailable
	}
	version, versionErr := s.readDocumentShellRevision(ctx, stored.DraftRevision)
	if versionErr != nil || version.Digest != stored.DraftDigest {
		return websiteapi.DocumentShell{}, recorddata.Record{}, websiteapi.ErrUnavailable
	}
	if stored.PublishedRevision == 0 {
		baseline, baselineErr := documentshell.Digest(documentshell.Standard())
		if baselineErr != nil || baseline != stored.PublishedDigest {
			return websiteapi.DocumentShell{}, recorddata.Record{}, websiteapi.ErrUnavailable
		}
	} else {
		published, publishedErr := s.readDocumentShellRevision(ctx, stored.PublishedRevision)
		if publishedErr != nil || published.Digest != stored.PublishedDigest {
			return websiteapi.DocumentShell{}, recorddata.Record{}, websiteapi.ErrUnavailable
		}
	}
	return websiteapi.DocumentShell{DraftRevision: stored.DraftRevision, DraftDigest: stored.DraftDigest,
		PublishedRevision: stored.PublishedRevision, PublishedDigest: stored.PublishedDigest,
		Configuration: version.Configuration, UpdatedAt: stored.UpdatedAt}, record, nil
}

func (s *Service) readDocumentShellRevision(ctx context.Context, revision int64) (documentShellRevision, error) {
	return readDocumentShellRevisionFromStore(ctx, s.store, revision)
}

func readDocumentShellRevisionFromStore(ctx context.Context, store RecordStore, revision int64) (documentShellRevision, error) {
	if revision < 1 || !validInterface(store) {
		return documentShellRevision{}, websiteapi.ErrInvalid
	}
	record, err := store.Get(ctx, websiterepo.DocumentShellRevisionKey(revision))
	if err != nil {
		return documentShellRevision{}, mapCoreError(err)
	}
	var value documentShellRevision
	var index struct {
		RecordType string `json:"record_type"`
		Revision   int64  `json:"revision"`
		Digest     string `json:"digest"`
	}
	if record.PayloadVersion != 1 || record.Revision < 1 || json.Unmarshal(record.Payload, &value) != nil ||
		json.Unmarshal(record.IndexData, &index) != nil || value.RecordType != "document_shell_revision" ||
		value.Revision != revision || !sha256HexPattern.MatchString(value.Digest) || value.CreatedAt.IsZero() ||
		index.RecordType != value.RecordType || index.Revision != revision || index.Digest != value.Digest ||
		documentshell.Validate(value.Configuration) != nil {
		return documentShellRevision{}, websiteapi.ErrUnavailable
	}
	digest, digestErr := documentshell.Digest(value.Configuration)
	if digestErr != nil || digest != value.Digest {
		return documentShellRevision{}, websiteapi.ErrUnavailable
	}
	return value, nil
}

// resolveDocumentShellBuildPin chooses the published shell for an ordinary
// build or reads one exact immutable revision for a durable shell publication.
// Revision zero is an explicit, read-only built-in configuration.
func resolveDocumentShellBuildPin(ctx context.Context, store RecordStore, requested *int64) (int64, string, documentshell.DocumentShell, error) {
	if !validInterface(store) {
		return 0, "", documentshell.DocumentShell{}, websiteapi.ErrUnavailable
	}
	var revision int64
	var expectedDigest string
	if requested != nil {
		if *requested < 0 {
			return 0, "", documentshell.DocumentShell{}, websiteapi.ErrInvalid
		}
		revision = *requested
	} else {
		currentRecord, err := store.Get(ctx, websiterepo.DocumentShellCurrentKey())
		if err != nil {
			if errors.Is(err, recorddata.ErrRecordNotFound) {
				shell := documentshell.Standard()
				digest, digestErr := documentshell.Digest(shell)
				if digestErr != nil {
					return 0, "", documentshell.DocumentShell{}, websiteapi.ErrUnavailable
				}
				return 0, digest, shell, nil
			}
			return 0, "", documentshell.DocumentShell{}, mapCoreError(err)
		}
		var current documentShellCurrent
		var index struct {
			RecordType        string `json:"record_type"`
			Revision          int64  `json:"revision"`
			PublishedRevision int64  `json:"published_revision"`
			Digest            string `json:"digest"`
		}
		if currentRecord.PayloadVersion != 1 || currentRecord.Revision < 1 ||
			json.Unmarshal(currentRecord.Payload, &current) != nil || json.Unmarshal(currentRecord.IndexData, &index) != nil ||
			current.RecordType != "document_shell_current" || current.DraftRevision < 1 || current.PublishedRevision < 0 ||
			current.PublishedRevision > current.DraftRevision || !sha256HexPattern.MatchString(current.DraftDigest) ||
			!sha256HexPattern.MatchString(current.PublishedDigest) || current.UpdatedAt.IsZero() ||
			index.RecordType != current.RecordType || index.Revision != current.DraftRevision ||
			index.PublishedRevision != current.PublishedRevision || index.Digest != current.DraftDigest {
			return 0, "", documentshell.DocumentShell{}, websiteapi.ErrUnavailable
		}
		revision, expectedDigest = current.PublishedRevision, current.PublishedDigest
	}
	if revision == 0 {
		shell := documentshell.Standard()
		digest, err := documentshell.Digest(shell)
		if err != nil || expectedDigest != "" && expectedDigest != digest {
			return 0, "", documentshell.DocumentShell{}, websiteapi.ErrUnavailable
		}
		return 0, digest, shell, nil
	}
	version, err := readDocumentShellRevisionFromStore(ctx, store, revision)
	if err != nil || expectedDigest != "" && version.Digest != expectedDigest {
		return 0, "", documentshell.DocumentShell{}, websiteapi.ErrUnavailable
	}
	return revision, version.Digest, version.Configuration, nil
}

func (s *Service) validateDocumentShellAssets(ctx context.Context, shell documentshell.DocumentShell) error {
	references, err := documentshell.AssetReferences(shell)
	if err != nil {
		return websiteapi.ErrInvalid
	}
	if len(references) == 0 {
		return nil
	}
	if !validInterface(s.config.DesignFiles) {
		return websiteapi.ErrUnavailable
	}
	current, ok := ctx.Value(actorContextKey{}).(actor)
	if !ok {
		return websiteapi.ErrUnauthorized
	}
	requirements := make(map[string]map[string]bool)
	add := func(id, kind string) {
		if requirements[id] == nil {
			requirements[id] = make(map[string]bool)
		}
		requirements[id][kind] = true
	}
	for _, node := range shell.Head {
		switch node.Kind {
		case documentshell.HeadStylesheet:
			add(node.FileID, "css")
		case documentshell.HeadScript:
			add(node.FileID, "javascript")
		case documentshell.HeadIcon:
			add(node.FileID, "image")
		}
	}
	var collectImages func([]documentshell.BodyNode)
	collectImages = func(nodes []documentshell.BodyNode) {
		for _, node := range nodes {
			if node.Kind == documentshell.BodyImage {
				add(node.FileID, "image")
			}
			collectImages(node.Children)
		}
	}
	collectImages(shell.Body)
	for _, id := range references {
		file, statErr := s.config.DesignFiles.StatFile(ctx, current.session, id)
		if statErr != nil {
			return mapCoreError(statErr)
		}
		if file.ID != id || file.Revision < 1 || file.Size <= 0 || !sha256HexPattern.MatchString(file.SHA256) {
			return websiteapi.ErrUnavailable
		}
		mediaType, _, parseErr := mime.ParseMediaType(file.ContentType)
		if parseErr != nil {
			return websiteapi.ErrInvalid
		}
		valid := (!requirements[id]["image"] || validDocumentShellImageType(mediaType)) &&
			(!requirements[id]["css"] || mediaType == "text/css") &&
			(!requirements[id]["javascript"] || isJavaScriptMediaType(mediaType))
		if !valid {
			return websiteapi.ErrInvalid
		}
	}
	return nil
}

func validDocumentShellImageType(value string) bool {
	switch value {
	case "image/jpeg", "image/png", "image/webp", "image/avif", "image/gif":
		return true
	default:
		return false
	}
}

func isJavaScriptMediaType(value string) bool {
	switch value {
	case "text/javascript", "application/javascript", "application/ecmascript", "text/ecmascript":
		return true
	default:
		return false
	}
}

func documentShellCurrentValue(value documentShellCurrent) (*recorddata.RecordValue, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	index, err := json.Marshal(map[string]any{"record_type": value.RecordType, "revision": value.DraftRevision,
		"published_revision": value.PublishedRevision, "digest": value.DraftDigest})
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	return &recorddata.RecordValue{Payload: payload, PayloadVersion: 1, IndexData: index}, nil
}

func documentShellRevisionValue(value documentShellRevision) (*recorddata.RecordValue, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	index, err := json.Marshal(map[string]any{"record_type": value.RecordType, "revision": value.Revision, "digest": value.Digest})
	if err != nil {
		return nil, websiteapi.ErrUnavailable
	}
	return &recorddata.RecordValue{Payload: payload, PayloadVersion: 1, IndexData: index}, nil
}

func documentShellFingerprint(expectedRevision int64, shell documentshell.DocumentShell) (string, error) {
	payload, err := json.Marshal(struct {
		ExpectedRevision int64                       `json:"expected_revision"`
		Configuration    documentshell.DocumentShell `json:"configuration"`
	}{expectedRevision, shell})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}

func documentShellPublishFingerprint(expectedDraftRevision, expectedPublishedRevision int64) (string, error) {
	payload, err := json.Marshal(struct {
		ExpectedDraftRevision     int64 `json:"expected_draft_revision"`
		ExpectedPublishedRevision int64 `json:"expected_published_revision"`
	}{expectedDraftRevision, expectedPublishedRevision})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}

func (s *Service) readDocumentShellReceipt(ctx context.Context, idempotencyKey, fingerprint string) (websiteapi.DocumentShell, bool, error) {
	record, err := s.store.Get(ctx, websiterepo.DocumentShellReceiptKey(idempotencyKey))
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return websiteapi.DocumentShell{}, false, nil
		}
		return websiteapi.DocumentShell{}, false, mapCoreError(err)
	}
	var receipt documentShellSaveReceipt
	var index struct {
		RecordType string `json:"record_type"`
		Revision   int64  `json:"revision"`
		Digest     string `json:"digest"`
	}
	if record.PayloadVersion != 1 || record.Revision < 1 || json.Unmarshal(record.Payload, &receipt) != nil || json.Unmarshal(record.IndexData, &index) != nil ||
		index.RecordType != "document_shell_idempotency" || index.Revision != receipt.Revision || index.Digest != receipt.Digest ||
		!sha256HexPattern.MatchString(receipt.Fingerprint) || !sha256HexPattern.MatchString(receipt.Digest) || receipt.Revision < 1 {
		return websiteapi.DocumentShell{}, false, websiteapi.ErrUnavailable
	}
	if receipt.Fingerprint != fingerprint {
		return websiteapi.DocumentShell{}, false, websiteapi.ErrConflict
	}
	version, err := s.readDocumentShellRevision(ctx, receipt.Revision)
	if err != nil || version.Digest != receipt.Digest {
		return websiteapi.DocumentShell{}, false, websiteapi.ErrUnavailable
	}
	current, _, err := s.loadDocumentShellCurrent(ctx)
	if err != nil {
		return websiteapi.DocumentShell{}, false, err
	}
	return websiteapi.DocumentShell{DraftRevision: version.Revision, DraftDigest: version.Digest,
		PublishedRevision: current.PublishedRevision, PublishedDigest: current.PublishedDigest,
		Configuration: version.Configuration, UpdatedAt: version.CreatedAt}, true, nil
}

func (s *Service) readDocumentShellPublishReceipt(ctx context.Context, idempotencyKey, fingerprint string) (websiteapi.DocumentShell, bool, error) {
	record, err := s.store.Get(ctx, websiterepo.DocumentShellPublishReceiptKey(idempotencyKey))
	if err != nil {
		if errors.Is(err, recorddata.ErrRecordNotFound) {
			return websiteapi.DocumentShell{}, false, nil
		}
		return websiteapi.DocumentShell{}, false, mapCoreError(err)
	}
	var receipt documentShellPublishReceipt
	var index struct {
		RecordType        string `json:"record_type"`
		PublishedRevision int64  `json:"published_revision"`
		PublishedDigest   string `json:"published_digest"`
	}
	if record.PayloadVersion != 1 || record.Revision < 1 || json.Unmarshal(record.Payload, &receipt) != nil || json.Unmarshal(record.IndexData, &index) != nil ||
		index.RecordType != "document_shell_publish_idempotency" || index.PublishedRevision != receipt.PublishedRevision ||
		index.PublishedDigest != receipt.PublishedDigest || !sha256HexPattern.MatchString(receipt.Fingerprint) ||
		!sha256HexPattern.MatchString(receipt.PublishedDigest) || receipt.PublishedRevision < 1 {
		return websiteapi.DocumentShell{}, false, websiteapi.ErrUnavailable
	}
	if receipt.Fingerprint != fingerprint {
		return websiteapi.DocumentShell{}, false, websiteapi.ErrConflict
	}
	current, _, err := s.loadDocumentShellCurrent(ctx)
	if err != nil {
		return websiteapi.DocumentShell{}, false, err
	}
	if current.PublishedRevision != receipt.PublishedRevision || current.PublishedDigest != receipt.PublishedDigest {
		return websiteapi.DocumentShell{}, false, websiteapi.ErrConflict
	}
	return current, true, nil
}
