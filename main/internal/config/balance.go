package appconfig

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

type AutoSQLiteConfig struct {
	Directory    string `yaml:"directory"`
	MaxShards    int    `yaml:"max_shards"`
	MinFreeBytes uint64 `yaml:"min_free_bytes"`
}

type BalanceConfig struct {
	Interval     string                   `yaml:"interval"`
	Scopes       []BalanceScope           `yaml:"scopes"`
	Measurements BalanceMeasurementConfig `yaml:"measurements"`
}

type BalanceScope struct {
	Module            string  `yaml:"module"`
	Namespace         string  `yaml:"namespace"`
	Window            int     `yaml:"window"`
	MinWindowDuration string  `yaml:"min_window_duration"`
	MaxSampleGap      string  `yaml:"max_sample_gap"`
	MaxSampleAge      string  `yaml:"max_sample_age"`
	Cooldown          string  `yaml:"cooldown"`
	HighWatermark     float64 `yaml:"high_watermark"`
	MinImprovement    float64 `yaml:"min_improvement"`
}

type BalanceMeasurementConfig struct {
	Endpoint        string                       `yaml:"endpoint"`
	ServerName      string                       `yaml:"server_name"`
	CAFile          string                       `yaml:"ca_file"`
	CertificateFile string                       `yaml:"certificate_file"`
	PrivateKeyFile  string                       `yaml:"private_key_file"`
	Timeout         string                       `yaml:"timeout"`
	MaxBytes        int64                        `yaml:"max_bytes"`
	MaxConnections  int                          `yaml:"max_connections"`
	MaxShards       int                          `yaml:"max_shards"`
	MaxSamples      int                          `yaml:"max_samples"`
	MaxPartitions   int                          `yaml:"max_partitions"`
	SourceID        string                       `yaml:"source_id"`
	Window          string                       `yaml:"window"`
	MaxEvidence     int                          `yaml:"max_evidence"`
	Resources       []BalanceResource            `yaml:"resources"`
	Shards          map[string]map[string]string `yaml:"shards"`
}

type BalanceResource struct {
	Metric         string  `yaml:"metric"`
	ID             string  `yaml:"id"`
	SampleMethod   string  `yaml:"sample_method"`
	DemandMethod   string  `yaml:"demand_method"`
	MaxSampleError float64 `yaml:"max_sample_error"`
	MaxDemandError float64 `yaml:"max_demand_error"`
	Capacity       float64 `yaml:"capacity"`
}

var balanceMetrics = map[string]platform.BalanceMetric{
	"requests": platform.BalanceRequests, "cpu": platform.BalanceCPU, "memory": platform.BalanceMemory,
	"data_bytes": platform.BalanceDataBytes, "disk_io": platform.BalanceDiskIO, "latency": platform.BalanceLatency,
	"lock_wait": platform.BalanceLockWait, "queue": platform.BalanceQueue,
}

