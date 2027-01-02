package productconfig

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	loader "github.com/Zubrium/cdn/engines/loader/features/files/application"
	"github.com/Zubrium/cdn/pkg/contracts"
	core "github.com/Zubrium/core/v3/presentation/lib"
)

type Loader struct {
	Store             contracts.RecordDataStore
	Bootstrap, Active loader.Config
}

type loaderSettings struct {
	PartSize                    int64  `json:"part_size"`
	MaxFileBytes                int64  `json:"max_file_bytes"`
	MaxPartBytes                int64  `json:"max_part_bytes"`
	MaxParts                    int    `json:"max_parts"`
	MaxConcurrentCommits        int    `json:"max_concurrent_commits"`
	MaxConcurrentSessionLookups int    `json:"max_concurrent_session_lookups"`
	SessionTTL                  string `json:"session_ttl"`
	CommitTimeout               string `json:"commit_timeout"`
	Mode                        string `json:"mode"`
	BufferThreshold             int64  `json:"buffer_threshold"`
	MaxBufferedBytes            int64  `json:"max_buffered_bytes"`
	SessionCacheEntries         int    `json:"session_cache_entries"`
	SessionCacheMaxBytes        int64  `json:"session_cache_max_bytes"`
	SessionCacheTTL             string `json:"session_cache_ttl"`
	CleanupInterval             string `json:"cleanup_interval"`
	CleanupBatchSize            int    `json:"cleanup_batch_size"`
}

func loaderValues(c loader.Config) loaderSettings {
	return loaderSettings{c.PartSize, c.MaxFileBytes, c.MaxPartBytes, c.MaxParts, c.MaxConcurrentCommits, c.MaxConcurrentSessionLookups, c.SessionTTL.String(), c.CommitTimeout.String(), c.Mode, c.BufferThreshold, c.MaxBufferedBytes, c.SessionCacheEntries, c.SessionCacheMaxBytes, c.SessionCacheTTL.String(), c.CleanupInterval.String(), c.CleanupBatchSize}
}
func (s loaderSettings) config() (loader.Config, bool) {
	ttl, a := time.ParseDuration(s.SessionTTL)
	timeout, b := time.ParseDuration(s.CommitTimeout)
	cache, c := time.ParseDuration(s.SessionCacheTTL)
	cleanup, d := time.ParseDuration(s.CleanupInterval)
	return loader.Config{PartSize: s.PartSize, MaxFileBytes: s.MaxFileBytes, MaxPartBytes: s.MaxPartBytes, MaxParts: s.MaxParts, MaxConcurrentCommits: s.MaxConcurrentCommits, MaxConcurrentSessionLookups: s.MaxConcurrentSessionLookups, SessionTTL: ttl, CommitTimeout: timeout, Mode: s.Mode, BufferThreshold: s.BufferThreshold, MaxBufferedBytes: s.MaxBufferedBytes, SessionCacheEntries: s.SessionCacheEntries, SessionCacheMaxBytes: s.SessionCacheMaxBytes, SessionCacheTTL: cache, CleanupInterval: cleanup, CleanupBatchSize: s.CleanupBatchSize}, a == nil && b == nil && c == nil && d == nil
}
func loaderInput(v map[string]any) (loader.Config, bool) {
	raw, e := json.Marshal(v)
	if e != nil {
		return loader.Config{}, false
	}
	var settings loaderSettings
	if !strictJSON(string(raw), &settings, 1<<16) {
		return loader.Config{}, false
	}
	return settings.config()
}
func (h *Loader) Descriptor() (core.ConfigurationDescriptor, error) {
	fields := map[string]core.ConfigurationField{}
	for _, k := range []string{"part_size", "max_file_bytes", "max_part_bytes", "max_parts", "max_concurrent_commits", "max_concurrent_session_lookups", "buffer_threshold", "max_buffered_bytes", "session_cache_entries", "session_cache_max_bytes", "cleanup_batch_size"} {
		fields[k] = scalar("number", true)
	}
	for _, k := range []string{"session_ttl", "commit_timeout", "mode", "session_cache_ttl", "cleanup_interval"} {
		fields[k] = scalar("string", true)
	}
	return descriptor("loader_settings", "loader_settings", fields, map[string]core.ConfigurationField{"revision": scalar("number", true), "restart_required": scalar("boolean", true)})
}
func (h *Loader) Read(ctx context.Context, _ string, address string) (core.ConfigurationActual, error) {
	name, ok := addressName(address, "loader_settings")
	if !ok || name != "global" {
		return core.ConfigurationActual{}, core.ErrConfigurationRejected
	}
	c, rev, e := loader.LoadManagedConfig(ctx, h.Store, h.Bootstrap)
	if e != nil {
		return core.ConfigurationActual{}, e
	}
	if rev == 0 {
		return core.ConfigurationActual{}, nil
	}
	return core.ConfigurationActual{Exists: true, Value: jsonValue(loaderValues(c)).(map[string]any), Outputs: map[string]any{"revision": float64(rev), "restart_required": !reflect.DeepEqual(c, h.Active)}}, nil
}
func (h *Loader) Validate(_ context.Context, _ string, address string, v map[string]any) []core.ConfigurationDiagnostic {
	name, ok := addressName(address, "loader_settings")
	c, valid := loaderInput(v)
	if !ok || name != "global" || !valid || loader.ValidateConfig(c, h.Store) != nil {
		return diagnostic("INVALID_LOADER_SETTINGS", "")
	}
	return nil
}
func (h *Loader) Apply(ctx context.Context, c core.ConfigurationChange) (map[string]any, error) {
	if len(h.Validate(ctx, "", c.Address, c.Desired)) != 0 || (c.Action != "create" && c.Action != "update") {
		return nil, core.ErrConfigurationRejected
	}
	cfg, _ := loaderInput(c.Desired)
	_, rev, e := loader.LoadManagedConfig(ctx, h.Store, h.Bootstrap)
	if e != nil {
		return nil, e
	}
	if c.Action == "create" && (rev != 0 || c.Actual.Exists) {
		return nil, core.ErrConfigurationRejected
	}
	if c.Action == "update" {
		r, ok := verifiedRevision(c.Actual)
		if !ok || r != rev {
			return nil, core.ErrConfigurationRejected
		}
	}
	r, e := loader.SaveManagedConfig(ctx, h.Store, cfg, rev)
	if errors.Is(e, contracts.ErrRecordConflict) {
		return nil, core.ErrConfigurationRejected
	}
	return map[string]any{"revision": float64(r), "restart_required": !reflect.DeepEqual(cfg, h.Active)}, e
}
