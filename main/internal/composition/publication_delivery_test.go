package composition

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Zubrium/cdn/main/internal/bus"
	appconfig "github.com/Zubrium/cdn/main/internal/config"
	"github.com/Zubrium/cdn/pkg/contracts"
	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestPublicationIntentOperationsRequirePublicationCaller(t *testing.T) {
	list := contracts.ListContentPublicationIntentsOperation()
	ack := contracts.AcknowledgeContentPublicationIntentOperation()
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 1}, list.Key, ack.Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := registerPublicationIntentOperations(dispatcher, &contentEngineComponent{}); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	admin := bus.NewModuleDispatcher(dispatcher, "admin.api")
	if _, err := contracts.Call(ctx, admin, list, contracts.ContentPublicationIntentList{Limit: 1}); !errors.Is(err, bus.ErrOperationNotAllowedForModule) {
		t.Fatalf("admin list: %v", err)
	}
	if _, err := contracts.Call(ctx, dispatcher, ack, contracts.ContentPublicationIntentAck{}); !errors.Is(err, bus.ErrInvalidModuleIdentity) {
		t.Fatalf("unscoped acknowledgement: %v", err)
	}
	publisher := bus.NewModuleDispatcher(dispatcher, "main.publication")
	if _, err := contracts.Call(ctx, publisher, list, contracts.ContentPublicationIntentList{Limit: 1}); !errors.Is(err, contracts.ErrAdminContentUnavailable) {
		t.Fatalf("publisher should reach Content readiness check: %v", err)
	}
}

type deliveryDispatcher func(context.Context, contracts.Envelope) (contracts.Envelope, error)

func (f deliveryDispatcher) Dispatch(ctx context.Context, request contracts.Envelope) (contracts.Envelope, error) {
	return f(ctx, request)
}

func TestPublicationDeliveryReplaysAfterLostAcknowledgement(t *testing.T) {
	const runID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	intent := contracts.PublicationPublishRequest{Locale: "en-US", ContentPublicationRevision: 9, SystemModelRevision: 2, IdempotencyKey: "publication-test-key"}
	delivered := false
	starts, acknowledgements := 0, 0
	outage := errors.New("acknowledgement unavailable")
	dispatch := deliveryDispatcher(func(_ context.Context, req contracts.Envelope) (contracts.Envelope, error) {
		var result any
		switch req.Key() {
		case contracts.ListContentPublicationIntentsOperation().Key:
			page := contracts.ContentPublicationIntentPage{}
			if !delivered {
				page.Items = []contracts.ContentPublicationIntentItem{{Publication: intent, StoreRevision: 17}}
			}
			result = page
		case contracts.PublicationPublishOperation().Key:
			var trigger contracts.PublicationPublishRequest
			if err := json.Unmarshal(req.Payload, &trigger); err != nil || trigger != intent {
				t.Fatalf("trigger=%+v, %v", trigger, err)
			}
			starts++
			result = contracts.PublicationPublishResponse{RunID: runID, WorkflowStarted: true, State: "running"}
		case contracts.AcknowledgeContentPublicationIntentOperation().Key:
			var ack contracts.ContentPublicationIntentAck
			if err := json.Unmarshal(req.Payload, &ack); err != nil || ack.RunID != runID || ack.StoreRevision != 17 || ack.ContentRevision != 9 {
				t.Fatalf("ack=%+v, %v", ack, err)
			}
			acknowledgements++
			if acknowledgements == 1 {
				return contracts.Envelope{}, outage
			}
			delivered = true
			result = struct{}{}
		default:
			t.Fatalf("unexpected operation %v", req.Key())
		}
		raw, err := json.Marshal(result)
		return contracts.Envelope{OperationID: req.OperationID, Version: req.Version, Payload: raw}, err
	})
	for pass := 0; pass < 3; pass++ {
		_, err := deliverPublicationPage(context.Background(), dispatch, "", 1)
		if (pass == 0 && !errors.Is(err, outage)) || (pass != 0 && err != nil) {
			t.Fatalf("pass %d: %v", pass, err)
		}
	}
	if !delivered || starts != 2 || acknowledgements != 2 {
		t.Fatalf("delivered=%v starts=%d acknowledgements=%d", delivered, starts, acknowledgements)
	}
}

