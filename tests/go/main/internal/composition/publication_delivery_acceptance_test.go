//go:build publication_delivery_acceptance

package composition

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	content "github.com/Zubrium/cdn/engines/content"
	"github.com/Zubrium/cdn/engines/content/domain"
	"github.com/Zubrium/cdn/engines/content/repository"
	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/main/internal/publication"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
	"github.com/google/uuid"
)

type publicationActivationStarter struct{ client *core.WorkflowClient }

func publicationActivationShellDigest() string {
	digest := sha256.Sum256([]byte("disposable publication document shell"))
	return hex.EncodeToString(digest[:])
}

func (starter publicationActivationStarter) Start(ctx context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	receipt, err := starter.client.Start(ctx, core.WorkflowStartRequest{
		OperationID: input.OperationID, ContractVersion: input.ContractVersion,
		IdempotencyKey: input.IdempotencyKey, Payload: input.Payload,
	})
	if err != nil {
		return contracts.WorkflowStartReceipt{}, err
	}
	return contracts.WorkflowStartReceipt{
		WorkflowID: receipt.WorkflowID, RootTaskID: receipt.RootTaskID, State: receipt.State, Created: receipt.Created,
	}, nil
}

type retryingPublicationActivationStarter struct {
	client       *core.WorkflowClient
	starts       atomic.Int64
	retryStarted chan struct{}
	allowRetry   <-chan struct{}
}

func (starter *retryingPublicationActivationStarter) Start(ctx context.Context, input contracts.WorkflowStartInput) (contracts.WorkflowStartReceipt, error) {
	call := starter.starts.Add(1)
	if call == 1 {
		return contracts.WorkflowStartReceipt{}, fmt.Errorf("injected disposable workflow start failure before Coordinator Start")
	}
	if call == 2 {
		close(starter.retryStarted)
		select {
		case <-starter.allowRetry:
		case <-ctx.Done():
			return contracts.WorkflowStartReceipt{}, ctx.Err()
		}
	}
	return (publicationActivationStarter{client: starter.client}).Start(ctx, input)
}

