package prerender

import (
	"errors"
	"strings"
	"testing"

	prerendercontract "github.com/Zubrium/cdn/pkg/contracts/prerender"
)

func TestInvalidResultAtPreservesClassificationAndNamesFixedStage(t *testing.T) {
	err := invalidResultAt("manifest_verification")
	if !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("invalidResultAt error = %v, want ErrInvalidResult", err)
	}
	if got, want := err.Error(), "prerender_invalid_result: manifest_verification"; got != want {
		t.Fatalf("invalidResultAt error = %q, want %q", got, want)
	}
	if strings.Contains(err.Error(), "/") {
		t.Fatalf("diagnostic must not contain paths or untrusted detail: %q", err)
	}
}

func TestValidateResultReportsFixedArtifactMetadataReason(t *testing.T) {
	checksum := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	result := Result{
		Manifest:    Artifact{FileID: "manifest-file", Checksum: checksum, ContentType: prerendercontract.ArtifactMediaType, Size: 128},
		InputDigest: web020InputDigest,
		Artifacts: []Artifact{
			{FileID: "index-html", Checksum: checksum, ContentType: "text/html", Size: 256},
			{FileID: "unsafe-svg", Checksum: checksum, ContentType: "image/svg+xml", Size: 256},
		},
	}
	err := ValidateResult(testLimits(), web020InputDigest, result)
	if !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("ValidateResult error = %v, want ErrInvalidResult", err)
	}
	if !strings.HasSuffix(err.Error(), ": artifact_content_type") {
		t.Fatalf("ValidateResult error = %q, want fixed content type reason", err)
	}
}

func TestValidateResultAllowsOpaqueFileMediaArtifact(t *testing.T) {
	checksum := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	result := Result{
		Manifest:    Artifact{FileID: "manifest-file", Checksum: checksum, ContentType: prerendercontract.ArtifactMediaType, Size: 128},
		InputDigest: web020InputDigest,
		Artifacts: []Artifact{
			{FileID: "index-html", Checksum: checksum, ContentType: "text/html; charset=utf-8", Size: 256},
			{FileID: "opaque-media", Checksum: checksum, ContentType: "application/octet-stream", Size: 256},
		},
	}
	if err := ValidateResult(testLimits(), web020InputDigest, result); err != nil {
		t.Fatalf("ValidateResult rejected the pinned opaque media artifact: %v", err)
	}
}