func TestPublicationDeliveryContinuesPastUnconfirmedStart(t *testing.T) {
	const runID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	acknowledged := int64(0)
	dispatch := deliveryDispatcher(func(_ context.Context, req contracts.Envelope) (contracts.Envelope, error) {
		var result any
		switch req.Key() {
		case contracts.ListContentPublicationIntentsOperation().Key:
			result = contracts.ContentPublicationIntentPage{
				Items: []contracts.ContentPublicationIntentItem{
					{Publication: contracts.PublicationPublishRequest{Locale: "en-US", ContentPublicationRevision: 1, IdempotencyKey: "start-failed-or-pending"}},
					{Publication: contracts.PublicationPublishRequest{Locale: "en-US", ContentPublicationRevision: 2, IdempotencyKey: "started-with-failed-target"}},
				},
				NextCursor: "next",
			}
		case contracts.PublicationPublishOperation().Key:
			var trigger contracts.PublicationPublishRequest
			if err := json.Unmarshal(req.Payload, &trigger); err != nil {
				return contracts.Envelope{}, err
			}
			result = contracts.PublicationPublishResponse{RunID: runID, WorkflowStarted: trigger.ContentPublicationRevision == 2, State: "failed"}
		case contracts.AcknowledgeContentPublicationIntentOperation().Key:
			var ack contracts.ContentPublicationIntentAck
			if err := json.Unmarshal(req.Payload, &ack); err != nil {
				return contracts.Envelope{}, err
			}
			if acknowledged != 0 {
				t.Fatal("more than one intent acknowledged")
			}
			acknowledged = ack.ContentRevision
			result = struct{}{}
		default:
			t.Fatalf("unexpected operation %v", req.Key())
		}
		raw, err := json.Marshal(result)
		return contracts.Envelope{OperationID: req.OperationID, Version: req.Version, Payload: raw}, err
	})
	cursor, err := deliverPublicationPage(context.Background(), dispatch, "", 2)
	if err == nil || cursor != "next" || acknowledged != 2 {
		t.Fatalf("cursor=%q, acknowledgement=%d, error=%v", cursor, acknowledged, err)
	}
}

