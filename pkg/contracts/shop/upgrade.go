package shop

import (
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

type UpgradeRequest struct {
	PageID          string                  `json:"page_id"`
	SnapshotID      string                  `json:"snapshot_id"`
	Revision        int64                   `json:"revision"`
	Key             string                  `json:"key"`
	Version         string                  `json:"version"`
	Digest          string                  `json:"digest"`
	Candidate       *featuretree.PageConfig `json:"candidate,omitempty"`
	ParentCandidate *featuretree.PageConfig `json:"parent_candidate,omitempty"`
	ParentPin       *featuretree.ParentPin  `json:"parent_pin,omitempty"`
}
type UpgradePlan struct {
	Request      UpgradeRequest         `json:"request"`
	Original     featuretree.PageConfig `json:"original"`
	Proposed     featuretree.PageConfig `json:"proposed"`
	ParentPageID string                 `json:"parent_page_id,omitempty"`
	Valid        bool                   `json:"valid"`
	Error        string                 `json:"error,omitempty"`
}
type UpgradeApplyRequest struct {
	Request        UpgradeRequest `json:"request"`
	IdempotencyKey string         `json:"idempotency_key"`
}

func UpgradePlanOperation() contracts.Operation[UpgradeRequest, UpgradePlan] {
	return operation[UpgradeRequest, UpgradePlan]("website.upgrade.plan")
}
func UpgradeApplyOperation() contracts.Operation[UpgradeApplyRequest, contracts.AdminWebsiteSnapshot] {
	return operation[UpgradeApplyRequest, contracts.AdminWebsiteSnapshot]("website.upgrade.apply")
}
