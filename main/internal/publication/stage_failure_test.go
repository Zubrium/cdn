package publication

import (
	"errors"
	"fmt"
	"testing"
)

func TestStageFailureCodesAreBounded(t *testing.T) {
	secret := errors.New("password=secret")
	for _, test := range []struct {
		stage string
		err   error
		want  string
	}{
		{"build_input", secret, "build_input_failed"},
		{"artifact_package", secret, "artifact_package_failed"},
		{"activate", secret, "activate_failed"},
		{"password=secret", secret, "publication_failed"},
		{"build_start", fmt.Errorf("wrapped: %w", ErrStale), "stale_build_input"},
		{"activate", ErrConflict, "router_cas_conflict"},
	} {
		failure := &StageFailure{Stage: test.stage, Err: test.err}
		if got := errorCode(failure); got != test.want {
			t.Errorf("stage %q: got %q, want %q", test.stage, got, test.want)
		}
	}
}
