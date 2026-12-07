//go:build full && !devfixtures && !router

package composition

import (
	"testing"

	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/pkg/contracts"
	mediaprofile "github.com/Zubrium/cdn/pkg/contracts/media"
	"github.com/Zubrium/cdn/workers/archive"
	"github.com/Zubrium/cdn/workers/media"
	"github.com/Zubrium/cdn/workers/prerender"
)

func TestFullProfileStaticAllowlistIsExact(t *testing.T) {
	assertCompiledDispatcherAllowlist(t, BuildPlan(), []contracts.Key{
		{ID: archive.OperationID, Version: 1},
		{ID: archive.OperationID, Version: archive.FeatureImportContractVersionV2},
		{ID: media.OperationID, Version: 1},
		{ID: media.OperationID, Version: mediaprofile.WorkContractVersion},
		{ID: prerender.OperationID, Version: prerender.ContractVersion},
		{ID: websiteworkflow.OperationID, Version: websiteworkflow.ContractVersion},
		{ID: websiteworkflow.MediaOperationID, Version: 1},
		{ID: websiteworkflow.ForkOperationID, Version: 1},
		contracts.AdminNotificationPublishOperation().Key,
		contracts.PublishedContentReadOperation().Key,
		contracts.PublicationPublishOperation().Key,
		contracts.ListContentPublicationIntentsOperation().Key,
		contracts.AcknowledgeContentPublicationIntentOperation().Key,
		contracts.RetirePageOperation().Key,
		contracts.GetPageRetirementOperation().Key,
		contracts.OrchestrationRouteReadOperation().Key,
		contracts.PublicationInputOperation().Key,
		contracts.PublicationWebsiteBuildStartOperation().Key,
		contracts.PublicationWebsiteBuildReadOperation().Key,
		contracts.PublicationRouteCASOperation().Key,
		contracts.PublicationDocumentShellReadOperation().Key,
		contracts.DocumentShellPublicationOperation().Key,
		contracts.DocumentShellPublicationStatusOperation().Key,
		contracts.DocumentShellPublicationRetryOperation().Key,
		contracts.RetirementRouteDeleteOperation().Key,
		contracts.RetirementWebsiteReadOperation().Key,
		contracts.RetirementWebsiteTransitionOperation().Key,
		{ID: contracts.ContentProjectionOperationID, Version: contracts.ContentBridgeRootVersion},
		{ID: contracts.WebsiteProjectionOperationID, Version: contracts.ContentBridgeChildVersion},
		{ID: contracts.ContentBuildProjectionOperationID, Version: contracts.ContentBridgeChildVersion},
		{ID: contracts.ContentBuildOperationID, Version: contracts.ContentBridgeRootVersion},
		{ID: contracts.ContentBuildResolveOperationID, Version: contracts.ContentBridgeChildVersion},
		{ID: contracts.ContentLocaleOperationID, Version: contracts.ContentBridgeRootVersion},
		{ID: contracts.ContentLocaleReadOperationID, Version: contracts.ContentBridgeChildVersion},
	}...)
}

func TestWebsiteFinalizersUseWorkflowTaskDispatch(t *testing.T) {
	for _, operationID := range []string{
		websiteworkflow.ForkFinalizeOperationID,
		websiteworkflow.FeatureImportFinalizeOperationID,
		websiteworkflow.MediaFinalizeOperationID,
	} {
		if !isWorkflowOnlyOperation(operationID) {
			t.Errorf("workflow child operation %q is not classified for workflow dispatch", operationID)
		}
	}
}
