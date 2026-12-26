package runtime_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Zubrium/cdn/engines/website/features/runtime"
)

func TestABIOnlyAcceptsTheUnversionedName(t *testing.T) {
	if manifest, err := runtime.ValidateManifest(mustValidManifest(t), featureFiles()); err != nil || manifest.Runtime.ABI != runtime.ABI {
		t.Fatalf("valid manifest rejected: manifest=%+v err=%v", manifest, err)
	}
	for _, rejected := range []string{"static-lifecycle-v2", "static-lifecycle-v1", "static-module-v1", "v2", ""} {
		manifest := strings.Replace(string(mustValidManifest(t)), `"abi": "static-lifecycle"`, `"abi": "`+rejected+`"`, 1)
		_, err := runtime.ValidateManifest([]byte(manifest), featureFiles())
		if !errors.Is(err, runtime.ErrABI) {
			t.Fatalf("ABI %q: err=%v, want ErrABI", rejected, err)
		}
	}
}

func TestManifestAcceptsRouteFormatStringArgument(t *testing.T) {
	manifest := strings.Replace(string(mustValidManifest(t)), `"arguments": {"title": "text"}`,
		`"arguments": {"target": {"type": "string", "format": "route"}}`, 1)
	validated, err := runtime.ValidateManifest([]byte(manifest), featureFiles())
	if err != nil {
		t.Fatalf("format route argument was rejected: %v", err)
	}
	if _, ok := validated.Arguments["target"]; !ok {
		t.Fatalf("route argument missing from validated manifest: %#v", validated.Arguments)
	}
}

func TestManifestRejectsDuplicateUnknownAndSecretFields(t *testing.T) {
	cases := map[string]string{
		"duplicate key":      `{"formatVersion":2,"formatVersion":2}`,
		"unknown field":      strings.Replace(string(mustValidManifest(t)), `"engineApi": "website-runtime-api/v1",`, `"engineApi": "website-runtime-api/v1", "unexpected": true,`, 1),
		"secret argument":    strings.Replace(string(mustValidManifest(t)), `"title": "text"`, `"api_key": "text"`, 1),
		"invalid version":    strings.Replace(string(mustValidManifest(t)), `"version": "1.2.3"`, `"version": "v2"`, 1),
		"invalid data kind":  strings.Replace(string(mustValidManifest(t)), `"kind": "collection"`, `"kind": "relation"`, 1),
		"invalid field type": strings.Replace(string(mustValidManifest(t)), `"path": "/title", "type": "text"`, `"path": "/title", "type": "script"`, 1),
	}
	for name, manifest := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := runtime.ValidateManifest([]byte(manifest), featureFiles()); err == nil {
				t.Fatal("invalid manifest was accepted")
			}
		})
	}
}

func TestManifestValidatesAssetsOriginsAndSecretFreePublicContract(t *testing.T) {
	files := featureFiles()
	if _, err := runtime.ValidateManifest(mustValidManifest(t), files); err != nil {
		t.Fatal(err)
	}
	missing := strings.Replace(string(mustValidManifest(t)), `"assets/app.css"`, `"assets/missing.css"`, 1)
	if _, err := runtime.ValidateManifest([]byte(missing), files); !errors.Is(err, runtime.ErrAsset) {
		t.Fatalf("missing asset: err=%v", err)
	}
	traversal := strings.Replace(string(mustValidManifest(t)), `"entry": "assets/app.js"`, `"entry": "../outside.js"`, 1)
	if _, err := runtime.ValidateManifest([]byte(traversal), files); !errors.Is(err, runtime.ErrAsset) {
		t.Fatalf("traversal entry: err=%v", err)
	}
	for _, origin := range []string{"http://api.example.com", "https://*", "https://127.0.0.1", "https://localhost", "https://user@api.example.com", "https://api.example.com:443", "https://API.example.com", "https://api.example.com:65536"} {
		manifest := strings.Replace(`{"formatVersion":1,"kind":"provider","key":"ui-kit","name":"UI Kit","version":"1.0.0","engineApi":"website-runtime-api/v1","apiVersion":"1.0.0","exports":["render"],"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"origins":[],"sdk":[]}}`, `"origins":[]`, `"origins":["`+origin+`"]`, 1)
		if _, err := runtime.ValidateManifest([]byte(manifest), files); !errors.Is(err, runtime.ErrOrigin) {
			t.Fatalf("origin %q: err=%v, want ErrOrigin", origin, err)
		}
	}
}

func TestManifestRejectsPreviousFormats(t *testing.T) {
	for _, version := range []string{"2", "3"} {
		manifest := strings.Replace(string(mustValidManifest(t)), `"formatVersion": 1`, `"formatVersion": `+version, 1)
		if _, err := runtime.ValidateManifest([]byte(manifest), featureFiles()); err == nil {
			t.Fatalf("format %s was accepted", version)
		}
	}
}

func TestManifestProviderAndConsumerContracts(t *testing.T) {
	provider := `{"formatVersion":1,"kind":"provider","key":"ui-kit","name":"UI Kit","version":"1.2.0","engineApi":"website-runtime-api/v1","apiVersion":"1.0.0","exports":["mountButton","hydrateButton"],"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`
	parsed, err := runtime.ValidateManifest([]byte(provider), featureFiles())
	if err != nil {
		t.Fatalf("valid provider rejected: %v", err)
	}
	if parsed.Kind != runtime.ManifestKindProvider || parsed.APIVersion != "1.0.0" || len(parsed.Exports) != 2 {
		t.Fatalf("provider contract lost: %+v", parsed)
	}
	consumer := `{"formatVersion":1,"kind":"placement","key":"primary-button","name":"Primary Button","version":"1.0.0","engineApi":"website-runtime-api/v1","dependencies":[{"featureKey":"ui-kit","range":"^1.0.0","apiVersion":"1.0.0","exports":["mountButton"]}],"slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`
	parsed, err = runtime.ValidateManifest([]byte(consumer), featureFiles())
	if err != nil {
		t.Fatalf("valid consumer rejected: %v", err)
	}
	if len(parsed.Dependencies) != 1 || parsed.Dependencies[0].FeatureID != "ui-kit" || parsed.Dependencies[0].Exports[0] != "mountButton" {
		t.Fatalf("consumer dependency contract lost: %+v", parsed.Dependencies)
	}
}

