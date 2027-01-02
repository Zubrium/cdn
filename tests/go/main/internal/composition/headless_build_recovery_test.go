//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
)

// The fault is injected only after the real Coordinator has committed Start.
type lostBuildAcknowledgement struct {
	websiteapp.BuildWorkflowClient
	lose     bool
	receipts *[]contracts.WorkflowStartReceipt
}

func (client *lostBuildAcknowledgement) Start(ctx context.Context, request contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	receipt, err := client.BuildWorkflowClient.Start(ctx, request)
	if err != nil {
		return receipt, err
	}
	*client.receipts = append(*client.receipts, receipt)
	if client.lose {
		client.lose = false
		return contracts.WorkflowStartReceipt{}, errors.New("injected lost start acknowledgement")
	}
	return receipt, nil
}

func recoveryBuildService(t *testing.T, ctx context.Context, components *StartupComponents, config appconfig.Resolved,
	credential string, lose bool, receipts *[]contracts.WorkflowStartReceipt) (*websiteapp.Service, context.Context, contracts.AdminWebsiteBuildPathRequest) {
	t.Helper()
	bindings, err := components.core.recordDataStore(ctx, "configuration")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("snapshot.home"))
	row, err := bindings.Get(ctx, contracts.RecordKey{Namespace: "configuration/bindings", ScopeType: "global", ScopeID: "global", RecordKey: hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	var binding struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(row.Payload, &binding); err != nil {
		t.Fatal(err)
	}
	website := components.core.websiteHandle.Load()
	originalCtx, err := website.service.Authenticate(ctx, credential)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := website.service.GetSnapshot(originalCtx, binding.ID)
	if err != nil {
		t.Fatal(err)
	}
	store, err := components.core.recordDataStore(ctx, "website")
	if err != nil {
		t.Fatal(err)
	}
	dispatcher := bus.NewModuleDispatcher(components.core.dispatcher, "engine.website")
	ports, err := newWebsiteCorePorts(dispatcher)
	if err != nil {
		t.Fatal(err)
	}
	files, err := contracts.NewCoreFilesClient(dispatcher, func() contracts.StreamRegistrar { return bus.NewScopedStreams() })
	if err != nil {
		t.Fatal(err)
	}
	content := websiteContentBuildProjectionAdapter{client: website.contentBuildView}
	projection, err := content.ResolveContentBuildProjection(ctx, snapshot.ID, "en-US")
	if err != nil {
		t.Fatal(err)
	}
	input, err := websiteapp.NewModuleBuildInputResolver(store, content, websiteBuildRouteProjectionClient{dispatcher: dispatcher}, config.Prerender.SandboxImage)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := websiteapp.NewModuleBuildPlanResolver(store, content, moduleCoreFiles{files: files}, config.Media.ProcessorVersion)
	if err != nil {
		t.Fatal(err)
	}
	workflow := &lostBuildAcknowledgement{BuildWorkflowClient: newWebsiteBuildWorkflowClient(dispatcher), lose: lose, receipts: receipts}
	service, err := websiteapp.NewService(websiteapp.Config{
		AccessGroup: "features", CoordinatorAccessGroup: config.Coordinator.WorkflowAccessGroup,
		BuildWorkflow: workflow, LocaleCatalog: website.localeCatalog, BuildInputResolver: input, BuildPlanResolver: plan,
		BuildFiles: moduleCoreFiles{files: files}, PrerenderImageDigest: config.Prerender.SandboxImage,
		BuildOperationID: websiteworkflow.OperationID, BuildContractVersion: websiteworkflow.ContractVersion,
	}, store, ports.Authority, ports.Sessions)
	if err != nil {
		t.Fatal(err)
	}
	authenticated, err := service.Authenticate(ctx, credential)
	if err != nil {
		t.Fatal(err)
	}
	request := contracts.AdminWebsiteBuildPathRequest{SnapshotID: snapshot.ID, ExpectedSnapshotRevision: snapshot.Revision,
		Path: "/page/home", Locale: "en-US", ContentRevision: projection.PublicationRevision,
		IdempotencyKey: "headless-restart-lost-start-ack"}
	return service, authenticated, request
}

func checkHeadlessBuildRecovery(t *testing.T, ctx context.Context, components *StartupComponents, config appconfig.Resolved,
	credential string) (string, func(*StartupComponents)) {
	t.Helper()
	var receipts []contracts.WorkflowStartReceipt
	service, authenticated, request := recoveryBuildService(t, ctx, components, config, credential, true, &receipts)
	job, err := service.BuildSnapshotAtPath(authenticated, request)
	if !errors.Is(err, websiteapi.ErrUnavailable) || job.ID == "" || job.State != "queued" || len(receipts) != 1 {
		t.Fatalf("lost start acknowledgement: job=%+v err=%v receipts=%d", job, err, len(receipts))
	}
	return job.ID, func(restarted *StartupComponents) {
		t.Helper()
		// Startup itself replays queued starts. Inspect the Website-owned durable
		// receipt before retrying, so a client retry cannot mask a startup failure.
		store, err := restarted.core.recordDataStore(ctx, "website")
		if err != nil {
			t.Fatal(err)
		}
		row, err := store.Get(ctx, websiterepo.BuildKey(job.ID))
		if err != nil {
			t.Fatal(err)
		}
		var identity struct {
			WorkflowID string `json:"workflow_id"`
			RootTaskID string `json:"root_task_id"`
		}
		if err := json.Unmarshal(row.Payload, &identity); err != nil || len(receipts) != 1 ||
			identity.WorkflowID != receipts[0].WorkflowID.String() || identity.RootTaskID != receipts[0].RootTaskID.String() {
			t.Fatalf("startup did not recover the original workflow: identity=%+v err=%v", identity, err)
		}
		resumed, auth, retry := recoveryBuildService(t, ctx, restarted, config, credential, false, &receipts)
		recovered, err := resumed.BuildSnapshotAtPath(auth, retry)
		if err != nil || recovered.ID != job.ID || len(receipts) != 1 {
			t.Fatalf("restart replay: job=%+v err=%v starts=%d", recovered, err, len(receipts))
		}
		deadline := time.Now().Add(2 * time.Minute)
		for time.Now().Before(deadline) {
			current, err := resumed.GetBuild(auth, job.ID)
			if err != nil {
				t.Fatalf("reconcile restarted build: %v", err)
			}
			if current.State == "ready" && current.ArtifactManifestFileID != "" {
				return
			}
			if current.State == "failed" {
				t.Fatalf("restarted build failed: %+v", current)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
		t.Fatal("restarted build did not become ready")
	}
}
