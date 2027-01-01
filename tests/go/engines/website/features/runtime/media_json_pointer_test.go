package runtime_test

import (
	"testing"

	featureruntime "github.com/Zubrium/cdn/engines/website/features/runtime"
)

func TestWebsiteMediaJSONPointerScenario(t *testing.T) {
	t.Run("WEB-035", func(t *testing.T) {
		manifest := []byte(`{
			"formatVersion":3,"key":"hero","name":"Hero","version":"1.2.3",
			"engineApi":"website-runtime-api/v2","composition":{"ui":true,"document":false,"modes":["prerender","client"],"slots":[],"exports":[]},"arguments":{"type":"object","properties":{"hero/gallery~":{"type":"string","format":"media","x-media":{"accept":"image"}}}},
			"dataInputs":[{"key":"hero/gallery~","kind":"record","fields":[
				{"path":"/image~1source~0","type":"media","profile":{"x-media":{"accept":"image"}}}
			]}],
			"runtime":{"abi":"static-lifecycle","entry":"assets/app.js","styles":[]}
		}`)
		profile, err := featureruntime.ResolveMediaProfile(manifest, map[string]struct{}{"assets/app.js": {}},
			"dataInputs", "/hero~1gallery~0/image~1source~0")
		if err != nil {
			t.Fatalf("resolve escaped dataInput key and field: %v", err)
		}
		if profile.Accept != "image" {
			t.Fatalf("profile accept = %q, want image", profile.Accept)
		}
		argumentProfile, err := featureruntime.ResolveMediaProfile(manifest, map[string]struct{}{"assets/app.js": {}},
			"arguments", "/hero~1gallery~0")
		if err != nil {
			t.Fatalf("resolve escaped argument property: %v", err)
		}
		if argumentProfile.Accept != "image" {
			t.Fatalf("argument profile accept = %q, want image", argumentProfile.Accept)
		}
		for _, fieldPath := range []string{
			"/hero/gallery~0/image~1source~0",
			"/hero~1gallery~0/image/source~0",
		} {
			if _, err := featureruntime.ResolveMediaProfile(manifest, map[string]struct{}{"assets/app.js": {}}, "dataInputs", fieldPath); err == nil {
				t.Errorf("unexpectedly resolved non-canonical pointer %q", fieldPath)
			}
		}
	})
}
