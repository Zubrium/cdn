package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
)

type navigationGroupAccess map[string]contracts.AccessLevel

func (a navigationGroupAccess) ResolveGroupAccess(context.Context, string) (map[string]contracts.AccessLevel, error) {
	return a, nil
}

func TestShardingNavigationUsesResolvedConfiguredGroups(t *testing.T) {
	for _, tc := range []struct {
		name    string
		groups  []string
		access  navigationGroupAccess
		visible bool
	}{
		{"not configured", nil, navigationGroupAccess{"infra": 2}, false},
		{"unrelated access", []string{"infra"}, navigationGroupAccess{"other": 2}, false},
		{"read", []string{"infra"}, navigationGroupAccess{"infra": 1}, true},
		{"write", []string{"infra"}, navigationGroupAccess{"infra": 2}, true},
		{"revoked", []string{"infra"}, navigationGroupAccess{"infra": 0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := Handler{cfg: Config{ShardingGroups: tc.groups}, groupAccess: tc.access}
			response, err := h.resolvePrincipal(context.Background(), "test-token", contracts.Principal{ID: "test"})
			if err != nil || response.CanViewSharding != tc.visible {
				t.Fatalf("visibility %v, error %v", response.CanViewSharding, err)
			}
			body, err := json.Marshal(response)
			if err != nil || !json.Valid(body) {
				t.Fatalf("invalid response: %v", err)
			}
			var fields map[string]any
			if json.Unmarshal(body, &fields) != nil || fields["can_view_sharding"] != tc.visible || fields["id"] != "test" {
				t.Fatalf("unexpected session response: %s", body)
			}
			public, err := json.Marshal(publicPrincipal(contracts.Principal{ID: "test"}))
			if err != nil || bytes.Contains(public, []byte("can_view_sharding")) {
				t.Fatalf("unexpected public principal response: %s", public)
			}
		})
	}
}
