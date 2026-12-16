package shop

import (
	"encoding/json"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/shopmanifest"
	"time"
)

type RegisterRequest struct {
	Subject        contracts.AuthorizationSubject `json:"subject"`
	Input          SourceInput                    `json:"input"`
	IdempotencyKey string                         `json:"idempotency_key"`
}
type ListRequest struct {
	Subject  contracts.AuthorizationSubject `json:"subject"`
	Kind     string                         `json:"kind"`
	SourceID string                         `json:"source_id"`
	Cursor   string                         `json:"cursor"`
	Limit    int                            `json:"limit"`
}
type ListResult struct {
	Items      []json.RawMessage `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
}
type EnableRequest struct {
	Subject  contracts.AuthorizationSubject `json:"subject"`
	ID       string                         `json:"id"`
	Revision int64                          `json:"revision"`
	Enabled  bool                           `json:"enabled"`
}
type PolicyRequest struct {
	Subject  contracts.AuthorizationSubject `json:"subject"`
	Policy   Policy                         `json:"policy"`
	Revision int64                          `json:"revision"`
}
type TransferRequest struct {
	Subject  contracts.AuthorizationSubject `json:"subject"`
	Key      string                         `json:"key"`
	From     string                         `json:"from"`
	To       string                         `json:"to"`
	Revision int64                          `json:"revision"`
}
type SourceRequest struct {
	ID string `json:"id"`
}
type ReleaseRequest struct {
	SourceID  string `json:"source_id"`
	ReleaseID int64  `json:"release_id"`
}
type CatalogRequest struct {
	SourceID string               `json:"source_id"`
	Revision int64                `json:"revision"`
	ScanID   string               `json:"scan_id"`
	Catalog  shopmanifest.Catalog `json:"catalog"`
}
type FailedRequest struct {
	SourceID string `json:"source_id"`
	Revision int64  `json:"revision"`
	Code     string `json:"code"`
}
type ImportRequest struct {
	ID string `json:"id"`
}
type SaveImportRequest struct {
	Item     ImportItem `json:"item"`
	Revision int64      `json:"revision"`
}
type DiscoverRequest struct {
	Source shopmanifest.Source `json:"source"`
}
type FetchRequest struct {
	Source     shopmanifest.Source       `json:"source"`
	ReleaseID  int64                     `json:"release_id"`
	Feature    shopmanifest.AssetFeature `json:"feature"`
	RequestKey string                    `json:"request_key"`
}
type FetchResult struct {
	FileID string `json:"file_id"`
}

func operation[A, B any](id string) contracts.Operation[A, B] {
	return contracts.Operation[A, B]{Key: contracts.Key{ID: "shop." + id, Version: 1}}
}
func RegisterOperation() contracts.Operation[RegisterRequest, Source] {
	return operation[RegisterRequest, Source]("source.register")
}
func ListOperation() contracts.Operation[ListRequest, ListResult] {
	return operation[ListRequest, ListResult]("admin.list")
}
func EnableOperation() contracts.Operation[EnableRequest, Source] {
	return operation[EnableRequest, Source]("source.enable")
}
func PolicyOperation() contracts.Operation[PolicyRequest, Policy] {
	return operation[PolicyRequest, Policy]("policy.save")
}
func TransferOperation() contracts.Operation[TransferRequest, struct{}] {
	return operation[TransferRequest, struct{}]("ownership.transfer")
}
func SourceOperation() contracts.Operation[SourceRequest, Source] {
	return operation[SourceRequest, Source]("internal.source")
}
func ReleaseOperation() contracts.Operation[ReleaseRequest, Release] {
	return operation[ReleaseRequest, Release]("internal.release")
}
func CatalogOperation() contracts.Operation[CatalogRequest, struct{}] {
	return operation[CatalogRequest, struct{}]("internal.catalog")
}
func FailedOperation() contracts.Operation[FailedRequest, struct{}] {
	return operation[FailedRequest, struct{}]("internal.failed")
}
func ImportOperation() contracts.Operation[ImportRequest, ImportItem] {
	return operation[ImportRequest, ImportItem]("internal.import")
}
func SaveImportOperation() contracts.Operation[SaveImportRequest, ImportItem] {
	return operation[SaveImportRequest, ImportItem]("internal.import.save")
}
func DiscoverOperation() contracts.Operation[DiscoverRequest, shopmanifest.Catalog] {
	return operation[DiscoverRequest, shopmanifest.Catalog]("github.discover")
}
func FetchOperation() contracts.Operation[FetchRequest, FetchResult] {
	return operation[FetchRequest, FetchResult]("github.fetch")
}
func AdminKeys() []contracts.Key {
	return []contracts.Key{RegisterOperation().Key, ListOperation().Key, EnableOperation().Key, PolicyOperation().Key, TransferOperation().Key, StartOperation().Key, DraftOperation().Key}
}
func WorkflowKeysBase() []contracts.Key {
	return []contracts.Key{SourceOperation().Key, ReleaseOperation().Key, CatalogOperation().Key, FailedOperation().Key, ImportOperation().Key, SaveImportOperation().Key, DiscoverOperation().Key, FetchOperation().Key}
}

type StartRequest struct {
	Subject        contracts.AuthorizationSubject `json:"subject"`
	Action         string                         `json:"action"`
	SourceID       string                         `json:"source_id"`
	ReleaseID      int64                          `json:"release_id,omitempty"`
	Key            string                         `json:"key,omitempty"`
	Version        string                         `json:"version,omitempty"`
	IdempotencyKey string                         `json:"idempotency_key"`
	Preview        bool                           `json:"preview"`
	ProposalIDs    []string                       `json:"proposal_ids,omitempty"`
}
type StartResult struct {
	WorkflowID string `json:"workflow_id"`
}
type DueRequest struct {
	Cursor string    `json:"cursor"`
	Limit  int       `json:"limit"`
	Now    time.Time `json:"now"`
}
type DueResult struct {
	Sources    []Source `json:"sources"`
	NextCursor string   `json:"next_cursor,omitempty"`
}
type PolicyLookup struct {
	Key string `json:"key"`
}
type WebsiteVersionRequest struct {
	Key     string `json:"key"`
	Version string `json:"version"`
}
type WebsiteVersionsRequest struct {
	Key    string `json:"key"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}
