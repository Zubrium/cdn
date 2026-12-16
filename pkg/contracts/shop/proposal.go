package shop

import (
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

type Proposal struct {
	ID                      string                  `json:"id"`
	ImportID                string                  `json:"import_id"`
	PageID                  string                  `json:"page_id"`
	ParentID                string                  `json:"parent_id,omitempty"`
	Plan                    UpgradePlan             `json:"plan"`
	Draft                   *featuretree.PageConfig `json:"draft,omitempty"`
	State                   string                  `json:"state"`
	Error                   string                  `json:"error,omitempty"`
	CreatedSnapshotID       string                  `json:"created_snapshot_id,omitempty"`
	CreatedSnapshotRevision int64                   `json:"created_snapshot_revision,omitempty"`
	DraftKey                string                  `json:"draft_key,omitempty"`
	Revision                int64                   `json:"revision"`
}
type ProposalRequest struct {
	ID string `json:"id"`
}
type SaveProposalRequest struct {
	Proposal Proposal `json:"proposal"`
	Revision int64    `json:"revision"`
}
type ProposalDraftRequest struct {
	Subject        contracts.AuthorizationSubject `json:"subject"`
	ID             string                         `json:"id"`
	Revision       int64                          `json:"revision"`
	Candidate      featuretree.PageConfig         `json:"candidate"`
	IdempotencyKey string                         `json:"idempotency_key"`
}
type ProposalDraftResult struct {
	WorkflowID string `json:"workflow_id"`
}
type WebsitePageListRequest struct {
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}

func ProposalOperation() contracts.Operation[ProposalRequest, Proposal] {
	return operation[ProposalRequest, Proposal]("internal.proposal")
}
func SaveProposalOperation() contracts.Operation[SaveProposalRequest, Proposal] {
	return operation[SaveProposalRequest, Proposal]("internal.proposal.save")
}
func DraftOperation() contracts.Operation[ProposalDraftRequest, ProposalDraftResult] {
	return operation[ProposalDraftRequest, ProposalDraftResult]("proposal.draft")
}
func WebsitePagesOperation() contracts.Operation[WebsitePageListRequest, contracts.AdminWebsitePagePage] {
	return operation[WebsitePageListRequest, contracts.AdminWebsitePagePage]("website.pages")
}
func WebsiteSnapshotOperation() contracts.Operation[WebsiteJobRequest, contracts.AdminWebsiteSnapshot] {
	return operation[WebsiteJobRequest, contracts.AdminWebsiteSnapshot]("website.snapshot")
}
