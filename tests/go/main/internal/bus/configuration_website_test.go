package bus

import (
	"context"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/featuretree"
)

type configurationWebsiteBuildProbe struct{ keys []string }

func (p *configurationWebsiteBuildProbe) Authenticate(ctx context.Context, _ string) (context.Context, error) {
	return ctx, nil
}
func (p *configurationWebsiteBuildProbe) ValidatePageConfiguration(context.Context, featuretree.PageConfig) error {
	return nil
}
func (p *configurationWebsiteBuildProbe) BuildSnapshotAtPath(_ context.Context, req contracts.AdminWebsiteBuildPathRequest) (contracts.AdminWebsiteBuildJob, error) {
	p.keys = append(p.keys, req.IdempotencyKey)
	return contracts.AdminWebsiteBuildJob{ID: "build"}, nil
}
func (p *configurationWebsiteBuildProbe) GetBuild(context.Context, string) (contracts.AdminWebsiteBuildJob, error) {
	return contracts.AdminWebsiteBuildJob{}, nil
}

func TestConfigurationBuildPreservesOperationIdentityAcrossBus(t *testing.T) {
	probe := &configurationWebsiteBuildProbe{}
	dispatcher, err := NewConfigurationWebsiteBus(ConcurrencyLimits{MaxInFlight: 4}, probe, "test-credential")
	if err != nil {
		t.Fatal(err)
	}
	request := contracts.ConfigurationWebsiteBuildRequest{
		Request:     contracts.AdminWebsiteBuildPathRequest{SnapshotID: "snapshot", Path: "/home", Locale: "en-US", ExpectedSnapshotRevision: 1, ContentRevision: 2},
		OperationID: "operation-123456789",
	}
	for i := 0; i < 2; i++ {
		if _, err := contracts.Call(context.Background(), dispatcher, contracts.ConfigurationWebsiteBuildOperation(), request); err != nil {
			t.Fatal(err)
		}
	}
	if len(probe.keys) != 2 || probe.keys[0] != request.OperationID || probe.keys[1] != request.OperationID {
		t.Fatalf("operation identity lost: %v", probe.keys)
	}
	request.OperationID = ""
	if _, err := contracts.Call(context.Background(), dispatcher, contracts.ConfigurationWebsiteBuildOperation(), request); err == nil {
		t.Fatal("missing operation identity accepted")
	}
}
