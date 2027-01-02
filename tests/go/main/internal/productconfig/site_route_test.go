package productconfig

import (
	"errors"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

func TestSiteRouteRequiresExplicitMatchAndPreservesIt(t *testing.T) {
	const id = "5dc48f3e-df35-4f97-ae86-d73063fa2571"
	v := map[string]any{"path": "/home", "default_locale": "en-US",
		"artifacts": []any{map[string]any{"locale": "en-US", "file_id": id}}}
	if _, ok := siteRouteInput(v); ok {
		t.Fatal("missing match accepted")
	}
	for _, match := range []string{contracts.MatchExact, contracts.MatchPrefix} {
		v["match"] = match
		req, ok := siteRouteInput(v)
		if !ok || req.Match != match {
			t.Fatalf("invalid match %s", match)
		}
		actual, err := siteRouteActual(contracts.Route{Path: req.Path, Match: req.Match, Target: req.Target})
		if err != nil || actual.Value["match"] != match {
			t.Fatalf("match not preserved: %v", err)
		}
	}
	v["match"] = "wildcard"
	if _, ok := siteRouteInput(v); ok {
		t.Fatal("invalid match accepted")
	}
	if !errors.Is(routeMutationError(contracts.ErrPublicInvalid), core.ErrConfigurationRejected) {
		t.Fatal("native validation rejection treated as unknown")
	}
}