func (c Core) resolveBalance(shards *platform.ShardingConfig) (*platform.BalanceMeasurements, error) {
	if c.Sharding == nil || c.Sharding.Balancing == nil {
		return nil, nil
	}
	invalid := errors.New("invalid Core balancing configuration")
	if shards == nil {
		return nil, invalid
	}
	b := c.Sharding.Balancing
	interval, err := time.ParseDuration(b.Interval)
	if err != nil || interval <= 0 || len(b.Scopes) == 0 {
		return nil, invalid
	}
	scopes := make([]platform.BalanceScope, 0, len(b.Scopes))
	for _, s := range b.Scopes {
		minWindow, e1 := time.ParseDuration(s.MinWindowDuration)
		gap, e2 := time.ParseDuration(s.MaxSampleGap)
		age, e3 := time.ParseDuration(s.MaxSampleAge)
		cooldown, e4 := time.ParseDuration(s.Cooldown)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || s.Module == "" || s.Namespace == "" {
			return nil, invalid
		}
		scopes = append(scopes, platform.BalanceScope{Module: s.Module, Namespace: s.Namespace, Policy: platform.BalancePolicy{
			Window: s.Window, MinWindowDuration: minWindow, MaxSampleGap: gap, MaxSampleAge: age, Cooldown: cooldown,
			HighWatermark: s.HighWatermark, MinImprovement: s.MinImprovement,
		}})
	}
	m := b.Measurements
	if m.MaxConnections < 1 || m.MaxConnections > 4096 {
		return nil, invalid
	}
	expected := map[string]bool{c.Sharding.SystemID: true}
	for _, shard := range append(append([]ConfiguredShard(nil), c.Sharding.Shards...), c.Sharding.AvailableShards...) {
		expected[shard.ID] = true
	}
	if auto := c.Sharding.AutoSQLite; auto != nil {
		if auto.MaxShards < 1 || auto.MaxShards > 1024 {
			return nil, invalid
		}
		for i := 1; i <= auto.MaxShards; i++ {
			expected[fmt.Sprintf("autosqlite-%04d", i)] = true
		}
	}
	if len(m.Shards) != len(expected) || m.MaxShards < len(expected) {
		return nil, invalid
	}
	for id := range expected {
		if _, ok := m.Shards[id]; !ok {
			return nil, invalid
		}
	}
	window, err := time.ParseDuration(m.Window)
	if err != nil || window <= 0 {
		return nil, invalid
	}
	timeout, err := time.ParseDuration(m.Timeout)
	if err != nil || timeout <= 0 {
		return nil, invalid
	}
	policy := platform.BalanceMeasurementPolicy{SourceID: m.SourceID, Window: window, MaxEvidence: m.MaxEvidence,
		Resources: make(map[platform.BalanceMeasurementResource]platform.BalanceMeasurementRule),
		Shards:    make(map[string]platform.BalanceMeasurementResources)}
	for _, r := range m.Resources {
		metric, ok := balanceMetrics[r.Metric]
		key := platform.BalanceMeasurementResource{Metric: metric, ID: r.ID}
		if _, duplicate := policy.Resources[key]; !ok || duplicate || r.ID == "" {
			return nil, invalid
		}
		policy.Resources[key] = platform.BalanceMeasurementRule{SampleMethod: r.SampleMethod, DemandMethod: r.DemandMethod,
			MaxSampleError: r.MaxSampleError, MaxDemandError: r.MaxDemandError, Capacity: r.Capacity}
	}
	for id, metrics := range m.Shards {
		if len(metrics) != len(balanceMetrics) {
			return nil, invalid
		}
		var resources platform.BalanceMeasurementResources
		for name, resource := range metrics {
			metric, ok := balanceMetrics[name]
			if !ok || resource == "" {
				return nil, invalid
			}
			resources[metric] = resource
		}
		policy.Shards[id] = resources
	}
	read := func(path string) ([]byte, error) {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return nil, invalid
		}
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 || len(data) > 1<<20 {
			return nil, invalid
		}
		return data, nil
	}
	ca, err := read(m.CAFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, invalid
	}
	certPEM, err := read(m.CertificateFile)
	if err != nil {
		return nil, err
	}
	keyPEM, err := read(m.PrivateKeyFile)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, invalid
	}
	measurements, err := platform.NewBalanceMeasurements(platform.BalanceMeasurementConfig{
		Endpoint: m.Endpoint, ServerName: m.ServerName, Roots: roots, Certificate: cert, Timeout: timeout,
		MaxBytes: m.MaxBytes, MaxConnections: m.MaxConnections, MaxShards: m.MaxShards,
		MaxSamples: m.MaxSamples, MaxPartitions: m.MaxPartitions, Policy: policy,
	})
	if err != nil {
		return nil, invalid
	}
	shards.AutoBalance = &platform.AutoBalanceConfig{Interval: interval, Scopes: scopes, Measurements: measurements}
	return measurements, nil
}
