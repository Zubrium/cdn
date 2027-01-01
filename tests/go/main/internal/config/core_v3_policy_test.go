package appconfig

import (
	"maps"
	"os"
	"testing"
)

func TestCoreV3PoliciesRequireExplicitValues(t *testing.T) {
	file, err := os.Open("../../config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	cfg, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Core.resolvePolicies(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []struct {
		name  string
		apply func(*Core)
	}{
		{"execution", func(c *Core) { c.ExecutionProfile = "" }},
		{"resilience", func(c *Core) { c.ResilienceProfile = "" }},
		{"placement", func(c *Core) { c.NamespacePlacement = "" }},
		{"primary", func(c *Core) { c.PrimaryMode = "" }},
		{"missing class", func(c *Core) { delete(c.FileRead, "ephemeral") }},
		{"read mode", func(c *Core) { p := c.FileRead["critical"]; p.Mode = ""; c.FileRead["critical"] = p }},
		{"read lifetime", func(c *Core) { p := c.FileRead["critical"]; p.MaxLifetime = "0s"; c.FileRead["critical"] = p }},
	} {
		t.Run(change.name, func(t *testing.T) {
			core := cfg.Core
			core.FileRead = maps.Clone(cfg.Core.FileRead)
			change.apply(&core)
			if _, err := core.resolvePolicies(); err == nil {
				t.Fatal("missing or invalid policy accepted")
			}
		})
	}
	if _, err := cfg.Coordinator.Admission.resolve(); err != nil {
		t.Fatal(err)
	}
	for _, admission := range []AdmissionConfig{
		{}, {Mode: "unknown", Freshness: cfg.Coordinator.Admission.Freshness, MaxPending: 10},
		{Mode: cfg.Coordinator.Admission.Mode, Freshness: "unknown", MaxPending: 10},
		{Mode: cfg.Coordinator.Admission.Mode, Freshness: cfg.Coordinator.Admission.Freshness},
	} {
		if _, err := admission.resolve(); err == nil {
			t.Fatalf("invalid admission accepted: %+v", admission)
		}
	}
}

func TestCoreMaintenanceAdmissionIsExplicit(t *testing.T) {
	cfg := CoordinatorConfig{}
	if _, err := cfg.resolveCoreAdmission(true); err == nil {
		t.Fatal("missing maintenance policy accepted")
	}
	if _, err := cfg.resolveCoreAdmission(false); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []AdmissionConfig{
		{}, {Mode: "scheduled", Freshness: "keep_until_complete", MaxPending: 10},
		{Mode: "allow_queued", Freshness: "latest", MaxPending: 10},
		{Mode: "allow_queued", Freshness: "keep_until_complete"},
	} {
		cfg.CoreAdmission = &policy
		if _, err := cfg.resolveCoreAdmission(true); err == nil {
			t.Fatalf("invalid maintenance policy accepted: %+v", policy)
		}
	}
	policy := AdmissionConfig{Mode: "allow_queued", Freshness: "keep_until_complete", MaxPending: 10}
	cfg.CoreAdmission = &policy
	if got, err := cfg.resolveCoreAdmission(true); err != nil || got.MaxPending != 10 {
		t.Fatalf("explicit maintenance policy: %+v, %v", got, err)
	}
}
