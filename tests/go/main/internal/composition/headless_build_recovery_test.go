//go:build full && configuration_acceptance && !devfixtures && !router

package composition

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	websiteapp "github.com/Zubrium/cdn/engines/website/application"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	websiteworkflow "github.com/Zubrium/cdn/engines/website/workflow"
	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

// The fault is injected only after the real Coordinator has committed Start.
type lostBuildAcknowledgement struct {
	websiteapp.BuildWorkflowClient
	lose     bool
	receipts *[]contracts.WorkflowStartReceipt
}

func (client *lostBuildAcknowledgement) Start(ctx context.Context, request contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	if client.lose && os.Getenv("TEST_CONFIGURATION_CRASH_PHASE") == "write-before" {
		client.lose = false
		return contracts.WorkflowStartReceipt{}, errors.New("injected failure before start")
	}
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
	started := time.Now()
	var receipts []contracts.WorkflowStartReceipt
	service, authenticated, request := recoveryBuildService(t, ctx, components, config, credential, true, &receipts)
	job, err := service.BuildSnapshotAtPath(authenticated, request)
	expectedReceipts := 1
	if os.Getenv("TEST_CONFIGURATION_CRASH_PHASE") == "write-before" {
		expectedReceipts = 0
	}
	if !errors.Is(err, websiteapi.ErrUnavailable) || job.ID == "" || job.State != "queued" || len(receipts) != expectedReceipts {
		t.Fatalf("lost start acknowledgement: job=%+v err=%v receipts=%d", job, err, len(receipts))
	}
	if strings.HasPrefix(os.Getenv("TEST_CONFIGURATION_CRASH_PHASE"), "write") {
		checkpoint := crashBuildCheckpoint{BuildID: job.ID}
		if len(receipts) == 1 {
			checkpoint.WorkflowID, checkpoint.RootTaskID = receipts[0].WorkflowID.String(), receipts[0].RootTaskID.String()
		}
		raw, err := json.Marshal(checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(os.Getenv("TEST_CONFIGURATION_CRASH_ROOT"), "build-checkpoint.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return job.ID, func(restarted *StartupComponents) {
		t.Helper()
		resumedAt := time.Now()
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
				t.Logf("HEADLESS_WORKFLOW_RECOVERY result=ready elapsed_ms=%d resume_ms=%d explicit_replays=1", time.Since(started).Milliseconds(), time.Since(resumedAt).Milliseconds())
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

type crashBuildCheckpoint struct {
	BuildID    string
	WorkflowID string
	RootTaskID string
}

// The parent owns the directory and both child processes. The first child exits
// without closing Core; the second opens the same SQLite/FS state.
func TestHeadlessBuildProcessCrashRecovery(t *testing.T) {
	if os.Getenv("TEST_CONFIGURATION_SANDBOX") != "1" || os.Getenv("TEST_CONFIGURATION_LOAD_PROFILE") != "" ||
		os.Getenv("TEST_CONFIGURATION_CRASH_PHASE") != "" {
		t.Skip("requires the isolated headless sandbox acceptance")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, phases := range [][2]string{{"write-before", "read-before"}, {"write", "read"}} {
		root, err := os.MkdirTemp(t.TempDir(), "headless-crash-")
		if err != nil {
			t.Fatal(err)
		}
		owner := uuid.NewString()
		if err := os.WriteFile(filepath.Join(root, ".qa-crash-owner"), []byte(owner), 0600); err != nil {
			t.Fatal(err)
		}
		for _, phase := range phases {
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestConfigurationCDNHeadless$", "-test.timeout=15m", "-test.v")
			cmd.Env = append(os.Environ(), "TEST_CONFIGURATION_CRASH_PHASE="+phase,
				"TEST_CONFIGURATION_CRASH_ROOT="+root, "TEST_CONFIGURATION_CRASH_OWNER="+owner)
			out, err := cmd.CombinedOutput()
			if strings.HasPrefix(phase, "write") {
				if cmd.ProcessState == nil {
					t.Fatalf("crash phase %s did not start: %v", phase, err)
				}
				status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
				if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
					t.Fatalf("crash phase %s did not receive SIGKILL: %v", phase, err)
				}
			} else if err != nil {
				if len(out) > 8000 {
					out = out[len(out)-8000:]
				}
				t.Fatalf("crash phase %s: %v\n%s", phase, err, out)
			}
			if strings.HasPrefix(phase, "write") {
				if _, err := os.Stat(filepath.Join(root, "build-checkpoint.json")); err != nil {
					t.Fatal("missing durable checkpoint", err)
				}
			}
		}
	}
	t.Log("HEADLESS_PROCESS_CRASH_RECOVERY result=PASS denominator=2/2")
}

func verifyHeadlessCrashRecovery(t *testing.T, ctx context.Context, components *StartupComponents, config appconfig.Resolved, credential, root string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "build-checkpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	var checkpoint crashBuildCheckpoint
	if err := json.Unmarshal(raw, &checkpoint); err != nil || checkpoint.BuildID == "" || (os.Getenv("TEST_CONFIGURATION_CRASH_PHASE") == "read" && (checkpoint.WorkflowID == "" || checkpoint.RootTaskID == "")) {
		t.Fatal("invalid crash checkpoint", err)
	}
	store, err := components.core.recordDataStore(ctx, "website")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		row, err := store.Get(ctx, websiterepo.BuildKey(checkpoint.BuildID))
		if err != nil {
			t.Fatal(err)
		}
		var state struct {
			WorkflowID string `json:"workflow_id"`
			RootTaskID string `json:"root_task_id"`
		}
		if err := json.Unmarshal(row.Payload, &state); err != nil {
			t.Fatal(err)
		}
		if state.WorkflowID != "" && state.RootTaskID != "" {
			if checkpoint.WorkflowID != "" && (state.WorkflowID != checkpoint.WorkflowID || state.RootTaskID != checkpoint.RootTaskID) {
				t.Fatal("workflow identity changed after process crash")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("startup did not recover the accepted workflow")
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	var receipts []contracts.WorkflowStartReceipt
	service, auth, request := recoveryBuildService(t, ctx, components, config, credential, false, &receipts)
	job, err := service.BuildSnapshotAtPath(auth, request)
	if err != nil || job.ID != checkpoint.BuildID || len(receipts) != 0 {
		t.Fatalf("duplicate start after crash: job=%s err=%v starts=%d", job.ID, err, len(receipts))
	}
	for time.Now().Before(deadline) {
		job, err = service.GetBuild(auth, checkpoint.BuildID)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == "ready" && job.ArtifactManifestFileID != "" {
			return
		}
		if job.State == "failed" {
			t.Fatalf("recovered build failed: %+v", job)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatal("recovered build did not become ready")
}
