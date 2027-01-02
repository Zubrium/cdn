package composition

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	loaderapi "github.com/Zubrium/cdn/engines/loader/features/files/pkg"
	"github.com/Zubrium/cdn/main/internal/bus"
	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/google/uuid"
)

type directTestLoader struct {
	*routerPublicTestLoader
	id          string
	bodies      []string
	partNumbers []int
	abortCalls  int
	putError    error
	state       string
}

func (l *directTestLoader) BeginUpload(_ context.Context, input loaderapi.BeginUploadInput) (loaderapi.UploadSession, error) {
	l.beginCalls++
	l.beginInput = input
	return loaderapi.UploadSession{ID: l.id, State: l.state, PartSize: 5}, nil
}

func (l *directTestLoader) PutUploadPart(_ context.Context, id string, number int, size int64, checksum string, body io.Reader) (loaderapi.UploadSession, error) {
	l.putCalls++
	if l.putError != nil {
		return loaderapi.UploadSession{}, l.putError
	}
	b, err := io.ReadAll(body)
	if err != nil {
		return loaderapi.UploadSession{}, err
	}
	sum := sha256.Sum256(b)
	if id != l.id || size != int64(len(b)) || checksum != hex.EncodeToString(sum[:]) {
		return loaderapi.UploadSession{}, errors.New("invalid part")
	}
	l.bodies = append(l.bodies, string(b))
	l.partNumbers = append(l.partNumbers, number)
	return loaderapi.UploadSession{ID: l.id, State: l.state, PartSize: 5}, nil
}

func (l *directTestLoader) AbortUpload(context.Context, string) error {
	l.abortCalls++
	return nil
}

func TestPublicLoaderTransferModes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		declared   int64
		mode       contracts.PublicLoaderTransferMode
		staged     int
		parts      int
		wantError  bool
	}{
		{"single", "hello", 5, contracts.PublicLoaderTransferDirect, 0, 1, false},
		{"short", "hi", 2, contracts.PublicLoaderTransferDirect, 0, 1, false},
		{"empty", "", 0, contracts.PublicLoaderTransferDirect, 0, 0, false},
		{"truncated", "hi", 5, "", 0, 0, true},
		{"excess", "hello!", 5, "", 0, 0, true},
		{"zero excess", "x", 0, "", 0, 0, true},
		{"multipart", "abcdefgh", 8, contracts.PublicLoaderTransferStaged, 2, 2, false},
		{"unknown", "hello", -1, contracts.PublicLoaderTransferStaged, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loader := &directTestLoader{routerPublicTestLoader: &routerPublicTestLoader{}, id: uuid.NewString(), state: "uploading"}
			staging := newRouterPublicTestStaging()
			provider := &routerPublicLoaderProvider{api: loader, staging: staging, authorization: routerPublicTestAuthorization{}, credential: "router", partSize: 5, maxFileBytes: 100, maxParts: 20}
			streams := bus.NewScopedStreams()
			defer streams.Close()
			ref, err := streams.AddReader(io.NopCloser(strings.NewReader(tc.body)))
			if err != nil {
				t.Fatal(err)
			}
			ctx := contracts.WithStreamCapability(context.WithValue(context.Background(), routerPublicModuleKey{}, routerPublicLoaderModuleID), streams)
			request := contracts.PublicLoaderBeginUploadRequest{Stream: ref, Name: "file", IdempotencyKey: "1111111111111111", ContentType: "image/png", DeclaredSize: tc.declared, MaxBytes: 100, PartSize: 5, Groups: []string{"uploads"}}
			session, err := provider.beginUpload(ctx, request)
			if tc.wantError {
				if err == nil || loader.beginCalls != 0 || staging.putCalls != 0 {
					t.Fatalf("error=%v begin=%d staged=%d", err, loader.beginCalls, staging.putCalls)
				}
				return
			}
			if err != nil || session.Validate() != nil || session.TransferMode != tc.mode || staging.putCalls != tc.staged || loader.putCalls != tc.parts || len(session.StagedParts) != tc.staged {
				t.Fatalf("session=%+v error=%v staged=%d parts=%d", session, err, staging.putCalls, loader.putCalls)
			}
			if strings.Join(loader.bodies, "") != tc.body {
				t.Fatalf("parts=%q", loader.bodies)
			}
			sum := sha256.Sum256([]byte(tc.body))
			if loader.beginInput.SHA256 != hex.EncodeToString(sum[:]) {
				t.Fatal("incorrect body checksum")
			}
		})
	}
}

