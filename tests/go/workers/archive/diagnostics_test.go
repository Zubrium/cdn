package archive

import (
	"context"
	"errors"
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