type WebsiteImportRequest struct {
	FileID         string `json:"file_id"`
	SHA256         string `json:"sha256"`
	IdempotencyKey string `json:"idempotency_key"`
}
type WebsiteJobRequest struct {
	ID string `json:"id"`
}
type WorkflowPayload struct {
	Action      string   `json:"action"`
	Preview     bool     `json:"preview"`
	SourceID    string   `json:"source_id"`
	ReleaseID   int64    `json:"release_id,omitempty"`
	Key         string   `json:"key,omitempty"`
	Version     string   `json:"version,omitempty"`
	Poll        int      `json:"poll,omitempty"`
	ImportID    string   `json:"import_id,omitempty"`
	AfterKey    string   `json:"after_key,omitempty"`
	ScanID      string   `json:"scan_id,omitempty"`
	ProposalIDs []string `json:"proposal_ids,omitempty"`
}

func StartOperation() contracts.Operation[StartRequest, StartResult] {
	return operation[StartRequest, StartResult]("workflow.start")
}
func DueOperation() contracts.Operation[DueRequest, DueResult] {
	return operation[DueRequest, DueResult]("internal.due")
}
func PolicyLookupOperation() contracts.Operation[PolicyLookup, Policy] {
	return operation[PolicyLookup, Policy]("internal.policy")
}
func WebsiteVersionOperation() contracts.Operation[WebsiteVersionRequest, contracts.AdminWebsiteFeatureVersion] {
	return operation[WebsiteVersionRequest, contracts.AdminWebsiteFeatureVersion]("website.version")
}
func WebsiteVersionsOperation() contracts.Operation[WebsiteVersionsRequest, contracts.AdminWebsiteFeatureVersionPage] {
	return operation[WebsiteVersionsRequest, contracts.AdminWebsiteFeatureVersionPage]("website.versions")
}
func WebsiteImportOperation() contracts.Operation[WebsiteImportRequest, contracts.AdminWebsiteFeatureImport] {
	return operation[WebsiteImportRequest, contracts.AdminWebsiteFeatureImport]("website.import")
}
func WebsiteJobOperation() contracts.Operation[WebsiteJobRequest, contracts.AdminWebsiteFeatureImport] {
	return operation[WebsiteJobRequest, contracts.AdminWebsiteFeatureImport]("website.job")
}
func WorkflowKeys() []contracts.Key {
	return append(append(WorkflowKeysBase(), DueOperation().Key, PolicyLookupOperation().Key, ReleasesOperation().Key), WebsiteVersionOperation().Key, WebsiteVersionsOperation().Key, WebsiteImportOperation().Key, WebsiteJobOperation().Key, UpgradePlanOperation().Key, UpgradeApplyOperation().Key, ProposalOperation().Key, SaveProposalOperation().Key, WebsitePagesOperation().Key, WebsiteSnapshotOperation().Key)
}

type ReleasesRequest struct {
	SourceID string `json:"source_id"`
	Cursor   string `json:"cursor"`
	Limit    int    `json:"limit"`
}
type ReleasesResult struct {
	Items      []Release `json:"items"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

func ReleasesOperation() contracts.Operation[ReleasesRequest, ReleasesResult] {
	return operation[ReleasesRequest, ReleasesResult]("internal.releases")
}