func TestPublicationActivationDrainsPersistedIntentOnDisposableCore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	env, runtimeConfig := publicationActivationEnvironment(t)
	privateS3Proxy := publicationActivationPrivateS3Proxy(t, env.s3Endpoint, env.s3Bucket)
	runtimeConfig.ObjectStore.S3.Endpoint = privateS3Proxy
	runtime, _, err := core.Start(ctx, runtimeConfig)
	if err != nil {
		t.Fatalf("start disposable Core: %v", err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		if err := runtime.CloseContext(closeCtx); err != nil {
			t.Errorf("close disposable Core: %v", err)
		}
	}()
	for _, owner := range []string{"coordinator", content.RecordDescriptor().OwnerID, publication.ModuleDataDescriptor().OwnerID} {
		if err := runtime.Registry().Register(owner); err != nil {
			t.Fatal(err)
		}
	}
	contentStore := publicationActivationStore(t, runtime, content.RecordDescriptor())
	contentRepo, err := repository.New(contentStore)
	if err != nil {
		t.Fatal(err)
	}
	publicationStore := publicationActivationStore(t, runtime, publication.ModuleDataDescriptor())
	fingerprint := sha256.Sum256([]byte("publication-activation-coordinator-" + env.runID))
	if err := runtime.Coordinator().Start(ctx, core.CoordinatorRuntimeConfig{
		Fingerprint: hex.EncodeToString(fingerprint[:]), InstanceLease: 30 * time.Second,
		HeartbeatInterval: 5 * time.Second, RetryBase: time.Second, RetryMaximum: 2 * time.Second,
		MaxAttempts: 3, MaxWorkflowTasks: 32, MaxChildrenPerTask: 8,
		WorkflowRetention: time.Hour, ShutdownTimeout: 15 * time.Second, TaskClasses: []string{"engine.publication"}, Admissions: core.UniformAdmission([]string{"engine.publication"}, core.AdmissionPolicy{Mode: core.AllowQueued, Freshness: core.FreshnessPolicy{Mode: core.KeepUntilComplete}, MaxPending: 1024}),
	}); err != nil {
		t.Fatalf("start disposable Coordinator: %v", err)
	}
	workflowClient, err := runtime.Coordinator().WorkflowClient("engine.publication")
	if err != nil {
		t.Fatal(err)
	}
	const locale = "en-US"
	routeID, snapshotID := uuid.NewString(), uuid.NewString()
	retryStarted := make(chan struct{})
	allowRetry := make(chan struct{})
	var releaseRetry sync.Once
	allowWorkflowRetry := func() { releaseRetry.Do(func() { close(allowRetry) }) }
	t.Cleanup(allowWorkflowRetry)
	starter := &retryingPublicationActivationStarter{client: workflowClient, retryStarted: retryStarted, allowRetry: allowRetry}
	publisher, err := publication.NewService(publication.Config{
		Store: publicationStore, Starter: starter, MaxAttempts: 3,
		Targets: []publication.Target{{Locale: locale, RouteID: routeID, PageSnapshotID: snapshotID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := contentRepo.Create(ctx, domain.StoredWorkspace{Aggregate: domain.Aggregate{
		SnapshotID: domain.GlobalScopeID, Locale: locale, Records: []domain.Record{},
	}})
	if err != nil {
		t.Fatalf("create disposable Content workspace: %v", err)
	}
	publicationID := uuid.NewString()
	history := domain.Publication{ID: publicationID, Locale: locale, ContentRevision: 1,
		CreatedAt: time.Now().UTC(), Records: []domain.Record{}, Selections: []domain.Selection{}}
	intent := domain.PublicationIntent{Locale: locale, ContentRevision: 1, SystemModelRevision: 1,
		WorkflowKey: "activation-recovery-" + env.runID, State: "pending"}
	workspace.Aggregate.Revision, workspace.Aggregate.PublishedRevision = 1, 1
	workspace.PublicationIntent = &intent
	if _, err := contentRepo.Commit(ctx, workspace.StoreRevision, workspace, &history); err != nil {
		t.Fatalf("persist pending Content publication intent: %v", err)
	}

	list := contracts.ListContentPublicationIntentsOperation()
	publish := contracts.PublicationPublishOperation()
	ack := contracts.AcknowledgeContentPublicationIntentOperation()
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 8}, list.Key, publish.Key, ack.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
		defer closeCancel()
		if err := dispatcher.Close(closeCtx); err != nil {
			t.Errorf("close isolated recovery DataBus: %v", err)
		}
	}()
	acknowledged := make(chan struct{}, 1)
	if err := bus.Register(dispatcher, list, func(ctx context.Context, request contracts.ContentPublicationIntentList) (contracts.ContentPublicationIntentPage, error) {
		items, next, err := contentRepo.ListPendingPublicationIntents(ctx, request.After, request.Limit)
		if err != nil {
			return contracts.ContentPublicationIntentPage{}, err
		}
		page := contracts.ContentPublicationIntentPage{Items: make([]contracts.ContentPublicationIntentItem, 0, len(items)), NextCursor: next}
		for _, item := range items {
			page.Items = append(page.Items, contracts.ContentPublicationIntentItem{
				Publication: contracts.PublicationPublishRequest{Locale: item.Intent.Locale,
					ContentPublicationRevision: item.Intent.ContentRevision,
					SystemModelRevision:        item.Intent.SystemModelRevision, IdempotencyKey: item.Intent.WorkflowKey},
				StoreRevision: item.StoreRevision,
			})
		}
		return page, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, publish, func(ctx context.Context, request contracts.PublicationPublishRequest) (contracts.PublicationPublishResponse, error) {
		result, err := publisher.Publish(ctx, publication.Trigger{Locale: request.Locale,
			ContentPublicationRevision: request.ContentPublicationRevision,
			SystemModelRevision:        request.SystemModelRevision, IdempotencyKey: request.IdempotencyKey,
			DocumentShellRevision: 1, DocumentShellDigest: publicationActivationShellDigest()})
		if err != nil {
			return contracts.PublicationPublishResponse{}, err
		}
		return contracts.PublicationPublishResponse{RunID: result.RunID, WorkflowStarted: result.WorkflowStarted, State: result.State}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, ack, func(ctx context.Context, request contracts.ContentPublicationIntentAck) (struct{}, error) {
		if bus.ModuleIDFromContext(ctx) != "main.publication" {
			return struct{}{}, bus.ErrInvalidModuleIdentity
		}
		err := contentRepo.MarkPublicationIntentDelivered(ctx, request.Locale, request.ContentRevision, request.StoreRevision, request.RunID)
		if err == nil {
			select {
			case acknowledged <- struct{}{}:
			default:
			}
		}
		return struct{}{}, err
	}); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	component := &publicationComponent{
		dispatcher: dispatcher,
		config: appconfig.Resolved{
			Publication: appconfig.PublicationSettings{Enabled: true, PollInterval: 20 * time.Millisecond, BuildTimeout: 20 * time.Second},
			Core:        core.RuntimeConfig{ModuleData: core.ModuleDataLimits{MaxPageSize: 10}},
		},
	}
	if err := component.ActivateAfterComponents(ctx); err != nil {
		t.Fatalf("activate production Content publication recovery loop: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		if err := component.Stop(stopCtx); err != nil {
			t.Errorf("stop Content recovery loop during cleanup: %v", err)
		}
	})
	select {
	case <-retryStarted:
	case <-time.After(30 * time.Second):
		t.Fatalf("recovery loop did not retry the failed workflow start (attempts=%d)", starter.starts.Load())
	case <-ctx.Done():
		t.Fatal("recovery loop did not retry the failed workflow start")
	}
	pendingBeforeRetry, _, err := contentRepo.ListPendingPublicationIntents(ctx, "", 10)
	if err != nil || len(pendingBeforeRetry) != 1 || pendingBeforeRetry[0].Intent.WorkflowKey != intent.WorkflowKey {
		t.Fatalf("Content intent after failed start = %+v, %v", pendingBeforeRetry, err)
	}
	_, runsBeforeRetry, _, err := publicationStore.List(ctx, "main/publication", "global", "global", "", []contracts.RecordSelector{
		{Field: "record_type", Operator: contracts.RecordSelectorEqual, Values: []any{"publication_run"}},
		{Field: "locale", Operator: contracts.RecordSelectorEqual, Values: []any{locale}},
	}, 10)
	if err != nil || len(runsBeforeRetry) != 1 {
		t.Fatalf("durable publication runs before retry = %d, %v", len(runsBeforeRetry), err)
	}
	var failedRun struct {
		IdempotencyKey string `json:"idempotency_key"`
		State          string `json:"state"`
		ErrorCode      string `json:"error_code"`
	}
	if err := json.Unmarshal(runsBeforeRetry[0].Payload, &failedRun); err != nil || failedRun.IdempotencyKey != intent.WorkflowKey || failedRun.State != "failed" || failedRun.ErrorCode != "workflow_start_failed" {
		t.Fatalf("durable failed publication run = %+v, %v", failedRun, err)
	}
	allowWorkflowRetry()
	select {
	case <-acknowledged:
	case <-ctx.Done():
		t.Fatal("full-profile activation did not deliver the persisted Content intent")
	}
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := component.Stop(stopCtx); err != nil {
		stopCancel()
		t.Fatalf("stop Content recovery loop: %v", err)
	}
	stopCancel()
	pending, _, err := contentRepo.ListPendingPublicationIntents(ctx, "", 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending intents after activation drain: %d, %v", len(pending), err)
	}
	if starter.starts.Load() != 2 {
		t.Fatalf("workflow start attempts = %d, want one failed start plus one retry", starter.starts.Load())
	}
	_, runsAfterRetry, _, err := publicationStore.List(ctx, "main/publication", "global", "global", "", []contracts.RecordSelector{
		{Field: "record_type", Operator: contracts.RecordSelectorEqual, Values: []any{"publication_run"}},
		{Field: "locale", Operator: contracts.RecordSelectorEqual, Values: []any{locale}},
	}, 10)
	if err != nil || len(runsAfterRetry) != 1 {
		t.Fatalf("durable publication runs after retry = %d, %v", len(runsAfterRetry), err)
	}
	if _, err := contentRepo.GetHistoryByContentRevision(ctx, locale, 1); err != nil {
		t.Fatalf("publication history was not preserved: %v", err)
	}
}

func TestPublicationWithoutLocaleTargetKeepsPersistedContentIntentPending(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	env, runtimeConfig := publicationActivationEnvironment(t)
	runtimeConfig.ObjectStore.S3.Endpoint = publicationActivationPrivateS3Proxy(t, env.s3Endpoint, env.s3Bucket)
	runtime, _, err := core.Start(ctx, runtimeConfig)
	if err != nil {
		t.Fatalf("start disposable Core: %v", err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		if err := runtime.CloseContext(closeCtx); err != nil {
			t.Errorf("close disposable Core: %v", err)
		}
	}()
	for _, owner := range []string{"coordinator", content.RecordDescriptor().OwnerID, publication.ModuleDataDescriptor().OwnerID} {
		if err := runtime.Registry().Register(owner); err != nil {
			t.Fatal(err)
		}
	}
	contentStore := publicationActivationStore(t, runtime, content.RecordDescriptor())
	contentRepo, err := repository.New(contentStore)
	if err != nil {
		t.Fatal(err)
	}
	publicationStore := publicationActivationStore(t, runtime, publication.ModuleDataDescriptor())
	const locale = "fr-FR"
	workspace, err := contentRepo.Create(ctx, domain.StoredWorkspace{Aggregate: domain.Aggregate{
		SnapshotID: domain.GlobalScopeID, Locale: locale, Records: []domain.Record{},
	}})
	if err != nil {
		t.Fatalf("create disposable locale workspace: %v", err)
	}
	publicationID := uuid.NewString()
	history := domain.Publication{ID: publicationID, Locale: locale, ContentRevision: 1,
		CreatedAt: time.Now().UTC(), Records: []domain.Record{}, Selections: []domain.Selection{}}
	intent := domain.PublicationIntent{Locale: locale, ContentRevision: 1, SystemModelRevision: 1,
		WorkflowKey: "no-route-" + env.runID, State: "pending"}
	workspace.Aggregate.Revision, workspace.Aggregate.PublishedRevision = 1, 1
	workspace.PublicationIntent = &intent
	if _, err := contentRepo.Commit(ctx, workspace.StoreRevision, workspace, &history); err != nil {
		t.Fatalf("persist no-target Content publication intent: %v", err)
	}
	publisher, err := publication.NewService(publication.Config{
		Store: publicationStore, Starter: publicationActivationStarter{}, MaxAttempts: 3,
		Targets: []publication.Target{{Locale: "en-US", RouteID: uuid.NewString(), PageSnapshotID: uuid.NewString()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	list := contracts.ListContentPublicationIntentsOperation()
	publish := contracts.PublicationPublishOperation()
	ack := contracts.AcknowledgeContentPublicationIntentOperation()
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 8}, list.Key, publish.Key, ack.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
		defer closeCancel()
		if err := dispatcher.Close(closeCtx); err != nil {
			t.Errorf("close isolated Content DataBus: %v", err)
		}
	}()
	if err := bus.Register(dispatcher, list, func(ctx context.Context, request contracts.ContentPublicationIntentList) (contracts.ContentPublicationIntentPage, error) {
		if bus.ModuleIDFromContext(ctx) != "main.publication" {
			return contracts.ContentPublicationIntentPage{}, bus.ErrInvalidModuleIdentity
		}
		items, next, err := contentRepo.ListPendingPublicationIntents(ctx, request.After, request.Limit)
		if err != nil {
			return contracts.ContentPublicationIntentPage{}, err
		}
		page := contracts.ContentPublicationIntentPage{Items: make([]contracts.ContentPublicationIntentItem, 0, len(items)), NextCursor: next}
		for _, item := range items {
			page.Items = append(page.Items, contracts.ContentPublicationIntentItem{
				Publication: contracts.PublicationPublishRequest{Locale: item.Intent.Locale,
					ContentPublicationRevision: item.Intent.ContentRevision,
					SystemModelRevision:        item.Intent.SystemModelRevision, IdempotencyKey: item.Intent.WorkflowKey},
				StoreRevision: item.StoreRevision,
			})
		}
		return page, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, publish, func(ctx context.Context, request contracts.PublicationPublishRequest) (contracts.PublicationPublishResponse, error) {
		result, err := publisher.Publish(ctx, publication.Trigger{Locale: request.Locale,
			ContentPublicationRevision: request.ContentPublicationRevision,
			SystemModelRevision:        request.SystemModelRevision, IdempotencyKey: request.IdempotencyKey,
			DocumentShellRevision: 1, DocumentShellDigest: publicationActivationShellDigest()})
		if err != nil {
			return contracts.PublicationPublishResponse{}, err
		}
		return contracts.PublicationPublishResponse{RunID: result.RunID, WorkflowStarted: result.WorkflowStarted, State: result.State}, nil
	}); err != nil {
		t.Fatal(err)
	}
	acknowledgements := 0
	if err := bus.Register(dispatcher, ack, func(ctx context.Context, request contracts.ContentPublicationIntentAck) (struct{}, error) {
		if bus.ModuleIDFromContext(ctx) != "main.publication" {
			return struct{}{}, bus.ErrInvalidModuleIdentity
		}
		acknowledgements++
		return struct{}{}, contentRepo.MarkPublicationIntentDelivered(ctx, request.Locale, request.ContentRevision, request.StoreRevision, request.RunID)
	}); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	scoped := bus.NewModuleDispatcher(dispatcher, "main.publication")
	if _, err := deliverPublicationPage(ctx, scoped, "", 10); err == nil {
		t.Fatal("publication for fr-FR succeeded without a trusted fr-FR Router target")
	}
	if acknowledgements != 0 {
		t.Fatalf("no-target publication acknowledgements = %d, want 0", acknowledgements)
	}
	pending, _, err := contentRepo.ListPendingPublicationIntents(ctx, "", 10)
	if err != nil || len(pending) != 1 || pending[0].Intent.Locale != locale || pending[0].Intent.WorkflowKey != intent.WorkflowKey {
		t.Fatalf("no-target intent after dispatch = %+v, %v", pending, err)
	}
	keys, runs, _, err := publicationStore.List(ctx, "main/publication", "global", "global", "", []contracts.RecordSelector{
		{Field: "record_type", Operator: contracts.RecordSelectorEqual, Values: []any{"publication_run"}},
		{Field: "locale", Operator: contracts.RecordSelectorEqual, Values: []any{locale}},
	}, 10)
	if err != nil || len(keys) != 0 || len(runs) != 0 {
		t.Fatalf("no-target publication created durable runs: keys=%+v runs=%+v err=%v", keys, runs, err)
	}
}

type publicationActivationEnv struct {
	runID, runtimeDSN, migrationDSN, s3Endpoint, s3Bucket, accessKey, secretKey string
}

func publicationActivationEnvironment(t *testing.T) (publicationActivationEnv, core.RuntimeConfig) {
	t.Helper()
	values := map[string]string{
		"disposable": os.Getenv("WEBSITE_TEST_DISPOSABLE"), "run": os.Getenv("WEBSITE_TEST_RUN_ID"),
		"runtime": os.Getenv("WEBSITE_TEST_POSTGRES_DSN"), "migration": os.Getenv("WEBSITE_TEST_POSTGRES_MIGRATION_DSN"),
		"bucket": os.Getenv("WEBSITE_TEST_S3_BUCKET"), "endpoint": os.Getenv("WEBSITE_TEST_S3_ENDPOINT"),
		"access": os.Getenv("WEBSITE_TEST_S3_ACCESS_KEY"), "secret": os.Getenv("WEBSITE_TEST_S3_SECRET_KEY"),
	}
	for key, value := range values {
		if strings.TrimSpace(value) == "" {
			t.Fatalf("missing disposable acceptance input %q", key)
		}
	}
	if values["disposable"] != "1" || os.Getenv("WEBSITE_TEST_S3_MOCK") == "1" {
		t.Fatal("publication activation acceptance requires real disposable PostgreSQL and S3 resources")
	}
	dbURL, err := url.Parse(values["runtime"])
	if err != nil || dbURL.Hostname() != "127.0.0.1" || dbURL.Port() == "" || dbURL.Port() != os.Getenv("QA_PG_PORT") || dbURL.Path != "/zubrium_core_qa_platform" {
		t.Fatal("refusing non-disposable PostgreSQL target")
	}
	migrationURL, err := url.Parse(values["migration"])
	if err != nil || migrationURL.Hostname() != dbURL.Hostname() || migrationURL.Port() != dbURL.Port() || migrationURL.Path != dbURL.Path {
		t.Fatal("runtime and migration DSNs must target the same disposable database")
	}
	bucket := values["bucket"]
	if bucket != "zubrium-core-qa-"+values["run"] {
		t.Fatal("refusing S3 bucket outside current disposable run")
	}
	endpoint, err := url.Parse(values["endpoint"])
	if err != nil || endpoint.Hostname() == "" {
		t.Fatal("invalid disposable S3 endpoint")
	}
	ip := net.ParseIP(endpoint.Hostname())
	if endpoint.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		t.Fatal("refusing non-loopback S3 endpoint")
	}
	runHash := sha256.Sum256([]byte("content-activation-" + values["run"]))
	secret := "ct_live_" + base64.RawURLEncoding.EncodeToString(runHash[:])
	atlas := strings.TrimSpace(os.Getenv("TEST_ATLAS_BINARY"))
	if atlas == "" {
		atlas = "atlas"
	}
	config := core.RuntimeConfig{
		ExecutionProfile: core.Full, ResilienceProfile: core.Standalone, FileReadPolicies: map[core.FileClass]core.FileReadPolicy{core.FileCritical: {Mode: core.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}, core.FileRebuildable: {Mode: core.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}, core.FileEphemeral: {Mode: core.RevokeActive, MaxLifetime: time.Hour, RecheckInterval: time.Second, CheckTimeout: time.Second}},
		Database: core.DatabaseConfig{PrimaryMode: core.StablePrimary, Type: core.DatabaseTypePostgres, URL: values["runtime"], MinConnections: 1, MaxConnections: 5,
			ConnectTimeout: 5 * time.Second, MaxLifetime: time.Hour, MaxIdleTime: time.Minute, HealthInterval: time.Second},
		MigrationDatabaseURL: values["migration"],
		ObjectStore: core.ObjectStoreConfig{Type: "s3", S3: core.S3Config{MultipartPartBytes: 8 << 20, MultipartAbortTimeout: 15 * time.Second, PrivacyPolicy: "policy-and-acl", Endpoint: values["endpoint"], Region: "us-east-1", Bucket: bucket,
			AccessKey: values["access"], SecretKey: values["secret"], PathStyle: true, AllowInsecureHTTP: true},
		},
		BootstrapSecret: secret, AtlasBinary: atlas, MigrationLockTimeout: 30 * time.Second,
		AccessGroups:     map[string]core.AccessLevel{"content": core.AccessLevelWrite, "features": core.AccessLevelWrite},
		MaxMetadataBytes: 64 << 10,
		MaxObjectBytes:   16 << 20, MaxCachedObjectBytes: 8,
		MaintenanceInterval: time.Hour, MaintenanceTimeout: 10 * time.Second, PendingTTL: time.Hour,
		MaintenanceBatchSize: 100, EphemeralSessionCapacity: 1024, SessionIdleTTL: 8 * time.Hour, SessionAbsoluteTTL: 7 * 24 * time.Hour,
		ModuleData: core.ModuleDataLimits{MaxEphemeralRecords: 1024, MaxEphemeralBytes: 64 << 20, MaxPayloadBytes: 1 << 20, MaxIndexBytes: 1 << 16,
			MaxBatchBytes: 8 << 20, MaxPageBytes: 3 << 20, MaxSelectors: 16,
			MaxSelectorValues: 64, MaxPageSize: 100, MaxBatchOperations: 64},
	}
	return publicationActivationEnv{runID: values["run"], runtimeDSN: values["runtime"], migrationDSN: values["migration"],
		s3Endpoint: values["endpoint"], s3Bucket: bucket, accessKey: values["access"], secretKey: values["secret"]}, config
}

func publicationActivationPrivateS3Proxy(t *testing.T, endpoint, bucket string) string {
	t.Helper()
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme == "" || target.Host == "" {
		t.Fatal("invalid disposable S3 endpoint")
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+bucket {
			proxy.ServeHTTP(w, r)
			return
		}
		if r.URL.Query().Has("policy") {
			proxy.ServeHTTP(w, r)
			return
		}
		const xmlns = `http://s3.amazonaws.com/doc/2006-03-01/`
		w.Header().Set("Content-Type", "application/xml")
		switch {
		case r.URL.Query().Has("publicAccessBlock"):
			_, _ = fmt.Fprintf(w, `<PublicAccessBlockConfiguration xmlns=%q><BlockPublicAcls>true</BlockPublicAcls><IgnorePublicAcls>true</IgnorePublicAcls><BlockPublicPolicy>true</BlockPublicPolicy><RestrictPublicBuckets>true</RestrictPublicBuckets></PublicAccessBlockConfiguration>`, xmlns)
		case r.URL.Query().Has("versioning"):
			_, _ = fmt.Fprintf(w, `<VersioningConfiguration xmlns=%q></VersioningConfiguration>`, xmlns)
		case r.URL.Query().Has("acl"):
			_, _ = fmt.Fprintf(w, `<AccessControlPolicy xmlns=%q><Owner><ID>test-owner</ID></Owner><AccessControlList><Grant><Grantee><ID>test-owner</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>`, xmlns)
		case r.URL.Query().Has("policyStatus"):
			_, _ = fmt.Fprintf(w, `<PolicyStatus xmlns=%q><IsPublic>false</IsPublic></PolicyStatus>`, xmlns)
		default:
			http.Error(w, `<Error><Code>NotImplemented</Code></Error>`, http.StatusNotImplemented)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func publicationActivationStore(t *testing.T, runtime *core.Runtime, descriptor contracts.RecordDescriptor) contracts.RecordDataStore {
	t.Helper()
	dataDescriptor := core.ModuleDataDescriptor{ModuleID: descriptor.OwnerID, Namespaces: make([]core.ModuleDataNamespace, 0, len(descriptor.Namespaces))}
	for _, namespace := range descriptor.Namespaces {
		fields := make(map[string]core.SelectorField, len(namespace.Fields))
		for name, field := range namespace.Fields {
			fields[name] = core.SelectorField{Type: core.SelectorType(field.Type), MaxValues: field.MaxValues}
		}
		dataDescriptor.Namespaces = append(dataDescriptor.Namespaces, core.ModuleDataNamespace{Mode: core.ModuleDataStorageMode(namespace.Mode),
			Name: namespace.Name, ScopeTypes: append([]string(nil), namespace.ScopeTypes...), Fields: fields,
		})
	}
	store, err := runtime.Data().RegisterDataModule(dataDescriptor)
	if err != nil {
		t.Fatalf("register Core-owned module data for %s: %v", descriptor.OwnerID, err)
	}
	return NewCoreRecordDataStore(store)
}
