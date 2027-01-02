package application

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Zubrium/cdn/pkg/contracts"
)

// LoadManagedConfig reads the explicitly saved next-start configuration.
// The bootstrap configuration is used only when no managed value exists.
func LoadManagedConfig(ctx context.Context, data ModuleData, bootstrap Config) (Config, int64, error) {
	if data == nil {
		return Config{}, 0, contracts.ErrRecordUnavailable
	}
	row, err := data.Get(ctx, managedConfigKey())
	if errors.Is(err, contracts.ErrRecordNotFound) {
		return bootstrap, 0, ValidateConfig(bootstrap, data)
	}
	if err != nil {
		return Config{}, 0, err
	}
	var cfg Config
	if row.PayloadVersion != 1 || json.Unmarshal(row.Payload, &cfg) != nil {
		return Config{}, 0, contracts.ErrRecordUnavailable
	}
	return cfg, row.Revision, ValidateConfig(cfg, data)
}

func managedConfigKey() contracts.RecordKey {
	return contracts.RecordKey{Namespace: "loader", ScopeType: "global", ScopeID: "global", RecordKey: "managed-config"}
}

func SaveManagedConfig(ctx context.Context, data ModuleData, cfg Config, expected int64) (int64, error) {
	if err := ValidateConfig(cfg, data); err != nil {
		return 0, err
	}
	if expected < 0 {
		return 0, contracts.ErrRecordConflict
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return 0, err
	}
	row, err := data.Put(ctx, managedConfigKey(), contracts.RecordValue{Payload: raw, PayloadVersion: 1, IndexData: json.RawMessage(`{"kind":"managed-config"}`)}, expected)
	return row.Revision, err
}
