package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/presentation/router/publicupload"
)

const (
	formsExpiryFormID        = "5b4ce75c-c2f5-47e5-95a4-6422bc1986b0"
	formsExpiryFileSetID     = "48b30ba1-f734-4f2c-9e50-7c5f8ee1327c"
	formsExpiryReservationID = "1759fd96-c5ba-49dc-b1b4-9a17f2a0bc59"
	formsExpiryFileID        = "33c631d0-06e4-4a63-a31d-3e7ed1ba1721"
)

type routerFormsExpiryStreams struct{ ref contracts.StreamRef }

func (streams *routerFormsExpiryStreams) AddReader(io.ReadCloser) (contracts.StreamRef, error) {
	return streams.ref, nil
}
func (*routerFormsExpiryStreams) OpenRead(context.Context, contracts.StreamRef) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("hello")), nil
}
func (*routerFormsExpiryStreams) OpenWrite(context.Context, contracts.StreamRef) (io.WriteCloser, error) {
	return nil, contracts.ErrStreamUnavailable
}
func (*routerFormsExpiryStreams) Close() error { return nil }

type routerFormsExpiryBody struct {
	io.Reader
	ref contracts.StreamRef
}

func (body routerFormsExpiryBody) StreamReference() contracts.StreamRef { return body.ref }

type routerFormsExpiryAuthorization struct{}

func (routerFormsExpiryAuthorization) Authenticate(context.Context, string) (contracts.AuthorizationSubject, contracts.Principal, error) {
	return contracts.AuthorizationSubject{Credential: "router"}, contracts.Principal{Active: true}, nil
}
func (routerFormsExpiryAuthorization) RequireGroupLevel(context.Context, contracts.AuthorizationSubject, []string, contracts.AccessLevel) error {
	return nil
}

type routerFormsExpiryForms struct {
	contracts.PublicFormsVisitor
	reservation contracts.PublicVisitorUploadReservation
	completeErr error
	beginCalls  int
	abortCalls  []contracts.PublicAbortVisitorUploadRequest
}

func (forms *routerFormsExpiryForms) BeginVisitorUpload(context.Context, contracts.PublicBeginVisitorUploadRequest) (contracts.PublicVisitorUploadReservation, error) {
	forms.beginCalls++
	return forms.reservation, nil
}
func (forms *routerFormsExpiryForms) CompleteVisitorUpload(context.Context, contracts.PublicCompleteVisitorUploadRequest) (contracts.PublicVisitorAttachment, error) {
	return contracts.PublicVisitorAttachment{}, forms.completeErr
}
func (forms *routerFormsExpiryForms) AbortVisitorUpload(_ context.Context, request contracts.PublicAbortVisitorUploadRequest) error {
	forms.abortCalls = append(forms.abortCalls, request)
	return nil
}

type routerFormsExpiryLoader struct {
	file       contracts.PublicLoaderFile
	fileSet    contracts.PublicLoaderFileSet
	deleted    []contracts.PublicLoaderDeleteFileRequest
	addedToSet bool
	committed  bool
}

