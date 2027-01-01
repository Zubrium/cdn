package archive

import (
	"context"
	"errors"
	recorddata "github.com/Zubrium/cdn/pkg/contracts"
	"io"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
)

func TestArchiveFailureDetailsExposeOnlyBoundedClasses(t *testing.T) {
	secret := errors.New("private credential value")
	for _, tc := range []struct {
		err           error
		stage, reason string
	}{
		{atStage("load_progress", contracts.ErrRecordUnavailable), "load_progress", "record_unavailable"},
		{atStage("read_source", contracts.ErrFileForbidden), "read_source", "forbidden"},
		{atStage("save_progress", context.DeadlineExceeded), "save_progress", "deadline"},
		{atStage("outer", atStage("target_set", secret)), "target_set", "failed"},
		{secret, "dispatch", "failed"},
	} {
		stage, reason := FailureDetails(tc.err)
		if stage != tc.stage || reason != tc.reason || strings.Contains(stage+reason, "private") {
			t.Fatalf("unexpected diagnostic %q %q", stage, reason)
		}
	}
	if !errors.Is(atStage("read_source", secret), secret) {
		t.Fatal("cause was lost")
	}
}

type failingProgress struct{ err error }

func (f failingProgress) Get(context.Context, recorddata.RecordKey) (recorddata.Record, error) {
	return recorddata.Record{}, f.err
}

func (f failingProgress) Put(context.Context, recorddata.RecordKey, recorddata.RecordValue, int64) (recorddata.Record, error) {
	return recorddata.Record{}, f.err
}

type failingSource struct {
	*fakeCoreFiles
	err error
}

func (f failingSource) ReadFile(context.Context, string) (io.ReadCloser, contracts.File, error) {
	return nil, contracts.File{}, f.err
}

func TestArchiveImportReportsFailingBoundary(t *testing.T) {
	files := &fakeCoreFiles{}
	handler := testHandler(t, files, nil)
	cause := errors.New("sensitive backend details")
	handler.progress = failingProgress{cause}
	_, err := handler.Import(context.Background(), Request{TaskID: "task", SourceFileID: "file"})
	stage, reason := FailureDetails(err)
	if stage != "load_progress" || reason != "failed" || !errors.Is(err, cause) {
		t.Fatalf("progress: %s %s %v", stage, reason, err)
	}
	handler.progress = files.progress
	handler.files = failingSource{fakeCoreFiles: files, err: cause}
	_, err = handler.Import(context.Background(), Request{TaskID: "task", SourceFileID: "file"})
	stage, reason = FailureDetails(err)
	if stage != "read_source" || reason != "failed" || !errors.Is(err, cause) {
		t.Fatalf("source: %s %s %v", stage, reason, err)
	}
}
