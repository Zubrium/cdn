package application_test

import (
	"context"
	"encoding/json"
	"testing"

	platform "github.com/Zubrium/cdn/engines/website/application/platform"
	websiteapi "github.com/Zubrium/cdn/engines/website/presentation"
	websiterepo "github.com/Zubrium/cdn/engines/website/repository"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestMarkSnapshotReadyPublishesAfterDurableCommit(t *testing.T) {
	store := newMemoryStore()
	rootID := "66666666-6666-4666-8666-666666666666"
	putSnapshot(t, store, rootID, 1)
	putSnapshotWithState(t, store, snapshotA, 3, "provisioning")
	setSnapshotParent(t, store, snapshotA, rootID, "Home", 7)
	initiator := "11111111-1111-4111-8111-111111111111"
	initiatorPayload, err := json.Marshal(struct {
		PrincipalID string `json:"principal_id"`
	}{PrincipalID: initiator})
	if err != nil {
		t.Fatal(err)
	}
	store.records[websiterepo.SnapshotInitiatorKey(snapshotA)] = contracts.Record{
		Payload: initiatorPayload, PayloadVersion: 1, Revision: 1,
	}

	publisher := &notificationRecorder{publish: func(_ context.Context, principalID string, event contracts.AdminNotificationEvent) error {
		if principalID != initiator {
			t.Fatalf("notification principal = %q, want original initiator %q", principalID, initiator)
		}
		stored := store.records[snapshotRecordKey(snapshotA)]
		var snapshot websiteapi.Snapshot
		if err := json.Unmarshal(stored.Payload, &snapshot); err != nil {
			t.Fatal(err)
		}
		if snapshot.State != "ready" || snapshot.Revision != 4 {
			t.Fatalf("notification sent before durable ready commit: %#v", snapshot)
		}
		if event.Type != contracts.AdminNotificationSnapshotStateChanged || event.SnapshotID != snapshotA || event.State != "ready" {
			t.Fatalf("notification = %#v", event)
		}
		return nil
	}}
	config := websiteConfig()
	config.Notifications = publisher
	service := newService(t, store, platform.AccessLevelWrite, config)
	ctx, err := service.Authenticate(context.Background(), "credential")
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := service.MarkSnapshotReady(ctx, snapshotA, 3)
	if err != nil {
		t.Fatalf("MarkSnapshotReady: %v", err)
	}
	if snapshot.State != "ready" || publisher.calls != 1 {
		t.Fatalf("snapshot=%#v notification calls=%d, want ready and one event", snapshot, publisher.calls)
	}
}

type notificationRecorder struct {
	calls   int
	publish func(context.Context, string, contracts.AdminNotificationEvent) error
}

func (recorder *notificationRecorder) Publish(ctx context.Context, principalID string, event contracts.AdminNotificationEvent) error {
	recorder.calls++
	return recorder.publish(ctx, principalID, event)
}
