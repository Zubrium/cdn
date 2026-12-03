package prerender

import (
	"errors"
	"strings"
	"testing"
)

func TestSandboxFailureCodesAreBoundedAndDoNotExposeProcessOutput(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		want   string
	}{
		{name: "feature lifecycle", stderr: "Error: render_failed at /tmp/private-feature.js", want: "feature_render_failed"},
		{name: "style load", stderr: "Error: style_unavailable /secret/path", want: "feature_style_unavailable"},
		{name: "invalid runtime context", stderr: "Error: invalid media context /tmp/private-feature.js", want: "runtime_context_invalid"},
		{name: "invalid runner output", stderr: "SyntaxError: invalid module at /tmp/runner.mjs", want: "runner_javascript_error"},
		{name: "unknown output", stderr: "sensitive arbitrary process output", want: "container_exit"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := sandboxFailureCode([]byte(test.stderr))
			if got != test.want {
				t.Fatalf("sandboxFailureCode(%q) = %q, want %q", test.stderr, got, test.want)
			}
			if strings.Contains(got, "/") || strings.Contains(got, "secret") || strings.Contains(got, "private") {
				t.Fatalf("failure code contains process output: %q", got)
			}
		})
	}
}

func TestSandboxFailurePreservesUnavailableClassification(t *testing.T) {
	if err := sandboxFailure("feature_render_failed"); !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("sandbox failure = %v, want ErrSandboxUnavailable", err)
	}
}
