package bus_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestAdminNotificationPublisherIsRestrictedToWebsiteModule(t *testing.T) {
	key := contracts.AdminNotificationPublishOperation().Key
	dispatcher, err := bus.NewAllowlisted(bus.ConcurrencyLimits{MaxInFlight: 4}, key)
	if err != nil {
		t.Fatal(err)
	}
	principalID := "11111111-1111-4111-8111-111111111111"
	var published contracts.AdminNotificationEvent
	if err := bus.RegisterAdminNotificationPublisher(dispatcher, func(_ context.Context, gotPrincipal string, event contracts.AdminNotificationEvent) error {
		if gotPrincipal != principalID {
			t.Fatalf("principal = %q, want %q", gotPrincipal, principalID)
		}
		published = event
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := dispatcher.Seal(); err != nil {
		t.Fatal(err)
	}
	event := contracts.AdminNotificationEvent{
		Type:       contracts.AdminNotificationSnapshotStateChanged,
		SnapshotID: "22222222-2222-4222-8222-222222222222", State: "ready",
	}
	websiteClient, err := contracts.NewAdminNotificationPublisher(bus.NewModuleDispatcher(dispatcher, "engine.website"))
	if err != nil {
		t.Fatal(err)
	}
	if err := websiteClient.Publish(context.Background(), principalID, event); err != nil {
		t.Fatalf("Website publish: %v", err)
	}
	if published != event {
		t.Fatalf("published event = %#v, want %#v", published, event)
	}
	contentClient, err := contracts.NewAdminNotificationPublisher(bus.NewModuleDispatcher(dispatcher, "engine.content"))
	if err != nil {
		t.Fatal(err)
	}
	if err := contentClient.Publish(context.Background(), principalID, event); !errors.Is(err, bus.ErrOperationNotAllowedForModule) {
		t.Fatalf("Content notification error = %v, want module-scoped denial", err)
	}
}