func (*routerFormsExpiryLoader) PutPart(context.Context, contracts.PublicLoaderPutPartRequest) (contracts.PublicLoaderUploadSession, error) {
	return contracts.PublicLoaderUploadSession{}, contracts.ErrPublicUnavailable
}
func (loader *routerFormsExpiryLoader) BeginUpload(_ context.Context, request contracts.PublicLoaderBeginUploadRequest, _ contracts.PublicUploadStreams) (contracts.PublicLoaderUploadSession, error) {
	return contracts.PublicLoaderUploadSession{ID: formsExpiryReservationID, State: "uploading", PartSize: request.PartSize, TransferMode: contracts.PublicLoaderTransferDirect}, nil
}
func (loader *routerFormsExpiryLoader) Commit(context.Context, contracts.PublicLoaderCommitRequest) (contracts.PublicLoaderFile, error) {
	loader.committed = true
	return loader.file, nil
}
func (*routerFormsExpiryLoader) Abort(context.Context, contracts.PublicLoaderAbortRequest) error {
	return nil
}
func (loader *routerFormsExpiryLoader) StatFile(_ context.Context, request contracts.PublicLoaderStatFileRequest) (contracts.PublicLoaderFile, error) {
	if request.FileID != loader.file.ID {
		return contracts.PublicLoaderFile{}, contracts.ErrPublicNotFound
	}
	return loader.file, nil
}
func (loader *routerFormsExpiryLoader) DeleteFile(_ context.Context, request contracts.PublicLoaderDeleteFileRequest) error {
	loader.deleted = append(loader.deleted, request)
	return nil
}
func (loader *routerFormsExpiryLoader) GetFileSet(_ context.Context, request contracts.PublicLoaderGetFileSetRequest) (contracts.PublicLoaderFileSet, error) {
	if request.FileSetID != loader.fileSet.ID {
		return contracts.PublicLoaderFileSet{}, contracts.ErrPublicNotFound
	}
	return loader.fileSet, nil
}
func (loader *routerFormsExpiryLoader) AddFileToSet(context.Context, contracts.PublicLoaderAddFileSetRequest) (contracts.PublicLoaderFileSet, error) {
	loader.addedToSet = true
	return loader.fileSet, nil
}

func TestRouterFormsUploadScenario(t *testing.T) {
	t.Run("FORMS-009", func(t *testing.T) {
		streams := &routerFormsExpiryStreams{ref: "forms-expiry-stream"}
		file := contracts.PublicLoaderFile{ID: formsExpiryFileID, Name: "form-upload", ContentType: "image/png", Size: 5,
			SHA256: strings.Repeat("a", 64), Revision: 7, Groups: []string{"uploads"}}
		loader := &routerFormsExpiryLoader{file: file,
			fileSet: contracts.PublicLoaderFileSet{ID: formsExpiryFileSetID, ManagementGroup: "uploads"}}
		forms := &routerFormsExpiryForms{
			reservation: contracts.PublicVisitorUploadReservation{ID: formsExpiryReservationID, FieldID: "document", MaxBytes: 10},
			completeErr: errors.Join(errors.New("expired visitor session"), contracts.ErrPublicExpired),
		}
		operation, err := publicupload.New(loader, publicupload.Config{
			Credential: "router-service-credential", GroupAuthorization: routerFormsExpiryAuthorization{},
			MaxFileBytes: 100, PartSize: 5, MaxParts: 20, MaxConcurrentUploads: 1,
			AllowedContentTypes: []string{"image/png"}, Forms: forms,
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(map[string]any{
			"enabled": true, "access_group": "uploads", "file_set_id": formsExpiryFileSetID,
			"max_bytes": 10, "allowed_content_types": []string{"image/png"},
			"form": map[string]any{"enabled": true, "form_id": formsExpiryFormID, "schema_version": 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = operation.Execute(context.Background(), raw, contracts.PublicOperationRequest{
			Method: "POST", EscapedPath: "/qa/form-upload", Query: "field=document", ContentType: "image/png",
			ContentLength: 5, IdempotencyKey: "forms-expiry-idempotency-key",
			Body: routerFormsExpiryBody{Reader: strings.NewReader("hello"), ref: streams.ref}, Streams: streams,
			FormSessionTokens: map[string]string{formsExpiryFormID: "visitor-token"},
		})
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if forms.beginCalls != 1 || !loader.committed {
			t.Fatalf("upload lifecycle: begin=%d committed=%v", forms.beginCalls, loader.committed)
		}
		if len(loader.deleted) != 1 || loader.deleted[0].FileID != file.ID || loader.deleted[0].Revision != file.Revision {
			t.Fatalf("committed expired-session file was not deleted with its observed revision: %#v", loader.deleted)
		}
		if len(forms.abortCalls) != 1 || forms.abortCalls[0].ReservationID != formsExpiryReservationID || forms.abortCalls[0].Token != "visitor-token" {
			t.Fatalf("form reservation was not aborted: %#v", forms.abortCalls)
		}
		if loader.addedToSet {
			t.Fatal("expired-session file was added to the FileSet")
		}
	})
}
