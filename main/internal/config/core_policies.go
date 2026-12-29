package appconfig

import (
	"errors"
	"time"

	platform "github.com/Zubrium/core/v3/presentation"
)

type FileReadPolicy struct {
	Mode            string `yaml:"mode"`
	MaxLifetime     string `yaml:"max_lifetime"`
	RecheckInterval string `yaml:"recheck_interval"`
	CheckTimeout    string `yaml:"check_timeout"`
}

type AdmissionConfig struct {
	Mode       string `yaml:"mode"`
	Freshness  string `yaml:"freshness"`
	MaxPending int    `yaml:"max_pending"`
}

// Only the fully composed, single-store profile is supported here.
// Clustered profiles require additional topology and verifier configuration.
func (c Core) resolvePolicies() (platform.FileReadPolicy, error) {
	var read platform.FileReadPolicy
	if c.ExecutionProfile != platform.Full || c.ResilienceProfile != platform.Standalone || (c.NamespacePlacement != "single" && c.NamespacePlacement != "configured") {
		return read, errors.New("invalid or missing Core execution, resilience or namespace placement profile")
	}
	if (c.DatabaseType == platform.DatabaseTypeSQLite && c.PrimaryMode != platform.LocalPrimary) ||
		(c.DatabaseType != platform.DatabaseTypeSQLite && c.PrimaryMode != platform.StablePrimary) {
		return read, errors.New("invalid or missing Core database primary mode")
	}
	invalid := errors.New("invalid Core file read policy")
	var err error
	if read.MaxLifetime, err = time.ParseDuration(c.FileRead.MaxLifetime); err != nil {
		return read, invalid
	}
	switch c.FileRead.Mode {
	case string(platform.RevokeActive):
		read.Mode = platform.RevokeActive
		if read.RecheckInterval, err = time.ParseDuration(c.FileRead.RecheckInterval); err != nil {
			return read, invalid
		}
		if read.CheckTimeout, err = time.ParseDuration(c.FileRead.CheckTimeout); err != nil {
			return read, invalid
		}
	case string(platform.DrainActive):
		read.Mode = platform.DrainActive
		if c.FileRead.RecheckInterval != "" || c.FileRead.CheckTimeout != "" {
			return read, invalid
		}
	default:
		return read, invalid
	}
	if !read.Valid() {
		return read, invalid
	}
	return read, nil
}

func (c AdmissionConfig) resolve() (platform.AdmissionPolicy, error) {
	policy := platform.AdmissionPolicy{Mode: platform.AdmissionMode(c.Mode), Freshness: platform.FreshnessPolicy{Mode: platform.FreshnessMode(c.Freshness)}, MaxPending: c.MaxPending}
	// CDN workflow starts do not supply scheduling or freshness tokens.
	if !policy.ConfigValid() || policy.Mode == platform.Scheduled || policy.Freshness.Mode != platform.KeepUntilComplete {
		return platform.AdmissionPolicy{}, errors.New("invalid or missing Coordinator admission policy")
	}
	return policy, nil
}
