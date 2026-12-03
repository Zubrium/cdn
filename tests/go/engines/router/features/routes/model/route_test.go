package model

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNormalizePathCanonicalizesSafeEscapesAndRejectsTraversal(t *testing.T) {
	for input, want := range map[string]string{
		"/assets/a%20b.pdf": "/assets/a%20b.pdf",
		"/café":             "/caf%C3%A9",
		"/a/%7euser":        "/a/~user",
	} {
		got, err := NormalizePath(input)
		if err != nil || got != want {
			t.Errorf("NormalizePath(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"", "relative", "/../secret", "/a/%2e%2e/secret", "/a%2fb", "/a%5Cb", "/a?download=1", "/a#fragment", "/a\\b", "/a%00b", "/%zz", "/a//b"} {
		if got, err := NormalizePath(input); err == nil {
			t.Errorf("NormalizePath(%q) = %q, want an error", input, got)
		}
	}
}

func TestPrefixCandidatesPreserveSlashBoundariesAndMatchWholeSegments(t *testing.T) {
	got, err := PathPrefixes("/assets/icons/logo.svg")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/", "/assets", "/assets/", "/assets/icons", "/assets/icons/", "/assets/icons/logo.svg"}
	if len(got) != len(want) {
		t.Fatalf("PathPrefixes() = %#v, want %#v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("PathPrefixes() = %#v, want %#v", got, want)
		}
	}
	if !PathMatches("/assets/", "/assets/icons/logo.svg", MatchPrefix) || PathMatches("/assets", "/assets-old/file", MatchPrefix) {
		t.Fatal("prefix matching must include slash suffixes and reject partial path segments")
	}
	if PathMatches("/assets", "/assets/", MatchExact) || !PathMatches("/assets/", "/assets/", MatchExact) {
		t.Fatal("exact matching must preserve trailing slash semantics")
	}
}

func TestPathSegmentLimitBoundsCoreSelectorValues(t *testing.T) {
	accepted := "/" + strings.TrimSuffix(strings.Repeat("x/", MaxPathSegments), "/")
	if _, err := NormalizePath(accepted); err != nil {
		t.Fatalf("path at %d segments rejected: %v", MaxPathSegments, err)
	}
	rejected := accepted + "/x"
	if _, err := NormalizePath(rejected); err == nil {
		t.Fatalf("path above %d segments was accepted", MaxPathSegments)
	}
	trailing := accepted + "/"
	prefixes, err := PathPrefixes(trailing)
	if err != nil || len(prefixes) > MaxRoutePathSelectorValues {
		t.Fatalf("trailing path candidates = %d, err=%v; limit=%d", len(prefixes), err, MaxRoutePathSelectorValues)
	}
}

func TestNewRouteRequiresExactCoreFilePathAndExplicitOperationConfig(t *testing.T) {
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	coreFile := Target{Kind: TargetCoreFile, FileID: "01938f7a-68af-7c10-a51d-78b6ca125301", Disposition: "inline"}
	if _, err := NewRoute("01938f7a-68af-7c10-a51d-78b6ca125302", "/download.pdf", MatchPrefix, coreFile, now); err == nil {
		t.Fatal("core-file route accepted prefix matching")
	}
	if _, err := NewRoute("01938f7a-68af-7c10-a51d-78b6ca125303", "/forms", MatchPrefix,
		Target{Kind: TargetRegisteredOperation, OperationID: "public.form-session", OperationConfig: json.RawMessage(`{"enabled":true}`)}, now); err == nil {
		t.Fatal("registered operation accepted prefix matching")
	}
	if err := (Target{Kind: TargetCoreFile, FileID: coreFile.FileID, Disposition: coreFile.Disposition, FallbackEnabled: true}).Validate(); err == nil {
		t.Fatal("core-file target accepted artifact fallback configuration")
	}
	if _, err := NewRoute("01938f7a-68af-7c10-a51d-78b6ca125302", "/download.pdf", MatchExact, Target{Kind: TargetRegisteredOperation, OperationID: "public.form-upload"}, now); err == nil {
		t.Fatal("registered operation accepted empty config")
	}
	route, err := NewRoute("01938f7a-68af-7c10-a51d-78b6ca125302", "/download.pdf", MatchExact, coreFile, now)
	if err != nil {
		t.Fatal(err)
	}
	if route.Path != "/download.pdf" || route.Revision != 1 || route.State != StateActive || !route.CreatedAt.Equal(now) {
		t.Fatalf("unexpected route: %+v", route)
	}
	operation, err := NewRoute("01938f7a-68af-7c10-a51d-78b6ca125303", "/upload", MatchExact,
		Target{Kind: TargetRegisteredOperation, OperationID: "public.form-upload", OperationConfig: json.RawMessage(`{"enabled":true}`)}, now)
	if err != nil || operation.Target.OperationID != "public.form-upload" {
		t.Fatalf("valid registered operation route rejected: route=%+v err=%v", operation, err)
	}
	artifactTarget, err := NewStaticArtifactTarget("en-US", []LocaleArtifactTarget{
		{Locale: "en-US", ArtifactManifestFileID: coreFile.FileID, Revision: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	artifactTarget.FallbackEnabled = true
	artifact, err := NewRoute("01938f7a-68af-7c10-a51d-78b6ca125304", "/site", MatchPrefix, artifactTarget, now)
	if err == nil || !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("static artifact route accepted explicit fallback: route=%+v err=%v", artifact, err)
	}
}

func TestNewRouteAssignsInitialRevisionToLocaleArtifactTargets(t *testing.T) {
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	target, err := NewStaticArtifactTarget("en-US", []LocaleArtifactTarget{
		{Locale: "en-US", ArtifactManifestFileID: "01938f7a-68af-7c10-a51d-78b6ca125302"},
	})
	if err != nil {
		t.Fatalf("NewStaticArtifactTarget(): %v", err)
	}
	route, err := NewRoute("01938f7a-68af-7c10-a51d-78b6ca125304", "/site", MatchPrefix, target, now)
	if err != nil {
		t.Fatalf("NewRoute(): %v", err)
	}
	if got := route.Target.LocaleTargets[0].Revision; got != 1 {
		t.Fatalf("initial locale target revision = %d, want 1", got)
	}
}
func TestCoreFileTargetDispositionIsRequiredAndStrictlyValidated(t *testing.T) {
	for _, disposition := range []string{"inline", "attachment"} {
		var target Target
		raw := `{"kind":"core-file","file_id":"01938f7a-68af-7c10-a51d-78b6ca125301","disposition":"` + disposition + `"}`
		if err := json.Unmarshal([]byte(raw), &target); err != nil {
			t.Fatalf("unmarshal %s target: %v", disposition, err)
		}
		if err := target.Validate(); err != nil {
			t.Errorf("core-file target rejected disposition %q: %v", disposition, err)
		}
	}

	var legacy Target
	if err := json.Unmarshal([]byte(`{"kind":"core-file","file_id":"01938f7a-68af-7c10-a51d-78b6ca125301"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Validate(); err == nil {
		t.Fatal("legacy core-file target without disposition accepted")
	}

	for name, raw := range map[string]string{
		"unknown value": `{"kind":"core-file","file_id":"01938f7a-68af-7c10-a51d-78b6ca125301","disposition":"download"}`,
		"artifact":      `{"kind":"static-site-artifact","default_locale":"en-US","locale_targets":[{"locale":"en-US","artifact_manifest_file_id":"01938f7a-68af-7c10-a51d-78b6ca125302"}],"disposition":"inline"}`,
	} {
		var target Target
		if err := json.Unmarshal([]byte(raw), &target); err != nil {
			t.Fatalf("%s: unmarshal: %v", name, err)
		}
		if err := target.Validate(); err == nil {
			t.Errorf("%s target accepted invalid disposition", name)
		}
	}
}
