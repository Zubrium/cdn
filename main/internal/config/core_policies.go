package appconfig

import (
	"errors"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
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

// Resilient profiles require an independently trusted placement authority.
func (c Core) resolvePolicies() (map[platform.FileClass]platform.FileReadPolicy, error) {
	var read map[platform.FileClass]platform.FileReadPolicy
	validProfile := false
	switch c.ResilienceProfile {
	case platform.Standalone:
		validProfile = c.PlacementAuthority == nil
	case platform.MultiDisk, platform.MultiNode, platform.MultiZone:
		validProfile = c.PlacementAuthority != nil
	}
	if c.ExecutionProfile != platform.Full || !validProfile || (c.NamespacePlacement != "single" && c.NamespacePlacement != "configured") {
		return read, errors.New("invalid or missing Core execution, resilience or namespace placement profile")
	}
	if c.DatabaseType == platform.DatabaseTypeSQLite {
		if c.PrimaryMode != platform.LocalPrimary || c.PrimaryAuthority != nil {
			return read, errors.New("invalid or missing Core database primary mode")
		}
	} else if (c.PrimaryMode != platform.StablePrimary || c.PrimaryAuthority != nil) &&
		(c.PrimaryMode != platform.DynamicPrimary || c.PrimaryAuthority == nil) {
		return read, errors.New("invalid or missing Core database primary mode")
	}
	invalid := errors.New("invalid or missing Core file class read policy")
	classes := map[string]platform.FileClass{"critical": platform.FileCritical, "rebuildable": platform.FileRebuildable, "ephemeral": platform.FileEphemeral}
	if len(c.FileRead) != len(classes) {
		return nil, invalid
	}
	read = make(map[platform.FileClass]platform.FileReadPolicy, len(classes))
	for name, class := range classes {
		cfg, ok := c.FileRead[name]
		if !ok {
			return nil, invalid
		}
		var p platform.FileReadPolicy
		var err error
		if p.MaxLifetime, err = time.ParseDuration(cfg.MaxLifetime); err != nil {
			return nil, invalid
		}
		switch cfg.Mode {
		case string(platform.RevokeActive):
			p.Mode = platform.RevokeActive
			if p.RecheckInterval, err = time.ParseDuration(cfg.RecheckInterval); err != nil {
				return nil, invalid
			}
			if p.CheckTimeout, err = time.ParseDuration(cfg.CheckTimeout); err != nil {
				return nil, invalid
			}
		case string(platform.DrainActive):
			p.Mode = platform.DrainActive
			if cfg.RecheckInterval != "" || cfg.CheckTimeout != "" {
				return nil, invalid
			}
		default:
			return nil, invalid
		}
		if !p.Valid() {
			return nil, invalid
		}
		read[class] = p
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

// resolveCoreAdmission requires an explicit policy when Core owns durable
// maintenance tasks, including partition migrations and file repairs.
func (c CoordinatorConfig) resolveCoreAdmission(required bool) (platform.AdmissionPolicy, error) {
	if c.CoreAdmission == nil {
		if required {
			return platform.AdmissionPolicy{}, errors.New("Core maintenance admission policy is required")
		}
		return platform.AdmissionPolicy{}, nil
	}
	return c.CoreAdmission.resolve()
}
