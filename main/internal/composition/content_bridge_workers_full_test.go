//go:build full && !devfixtures && !router

package composition

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestWebsiteBuildProjectionAcceptsItsDeclaredEmissionKey(t *testing.T) {
	request := contracts.ContentProjectionRequest{PageSnapshotID: "7b0a7f5d-9e26-4d95-9176-0d8cde3d7844", Locale: "en-US"}
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	worker := websiteProjectionWorker{core: &coreComponent{}, buildProjection: true}
	_, err = worker.WorkerHandler(context.Background(), contracts.OperationTask{
		TaskID: "task", EmissionKey: contracts.ContentBuildProjectionEmissionKey(request.PageSnapshotID, request.Locale), Payload: payload,
	})
	if err != errContentBridgeDependencyUnavailable {
		t.Fatalf("build projection key rejected before dependency check: %v", err)
	}
}
