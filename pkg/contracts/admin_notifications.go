package contracts

import (
	"context"
	"regexp"

	"github.com/google/uuid"
)

const (
	AdminNotificationSnapshotStateChanged       = "snapshot.state_changed"
	AdminNotificationFeatureImportStateChanged  = "feature_import.state_changed"
	AdminNotificationMediaRenditionStateChanged = "media_rendition.state_changed"
)

var (
	adminNotificationStatePattern  = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	adminNotificationErrorPattern  = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	adminNotificationDigestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// AdminNotificationEvent is a bounded hint about a committed Website state
// transition. It carries no user input, credentials, or resource contents.
type AdminNotificationEvent struct {
	Type          string `json:"type"`
	SnapshotID    string `json:"snapshot_id,omitempty"`
	ImportID      string `json:"import_id,omitempty"`
	MediaID       string `json:"media_id,omitempty"`
	ProfileDigest string `json:"profile_digest,omitempty"`
	State         string `json:"state"`
	ErrorCode     string `json:"error_code,omitempty"`
}

func (event AdminNotificationEvent) Validate() error {
	if !adminNotificationStatePattern.MatchString(event.State) ||
		(event.ErrorCode != "" && !adminNotificationErrorPattern.MatchString(event.ErrorCode)) {
		return ErrInvalidOperation
	}
	validID := func(value string) bool {
		id, err := uuid.Parse(value)
		return err == nil && id != uuid.Nil
	}
	switch event.Type {
	case AdminNotificationSnapshotStateChanged:
		if validID(event.SnapshotID) && event.ImportID == "" && event.MediaID == "" && event.ProfileDigest == "" {
			return nil
		}
	case AdminNotificationFeatureImportStateChanged:
		if validID(event.ImportID) && event.SnapshotID == "" && event.MediaID == "" && event.ProfileDigest == "" {
			return nil
		}
	case AdminNotificationMediaRenditionStateChanged:
		if validID(event.MediaID) && adminNotificationDigestPattern.MatchString(event.ProfileDigest) && event.SnapshotID == "" && event.ImportID == "" {
			return nil
		}
	}
	return ErrInvalidOperation
}

type AdminNotificationPublishRequest struct {
	PrincipalID string                 `json:"principal_id"`
	Event       AdminNotificationEvent `json:"event"`
}

type AdminNotificationPublishResponse struct{}

func AdminNotificationPublishOperation() Operation[AdminNotificationPublishRequest, AdminNotificationPublishResponse] {
	return Operation[AdminNotificationPublishRequest, AdminNotificationPublishResponse]{
		Key: Key{ID: "admin.notifications.publish", Version: 1},
		Validate: func(request AdminNotificationPublishRequest) error {
			principalID, err := uuid.Parse(request.PrincipalID)
			if err != nil || principalID == uuid.Nil || request.Event.Validate() != nil {
				return ErrInvalidOperation
			}
			return nil
		},
	}
}

type AdminNotificationPublisher interface {
	Publish(context.Context, string, AdminNotificationEvent) error
}

type adminNotificationClient struct{ dispatcher Dispatcher }

func NewAdminNotificationPublisher(dispatcher Dispatcher) (AdminNotificationPublisher, error) {
	if dispatcher == nil {
		return nil, ErrDispatcherUnavailable
	}
	return adminNotificationClient{dispatcher: dispatcher}, nil
}

func (client adminNotificationClient) Publish(ctx context.Context, principalID string, event AdminNotificationEvent) error {
	_, err := Call(ctx, client.dispatcher, AdminNotificationPublishOperation(), AdminNotificationPublishRequest{
		PrincipalID: principalID, Event: event,
	})
	return err
}