func TestPublicLoaderDirectFailureAndReplay(t *testing.T) {
	for _, state := range []string{"uploading", "committed"} {
		t.Run(state, func(t *testing.T) {
			loader := &directTestLoader{routerPublicTestLoader: &routerPublicTestLoader{}, id: uuid.NewString(), state: state, putError: errors.New("storage unavailable")}
			staging := newRouterPublicTestStaging()
			provider := &routerPublicLoaderProvider{api: loader, staging: staging, authorization: routerPublicTestAuthorization{}, credential: "router", partSize: 5, maxFileBytes: 100, maxParts: 20}
			streams := bus.NewScopedStreams()
			defer streams.Close()
			ref, err := streams.AddReader(io.NopCloser(strings.NewReader("hello")))
			if err != nil {
				t.Fatal(err)
			}
			ctx := contracts.WithStreamCapability(context.WithValue(context.Background(), routerPublicModuleKey{}, routerPublicLoaderModuleID), streams)
			session, err := provider.beginUpload(ctx, contracts.PublicLoaderBeginUploadRequest{Stream: ref, Name: "file", IdempotencyKey: "1111111111111111", ContentType: "image/png", DeclaredSize: 5, MaxBytes: 10, PartSize: 5, Groups: []string{"uploads"}})
			if state == "uploading" {
				if err == nil || loader.abortCalls != 1 || loader.putCalls != 1 {
					t.Fatalf("error=%v abort=%d put=%d", err, loader.abortCalls, loader.putCalls)
				}
			} else if err != nil || session.ID != loader.id || loader.putCalls != 0 || loader.abortCalls != 0 {
				t.Fatalf("session=%+v error=%v abort=%d put=%d", session, err, loader.abortCalls, loader.putCalls)
			}
			if staging.putCalls != 0 {
				t.Fatal("unexpected staging write")
			}
		})
	}
}

type deniedDirectUploadAuthorization struct{ routerPublicTestAuthorization }

func (deniedDirectUploadAuthorization) RequireGroupLevel(context.Context, contracts.AuthorizationSubject, []string, contracts.AccessLevel) error {
	return contracts.ErrAccessForbidden
}

type directUploadReadProbe struct{ reads int }

func (p *directUploadReadProbe) Read([]byte) (int, error) {
	p.reads++
	return 0, io.EOF
}

func TestPublicLoaderDirectAuthorizationPrecedesBodyRead(t *testing.T) {
	loader := &directTestLoader{routerPublicTestLoader: &routerPublicTestLoader{}, id: uuid.NewString(), state: "uploading"}
	staging := newRouterPublicTestStaging()
	provider := &routerPublicLoaderProvider{api: loader, staging: staging, authorization: deniedDirectUploadAuthorization{}, credential: "router", partSize: 5, maxFileBytes: 100, maxParts: 20}
	streams := bus.NewScopedStreams()
	defer streams.Close()
	probe := &directUploadReadProbe{}
	ref, err := streams.AddReader(io.NopCloser(probe))
	if err != nil {
		t.Fatal(err)
	}
	ctx := contracts.WithStreamCapability(context.WithValue(context.Background(), routerPublicModuleKey{}, routerPublicLoaderModuleID), streams)
	_, err = provider.beginUpload(ctx, contracts.PublicLoaderBeginUploadRequest{Stream: ref, Name: "file", IdempotencyKey: "1111111111111111", ContentType: "image/png", DeclaredSize: 5, MaxBytes: 10, PartSize: 5, Groups: []string{"uploads"}})
	if !errors.Is(err, contracts.ErrPublicForbidden) || probe.reads != 0 || loader.beginCalls != 0 || staging.putCalls != 0 {
		t.Fatalf("error=%v reads=%d begin=%d staged=%d", err, probe.reads, loader.beginCalls, staging.putCalls)
	}
}
