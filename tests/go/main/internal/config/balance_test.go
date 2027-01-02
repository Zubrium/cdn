package appconfig

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

func TestBalanceRequiresExplicitPhysicalInventoryAndTrustedSource(t *testing.T) {
	root := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "qa"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := filepath.Join(root, "ca.pem"), filepath.Join(root, "key.pem")
	for path, data := range map[string][]byte{certFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), keyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	metrics := map[string]string{}
	rules := []BalanceResource{}
	for name := range balanceMetrics {
		metrics[name] = name
		rules = append(rules, BalanceResource{Metric: name, ID: name, SampleMethod: "sample", DemandMethod: "demand", Capacity: 100})
	}
	cfg := Core{Sharding: &ShardingConfig{SystemID: "system", Balancing: &BalanceConfig{
		Interval: "1s", Scopes: []BalanceScope{{Module: "engine.test", Namespace: "records", Window: 3, MinWindowDuration: "2s", MaxSampleGap: "1s", MaxSampleAge: "5s", Cooldown: "1m", HighWatermark: .8, MinImprovement: .1}},
		Measurements: BalanceMeasurementConfig{Endpoint: "https://example.test/measure", ServerName: "example.test", CAFile: certFile, CertificateFile: certFile, PrivateKeyFile: keyFile,
			Timeout: "1s", MaxBytes: 65536, MaxConnections: 2, MaxShards: 2, MaxSamples: 10, MaxPartitions: 10,
			SourceID: "trusted", Window: "5s", MaxEvidence: 1000, Resources: rules, Shards: map[string]map[string]string{"system": metrics}},
	}}}
	shards := &platform.ShardingConfig{}
	source, err := cfg.resolveBalance(shards)
	if err != nil || source == nil || shards.AutoBalance == nil {
		t.Fatalf("valid configuration: %v", err)
	}
	source.Close()
	delete(metrics, "cpu")
	if _, err := cfg.resolveBalance(&platform.ShardingConfig{}); err == nil {
		t.Fatal("accepted incomplete physical inventory")
	}
	metrics["cpu"] = "cpu"
	cfg.Sharding.Balancing.Measurements.SourceID = ""
	if _, err := cfg.resolveBalance(&platform.ShardingConfig{}); err == nil {
		t.Fatal("accepted untrusted source")
	}
}