func TestManifestRejectsInvalidProviderAndDependencyContracts(t *testing.T) {
	validProvider := `{"formatVersion":1,"kind":"provider","key":"ui-kit","name":"UI Kit","version":"1.2.0","engineApi":"website-runtime-api/v1","apiVersion":"1.0.0","exports":["mountButton"],"dependencies":[],"slots":[],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`
	for name, mutate := range map[string]func(string) string{
		"provider cannot be placed": func(value string) string { return strings.Replace(value, `"slots":[]`, `"slots":["main"]`, 1) },
		"provider requires exports": func(value string) string {
			return strings.Replace(value, `"exports":["mountButton"]`, `"exports":[]`, 1)
		},
		"provider api version": func(value string) string {
			return strings.Replace(value, `"apiVersion":"1.0.0"`, `"apiVersion":"v1"`, 1)
		},
		"duplicate export": func(value string) string {
			return strings.Replace(value, `"exports":["mountButton"]`, `"exports":["mountButton","mountButton"]`, 1)
		},
		"invalid export identifier": func(value string) string { return strings.Replace(value, `"mountButton"`, `"mount-button"`, 1) },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := runtime.ValidateManifest([]byte(mutate(validProvider)), featureFiles()); err == nil {
				t.Fatal("invalid provider manifest was accepted")
			}
		})
	}
	consumer := `{"formatVersion":1,"kind":"placement","key":"primary-button","name":"Primary Button","version":"1.0.0","engineApi":"website-runtime-api/v1","dependencies":[{"featureKey":"ui-kit","range":"^1.0.0","apiVersion":"1.0.0","exports":["mountButton"]}],"slots":["main"],"arguments":{},"dataInputs":[],"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[],"sharedStyles":[],"origins":[],"sdk":[]}}`
	for name, mutate := range map[string]func(string) string{
		"duplicate provider dependency": func(value string) string {
			return strings.Replace(value, `"dependencies":[`, `"dependencies":[{"featureKey":"ui-kit","range":"^1.0.0","apiVersion":"1.0.0","exports":["mountButton"]},`, 1)
		},
		"wildcard version range": func(value string) string { return strings.Replace(value, `"range":"^1.0.0"`, `"range":"*"`, 1) },
		"missing imports": func(value string) string {
			return strings.Replace(value, `,"exports":["mountButton"]`, `,"exports":[]`, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := runtime.ValidateManifest([]byte(mutate(consumer)), featureFiles()); err == nil {
				t.Fatal("invalid dependency manifest was accepted")
			}
		})
	}
}

func web023ABIAndManifestValidationAreStrict(t *testing.T) {
	TestABIOnlyAcceptsTheUnversionedName(t)
	TestManifestAcceptsRouteFormatStringArgument(t)
	TestManifestRejectsDuplicateUnknownAndSecretFields(t)
	TestManifestValidatesAssetsOriginsAndSecretFreePublicContract(t)
	TestManifestDigestBindsImmutableBytes(t)
}

func TestManifestDigestBindsImmutableBytes(t *testing.T) {
	first := runtime.ManifestDigest(mustValidManifest(t))
	second := runtime.ManifestDigest(mustValidManifest(t))
	changed := runtime.ManifestDigest([]byte(strings.Replace(string(mustValidManifest(t)), `"name": "Hero"`, `"name": "Other"`, 1)))
	if first != second || first == changed || !strings.HasPrefix(first, "sha256:") {
		t.Fatalf("digest is not deterministic and content-bound: %q %q %q", first, second, changed)
	}
}

func TestManifestAcceptsOnlyStructuredDesignTokenDefaults(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		ok   bool
	}{
		{"color", `[{"key":"accent","label":"Accent","group":"Appearance","kind":"color","default":{"color":{"hex":"#ffffff","opacity":90}}}]`, true},
		{"unknown token field", `[{"key":"size","label":"Size","group":"Layout","kind":"number","default":{"number":2,"css":"2px"}}]`, false},
		{"base alias", `[{"key":"size","label":"Size","group":"Layout","kind":"number","default":{"baseTokenId":"not-available-in-manifest"}}]`, false},
		{"arbitrary CSS", `[{"key":"font","label":"Font","group":"Text","kind":"font","default":{"font":"url(example)"}}]`, false},
		{"duplicate token", `[{"key":"size","label":"One","group":"Layout","kind":"number","default":{"number":2}},{"key":"size","label":"Two","group":"Layout","kind":"number","default":{"number":3}}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := strings.Replace(string(mustValidManifest(t)), `"engineApi": "website-runtime-api/v1",`, `"engineApi": "website-runtime-api/v1", "designTokens": `+tc.body+`,`, 1)
			_, err := runtime.ValidateManifest([]byte(manifest), featureFiles())
			if (err == nil) != tc.ok {
				t.Fatalf("manifest validation error = %v, want accepted = %t", err, tc.ok)
			}
		})
	}
}