func TestPublicationDeliveryStartsAfterFullProfileActivation(t *testing.T) {
	const runID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	list := contracts.ListContentPublicationIntentsOperation()
	publish := contracts.PublicationPublishOperation()
	ack := contracts.AcknowledgeContentPublicationIntentOperation()
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 4}, list.Key, publish.Key, ack.Key)
	if err != nil {
		t.Fatal(err)
	}
	intent := contracts.ContentPublicationIntentItem{
		Publication: contracts.PublicationPublishRequest{
			Locale: "en-US", ContentPublicationRevision: 7, SystemModelRevision: 3,
			IdempotencyKey: "content-publication-recovery-7",
		},
		StoreRevision: 11,
	}
	var mu sync.Mutex
	delivered, started, acknowledged := false, 0, 0
	acknowledgedSignal := make(chan struct{}, 1)
	if err := bus.Register(dispatcher, list, func(context.Context, contracts.ContentPublicationIntentList) (contracts.ContentPublicationIntentPage, error) {
		mu.Lock()
		defer mu.Unlock()
		if delivered {
			return contracts.ContentPublicationIntentPage{}, nil
		}
		return contracts.ContentPublicationIntentPage{Items: []contracts.ContentPublicationIntentItem{intent}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, publish, func(_ context.Context, request contracts.PublicationPublishRequest) (contracts.PublicationPublishResponse, error) {
		if request != intent.Publication {
			return contracts.PublicationPublishResponse{}, errors.New("startup replay changed publication identity")
		}
		mu.Lock()
		started++
		mu.Unlock()
		return contracts.PublicationPublishResponse{RunID: runID, WorkflowStarted: true, State: "running"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Register(dispatcher, ack, func(_ context.Context, request contracts.ContentPublicationIntentAck) (struct{}, error) {
		if request.Locale != intent.Publication.Locale || request.ContentRevision != intent.Publication.ContentPublicationRevision || request.StoreRevision != intent.StoreRevision || request.RunID != runID {
			return struct{}{}, errors.New("startup replay acknowledged the wrong intent")
		}
		mu.Lock()
		delivered = true
		acknowledged++
		mu.Unlock()
		select {
		case acknowledgedSignal <- struct{}{}:
		default:
		}
		return struct{}{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	component := &publicationComponent{
		dispatcher: dispatcher,
		config: appconfig.Resolved{
			Publication: appconfig.PublicationSettings{Enabled: true, PollInterval: 20 * time.Millisecond, BuildTimeout: time.Second},
			Core:        platform.RuntimeConfig{ModuleData: platform.ModuleDataLimits{MaxPageSize: 10}},
		},
	}
	if err := component.ActivateAfterComponents(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-acknowledgedSignal:
	case <-time.After(time.Second):
		t.Fatal("full-profile activation did not drain the persisted publication intent")
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := component.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if started != 1 || acknowledged != 1 || !delivered {
		t.Fatalf("startup delivery started=%d acknowledged=%d delivered=%v", started, acknowledged, delivered)
	}
}

func TestConcurrentPublicationDeliveryConvergesOnOneRun(t *testing.T) {
	const runID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	intent := contracts.ContentPublicationIntentItem{
		Publication: contracts.PublicationPublishRequest{
			Locale: "en-US", ContentPublicationRevision: 12, SystemModelRevision: 5,
			IdempotencyKey: "parallel-content-publication-12",
		},
		StoreRevision: 28,
	}
	arrived := make(chan struct{})
	var mu sync.Mutex
	listCalls, publishCalls, ackCalls := 0, 0, 0
	delivered := false
	runByKey := map[string]string{}
	dispatch := deliveryDispatcher(func(_ context.Context, req contracts.Envelope) (contracts.Envelope, error) {
		var result any
		switch req.Key() {
		case contracts.ListContentPublicationIntentsOperation().Key:
			mu.Lock()
			listCalls++
			pending := !delivered
			if listCalls == 2 {
				close(arrived)
			}
			mu.Unlock()
			<-arrived // Both workers observe the same still-pending outbox item.
			page := contracts.ContentPublicationIntentPage{}
			if pending {
				page.Items = []contracts.ContentPublicationIntentItem{intent}
			}
			result = page
		case contracts.PublicationPublishOperation().Key:
			var trigger contracts.PublicationPublishRequest
			if err := json.Unmarshal(req.Payload, &trigger); err != nil || trigger != intent.Publication {
				return contracts.Envelope{}, errors.New("concurrent replay changed publication identity")
			}
			mu.Lock()
			publishCalls++
			runByKey[trigger.IdempotencyKey] = runID
			mu.Unlock()
			result = contracts.PublicationPublishResponse{RunID: runID, WorkflowStarted: true, State: "running"}
		case contracts.AcknowledgeContentPublicationIntentOperation().Key:
			var ack contracts.ContentPublicationIntentAck
			if err := json.Unmarshal(req.Payload, &ack); err != nil || ack.RunID != runID || ack.StoreRevision != intent.StoreRevision {
				return contracts.Envelope{}, errors.New("concurrent replay acknowledged a different run")
			}
			mu.Lock()
			ackCalls++
			delivered = true // Repeated confirmation of the same intent is idempotent.
			mu.Unlock()
			result = struct{}{}
		default:
			return contracts.Envelope{}, errors.New("unexpected operation")
		}
		raw, err := json.Marshal(result)
		return contracts.Envelope{OperationID: req.OperationID, Version: req.Version, Payload: raw}, err
	})
	errorsOut := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := deliverPublicationPage(context.Background(), dispatch, "", 1)
			errorsOut <- err
		}()
	}
	for range 2 {
		if err := <-errorsOut; err != nil {
			t.Fatalf("concurrent delivery: %v", err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if listCalls != 2 || publishCalls != 2 || ackCalls != 2 || !delivered || len(runByKey) != 1 || runByKey[intent.Publication.IdempotencyKey] != runID {
		t.Fatalf("calls list/publish/ack=%d/%d/%d delivered=%v logical runs=%v", listCalls, publishCalls, ackCalls, delivered, runByKey)
	}
}

func TestPublicationDeliveryRetriesDispatchFailureWithoutAcknowledging(t *testing.T) {
	const runID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	intent := contracts.ContentPublicationIntentItem{
		Publication: contracts.PublicationPublishRequest{
			Locale: "en-US", ContentPublicationRevision: 15, SystemModelRevision: 6,
			IdempotencyKey: "dispatch-retry-15",
		},
		StoreRevision: 33,
	}
	startErr := errors.New("Coordinator unavailable before workflow start")
	started, acknowledged := false, false
	startCalls, ackCalls := 0, 0
	dispatch := deliveryDispatcher(func(_ context.Context, req contracts.Envelope) (contracts.Envelope, error) {
		var result any
		switch req.Key() {
		case contracts.ListContentPublicationIntentsOperation().Key:
			page := contracts.ContentPublicationIntentPage{}
			if !acknowledged {
				page.Items = []contracts.ContentPublicationIntentItem{intent}
			}
			result = page
		case contracts.PublicationPublishOperation().Key:
			startCalls++
			if startCalls == 1 {
				return contracts.Envelope{}, startErr
			}
			started = true
			result = contracts.PublicationPublishResponse{RunID: runID, WorkflowStarted: true, State: "running"}
		case contracts.AcknowledgeContentPublicationIntentOperation().Key:
			ackCalls++
			if !started {
				return contracts.Envelope{}, errors.New("acknowledged before workflow start")
			}
			acknowledged = true
			result = struct{}{}
		default:
			return contracts.Envelope{}, errors.New("unexpected operation")
		}
		raw, err := json.Marshal(result)
		return contracts.Envelope{OperationID: req.OperationID, Version: req.Version, Payload: raw}, err
	})
	if _, err := deliverPublicationPage(context.Background(), dispatch, "", 1); !errors.Is(err, startErr) {
		t.Fatalf("first delivery error = %v, want dispatch failure", err)
	}
	if acknowledged || ackCalls != 0 {
		t.Fatal("intent acknowledged although workflow start failed")
	}
	if _, err := deliverPublicationPage(context.Background(), dispatch, "", 1); err != nil {
		t.Fatalf("retry delivery: %v", err)
	}
	if !acknowledged || startCalls != 2 || ackCalls != 1 {
		t.Fatalf("acknowledged=%v start calls=%d ack calls=%d", acknowledged, startCalls, ackCalls)
	}
}
