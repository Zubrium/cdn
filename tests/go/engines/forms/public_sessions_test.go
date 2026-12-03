package forms_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	recorddata "github.com/Zubrium/cdn/pkg/contracts"

	forms "github.com/Zubrium/cdn/engines/forms"
	formapi "github.com/Zubrium/cdn/engines/forms/presentation"
)

func TestPublicFormSessionValidatesAndAcceptsImmutableSubmission(t *testing.T) {
	api, _, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	admin := authenticatedContext(t, api)
	schema, err := api.SaveSchema(admin, formapi.SaveSchemaRequest{
		Key: "contact", Fields: map[string]any{
			"email":   map[string]any{"type": "email", "required": true},
			"message": map[string]any{"type": "text", "required": false, "max_length": 100},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	created, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
	})
	if err != nil || created.Token == "" || created.Session.FormID != schema.ID || len(created.Session.Fields) != 2 {
		t.Fatalf("CreateVisitorSession = %#v, %v", created, err)
	}
	resumed, err := api.GetVisitorSession(context.Background(), formapi.GetVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version}, Token: created.Token,
	})
	if err != nil || resumed.ID != created.Session.ID {
		t.Fatalf("GetVisitorSession = %#v, %v", resumed, err)
	}

	submit := formapi.SubmitVisitorResponseRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
		Token:             created.Token, IdempotencyKey: "submission-key-0001",
		Values: map[string]any{"email": "visitor@example.test", "message": "hello"},
	}
	first, err := api.SubmitVisitorResponse(context.Background(), submit)
	if err != nil || first.ID == "" {
		t.Fatalf("SubmitVisitorResponse = %#v, %v", first, err)
	}
	retry, err := api.SubmitVisitorResponse(context.Background(), submit)
	if err != nil || retry.ID != first.ID {
		t.Fatalf("idempotent submission retry = %#v, %v; want %q", retry, err, first.ID)
	}
	submit.Values = map[string]any{"email": "different@example.test"}
	if _, err := api.SubmitVisitorResponse(context.Background(), submit); !errors.Is(err, formapi.ErrConflict) {
		t.Fatalf("changed body with same idempotency key = %v, want conflict", err)
	}
	if _, err := api.SubmitVisitorResponse(context.Background(), formapi.SubmitVisitorResponseRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
		Token:             created.Token, IdempotencyKey: "submission-key-0002", Values: submit.Values,
	}); !errors.Is(err, formapi.ErrConflict) {
		t.Fatalf("second accepted answer for a completed session = %v, want conflict", err)
	}

	page, err := api.ListSubmissions(admin, formapi.ListSubmissionsRequest{FormID: schema.ID, Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != first.ID || page.Items[0].SchemaVersion != schema.Version {
		t.Fatalf("accepted submission page = %#v, %v", page, err)
	}
	byKey, err := api.ListSubmissions(admin, formapi.ListSubmissionsRequest{FormID: schema.ID, Key: schema.Key, Limit: 10})
	if err != nil || len(byKey.Items) != 1 || byKey.Items[0].ID != first.ID {
		t.Fatalf("submission filtered by form key %q = %#v, %v", schema.Key, byKey, err)
	}
	wrongKey, err := api.ListSubmissions(admin, formapi.ListSubmissionsRequest{FormID: schema.ID, Key: "another-key", Limit: 10})
	if err != nil || len(wrongKey.Items) != 0 {
		t.Fatalf("submission filtered by another key = %#v, %v", wrongKey, err)
	}
}

func TestBeginVisitorUploadChecksCurrentFileServiceGrantBeforeReservation(t *testing.T) {
	api, data, authorization, files := newEngine(t, recorddata.AccessLevelWrite, nil)
	schema, err := api.SaveSchema(authenticatedContext(t, api), formapi.SaveSchemaRequest{
		Key: "file-service-grant", Fields: map[string]any{
			"document": map[string]any{"type": "file", "required": true, "max_files": 1,
				"max_file_bytes": 1024, "allowed_content_types": []any{"image/png"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	binding := formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version}
	session, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{PublicFormBinding: binding})
	if err != nil {
		t.Fatal(err)
	}

	data.mu.Lock()
	beforeRecords := len(data.records)
	data.mu.Unlock()
	authorization.levels = map[string]recorddata.AccessLevel{"features": recorddata.AccessLevelDenied}
	_, err = api.BeginVisitorUpload(context.Background(), formapi.BeginVisitorUploadRequest{
		PublicFormBinding: binding, Token: session.Token, FieldID: "document", IdempotencyKey: "revoked-file-service-001",
		ContentType: "image/png", DeclaredSize: 1, RouteMaxBytes: 1024,
		RouteContentTypes: []string{"image/png"}, AccessGroup: "features",
	})
	if !errors.Is(err, formapi.ErrUnavailable) {
		t.Fatalf("upload with revoked file-service grant = %v, want unavailable", err)
	}
	if authorization.checkedSubject.Credential != "forms-file-service" || authorization.checkedGroups[0] != "features" ||
		authorization.checkedLevel != recorddata.AccessLevelWrite {
		t.Fatalf("file-service grant check used wrong capability: subject=%#v groups=%#v level=%d",
			authorization.checkedSubject, authorization.checkedGroups, authorization.checkedLevel)
	}
	data.mu.Lock()
	afterRecords := len(data.records)
	data.mu.Unlock()
	if afterRecords != beforeRecords {
		t.Fatalf("denied upload created a visitor reservation: records before=%d after=%d", beforeRecords, afterRecords)
	}
	if len(files.files) != 0 {
		t.Fatalf("denied upload created files: %#v", files.files)
	}
}

func TestPublicFormSessionV2PayloadUpcastsOnSubmit(t *testing.T) {
	api, data, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	schema, err := api.SaveSchema(authenticatedContext(t, api), formapi.SaveSchemaRequest{
		Key: "contact", Fields: map[string]any{"email": map[string]any{"type": "email", "required": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
	})
	if err != nil {
		t.Fatal(err)
	}

	var sessionKey recorddata.RecordKey
	var fixtureErr error
	data.mu.Lock()
	for key, record := range data.records {
		if key.Namespace != "forms/sessions" {
			continue
		}
		var payload map[string]json.RawMessage
		if fixtureErr = json.Unmarshal(record.Payload, &payload); fixtureErr != nil {
			break
		}
		delete(payload, "submission_form_key")
		var encoded []byte
		if encoded, fixtureErr = json.Marshal(payload); fixtureErr != nil {
			break
		}
		record.Payload = encoded
		record.PayloadVersion = 2
		data.records[key] = record
		sessionKey = key
		break
	}
	data.mu.Unlock()
	if fixtureErr != nil {
		t.Fatalf("construct version 2 session fixture: %v", fixtureErr)
	}
	if sessionKey.RecordKey == "" {
		t.Fatal("visitor session fixture not found")
	}

	if _, err := api.SubmitVisitorResponse(context.Background(), formapi.SubmitVisitorResponseRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
		Token:             session.Token, IdempotencyKey: "submission-key-v2-upcast",
		Values: map[string]any{"email": "visitor@example.test"},
	}); err != nil {
		t.Fatalf("submit from legacy version 2 session: %v", err)
	}
	stored, err := data.Get(context.Background(), sessionKey)
	if err != nil || stored.PayloadVersion != 3 {
		t.Fatalf("updated session payload = version %d, %v; want v3", stored.PayloadVersion, err)
	}
	var payload struct {
		State             string `json:"state"`
		SubmissionFormKey string `json:"submission_form_key"`
	}
	if err := json.Unmarshal(stored.Payload, &payload); err != nil || payload.State != "submitted" || payload.SubmissionFormKey != schema.Key {
		t.Fatalf("upcast submission payload = %#v, %v; want submitted with key %q", payload, err, schema.Key)
	}
}

func TestPublicFormSessionCannotSubmitInvalidOrUnknownValues(t *testing.T) {
	api, _, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	schema, err := api.SaveSchema(authenticatedContext(t, api), formapi.SaveSchemaRequest{
		Key: "contact", Fields: map[string]any{
			"email": map[string]any{"type": "email", "required": true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, values := range []map[string]any{
		{"email": "not-an-email"},
		{"email": "visitor@example.test", "admin": true},
		{},
	} {
		_, err := api.SubmitVisitorResponse(context.Background(), formapi.SubmitVisitorResponseRequest{
			PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
			Token:             session.Token, IdempotencyKey: "invalid-answer-0001", Values: values,
		})
		if !errors.Is(err, formapi.ErrInvalid) {
			t.Fatalf("invalid values %#v = %v, want invalid request", values, err)
		}
	}
	if page, err := api.ListSubmissions(authenticatedContext(t, api), formapi.ListSubmissionsRequest{FormID: schema.ID, Limit: 10}); err != nil || len(page.Items) != 0 {
		t.Fatalf("invalid answers created submissions: page=%#v err=%v", page, err)
	}
}

func TestCompletedUploadRetryRemainsSafeAfterItsFormWasSubmitted(t *testing.T) {
	api, _, _, files := newEngine(t, recorddata.AccessLevelWrite, nil)
	schema, err := api.SaveSchema(authenticatedContext(t, api), formapi.SaveSchemaRequest{
		Key: "attachments", Fields: map[string]any{
			"document": map[string]any{"type": "file", "required": true, "max_files": 1, "max_file_bytes": 1024, "allowed_content_types": []any{"application/pdf"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
	})
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := api.BeginVisitorUpload(context.Background(), formapi.BeginVisitorUploadRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
		Token:             session.Token, FieldID: "document", IdempotencyKey: "visitor-upload-key-001", ContentType: "application/pdf",
		DeclaredSize: 3, RouteMaxBytes: 1024, RouteContentTypes: []string{"application/pdf"}, AccessGroup: "uploads",
	})
	if err != nil {
		t.Fatal(err)
	}
	const fileID = "01938f7a-68af-7c10-a51d-78b6ca125312"
	const checksum = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	files.mu.Lock()
	files.files[fileID] = recorddata.File{ID: fileID, Groups: []string{"uploads"}, ContentType: "application/pdf", SHA256: checksum, Revision: 1, Size: 3}
	files.mu.Unlock()
	complete := formapi.CompleteVisitorUploadRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
		Token:             session.Token, ReservationID: reservation.ID, FileID: fileID, SHA256: checksum,
		ContentType: "application/pdf", Size: 3, AccessGroup: "uploads",
	}
	attachment, err := api.CompleteVisitorUpload(context.Background(), complete)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.SubmitVisitorResponse(context.Background(), formapi.SubmitVisitorResponseRequest{
		PublicFormBinding: complete.PublicFormBinding, Token: session.Token, IdempotencyKey: "submit-uploaded-file-01",
		Values: map[string]any{"document": []any{attachment.ID}},
	}); err != nil {
		t.Fatalf("submit uploaded file: %v", err)
	}
	retried, err := api.CompleteVisitorUpload(context.Background(), complete)
	if err != nil || retried.ID != attachment.ID || retried.FieldID != attachment.FieldID {
		t.Fatalf("retry of completed attachment after submit = %#v, %v; want same attachment %#v", retried, err, attachment)
	}
}

func TestPublicFormRouteVersionChangeRejectsExistingSession(t *testing.T) {
	api, _, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	admin := authenticatedContext(t, api)
	schema, err := api.SaveSchema(admin, formapi.SaveSchemaRequest{
		Key: "contact", Fields: map[string]any{"email": map[string]any{"type": "email", "required": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := api.SaveSchema(admin, formapi.SaveSchemaRequest{
		SchemaID: schema.ID, Key: schema.Key,
		Fields:           map[string]any{"email": map[string]any{"type": "email", "required": true}, "name": map[string]any{"type": "text", "required": false}},
		ExpectedRevision: schema.Revision,
	})
	if err != nil || updated.Version != schema.Version+1 {
		t.Fatalf("schema update = %#v, %v", updated, err)
	}
	_, err = api.SubmitVisitorResponse(context.Background(), formapi.SubmitVisitorResponseRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
		Token:             session.Token, IdempotencyKey: "stale-form-answer-01", Values: map[string]any{"email": "visitor@example.test"},
	})
	if !errors.Is(err, formapi.ErrExpired) {
		t.Fatalf("schema update did not cancel the old visitor session: %v", err)
	}
}

func TestPublicFormSubmissionPinsSchemaKeyDuringConcurrentRename(t *testing.T) {
	api, data, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	admin := authenticatedContext(t, api)
	schema, err := api.SaveSchema(admin, formapi.SaveSchemaRequest{
		Key: "contact", Fields: map[string]any{"email": map[string]any{"type": "email", "required": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
	})
	if err != nil {
		t.Fatal(err)
	}
	data.afterNextBatch = func() {
		_, saveErr := api.SaveSchema(admin, formapi.SaveSchemaRequest{
			SchemaID: schema.ID, Key: "contact-renamed", Fields: schema.Fields, ExpectedRevision: schema.Revision,
		})
		if saveErr != nil {
			t.Errorf("rename after submission reservation: %v", saveErr)
		}
	}

	receipt, err := api.SubmitVisitorResponse(context.Background(), formapi.SubmitVisitorResponseRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
		Token:             session.Token, IdempotencyKey: "submission-key-concurrent-rename",
		Values: map[string]any{"email": "visitor@example.test"},
	})
	if err != nil || receipt.ID == "" {
		t.Fatalf("submission racing schema rename = %#v, %v", receipt, err)
	}

	oldKey, err := api.ListSubmissions(admin, formapi.ListSubmissionsRequest{FormID: schema.ID, Key: schema.Key, Limit: 10})
	if err != nil || len(oldKey.Items) != 1 || oldKey.Items[0].ID != receipt.ID {
		t.Fatalf("submission accepted under schema v%d must retain form key %q: page=%#v err=%v", schema.Version, schema.Key, oldKey, err)
	}
	newKey, err := api.ListSubmissions(admin, formapi.ListSubmissionsRequest{FormID: schema.ID, Key: "contact-renamed", Limit: 10})
	if err != nil || len(newKey.Items) != 0 {
		t.Fatalf("submission from schema v%d was indexed under the later key: page=%#v err=%v", schema.Version, newKey, err)
	}
}

func TestPublicFormSessionV2PendingRecoveryFailsClosedAfterSchemaRename(t *testing.T) {
	api, data, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	admin := authenticatedContext(t, api)
	schema, err := api.SaveSchema(admin, formapi.SaveSchemaRequest{
		Key: "contact", Fields: map[string]any{"email": map[string]any{"type": "email", "required": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	session, err := api.CreateVisitorSession(context.Background(), formapi.CreateVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version},
	})
	if err != nil {
		t.Fatal(err)
	}

	var sessionKey recorddata.RecordKey
	var fixtureErr error
	data.mu.Lock()
	for key, record := range data.records {
		if key.Namespace != "forms/sessions" {
			continue
		}
		var payload map[string]json.RawMessage
		if fixtureErr = json.Unmarshal(record.Payload, &payload); fixtureErr != nil {
			break
		}
		payload["state"] = json.RawMessage(`"submitting"`)
		payload["submission_id"] = json.RawMessage(`"legacy-submission-id"`)
		payload["submission_key_hash"] = json.RawMessage(`"legacy-key-hash"`)
		payload["submission_fingerprint"] = json.RawMessage(`"legacy-fingerprint"`)
		payload["submission_values"] = json.RawMessage(`{"email":"visitor@example.test"}`)
		payload["submission_attachments"] = json.RawMessage(`[]`)
		payload["submission_created_at"] = json.RawMessage(`"2026-12-02T00:00:00Z"`)
		payload["used_upload_ids"] = json.RawMessage(`[]`)
		delete(payload, "submission_form_key")
		var encoded []byte
		if encoded, fixtureErr = json.Marshal(payload); fixtureErr != nil {
			break
		}
		record.Payload = encoded
		record.PayloadVersion = 2
		data.records[key] = record
		sessionKey = key
		break
	}
	data.mu.Unlock()
	if fixtureErr != nil {
		t.Fatalf("construct legacy pending session fixture: %v", fixtureErr)
	}
	if sessionKey.RecordKey == "" {
		t.Fatal("visitor session fixture not found")
	}

	if _, err := api.SaveSchema(admin, formapi.SaveSchemaRequest{
		SchemaID: schema.ID, Key: "contact-renamed", Fields: schema.Fields, ExpectedRevision: schema.Revision,
	}); err != nil {
		t.Fatalf("rename schema while legacy submission is pending: %v", err)
	}
	_, err = api.GetVisitorSession(context.Background(), formapi.GetVisitorSessionRequest{
		PublicFormBinding: formapi.PublicFormBinding{FormID: schema.ID, SchemaVersion: schema.Version}, Token: session.Token,
	})
	if !errors.Is(err, formapi.ErrUnavailable) {
		t.Fatalf("unrecoverable legacy form key = %v, want fail-closed unavailable", err)
	}
	stored, err := data.Get(context.Background(), sessionKey)
	if err != nil || stored.PayloadVersion != 2 {
		t.Fatalf("failed recovery must preserve its source record, version=%d err=%v", stored.PayloadVersion, err)
	}
}

func TestSchemaValidationRejectsUnsupportedAndUnsafeFieldDefinitions(t *testing.T) {
	api, data, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	for _, fields := range []map[string]any{
		{"value": map[string]any{"type": "unknown", "required": false}},
		{"value": map[string]any{"type": "text", "required": false, "pattern": "("}},
		{"value": map[string]any{"type": "select", "required": false}},
		{"upload": map[string]any{"type": "file", "required": false, "max_files": 1, "max_file_bytes": 1024, "allowed_content_types": []any{"text/html"}}},
	} {
		if _, err := api.SaveSchema(authenticatedContext(t, api), formapi.SaveSchemaRequest{
			Key: "invalid", Fields: fields,
		}); !errors.Is(err, formapi.ErrInvalid) {
			t.Fatalf("invalid field schema %#v = %v, want invalid", fields, err)
		}
	}
	if len(data.records) != 0 {
		t.Fatalf("invalid schemas persisted %d records", len(data.records))
	}
}

func TestSchemaAcceptsExplicitSupportedFieldTypesAndConstraints(t *testing.T) {
	api, _, _, _ := newEngine(t, recorddata.AccessLevelWrite, nil)
	schema, err := api.SaveSchema(authenticatedContext(t, api), formapi.SaveSchemaRequest{
		Key: "typed-contact", Fields: map[string]any{
			"name":       map[string]any{"type": "text", "required": true, "min_length": 2, "max_length": 80, "pattern": "^[A-Za-z ]+$"},
			"email":      map[string]any{"type": "email", "required": true, "max_length": 120},
			"age":        map[string]any{"type": "number", "required": false, "minimum": 18, "maximum": 120},
			"subscribe":  map[string]any{"type": "boolean", "required": false},
			"department": map[string]any{"type": "select", "required": true, "options": []any{"sales", "support"}},
			"document":   map[string]any{"type": "file", "required": false, "max_files": 2, "max_file_bytes": 1048576, "allowed_content_types": []any{"application/pdf", "image/png"}},
		},
	})
	if err != nil {
		t.Fatalf("valid explicit field definitions were rejected: %v", err)
	}
	if len(schema.Fields) != 6 {
		t.Fatalf("schema did not persist all typed fields: %#v", schema.Fields)
	}
}

var _ formapi.API = (*forms.Engine)(nil)
