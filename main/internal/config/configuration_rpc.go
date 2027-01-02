package appconfig

import (
	"encoding/base64"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"time"
)

// ConfigurationRPC is the dedicated Core management listener. Certificates
// are loaded by composition, and secrets are read only from named variables.
type ConfigurationRPC struct {
	SystemID              string `yaml:"system_id"`
	Address               string `yaml:"address"`
	CertificateFile       string `yaml:"certificate_file"`
	PrivateKeyFile        string `yaml:"private_key_file"`
	ClientCAFile          string `yaml:"client_ca_file"`
	SigningKeyEnv         string `yaml:"signing_key_env"`
	ServiceCredentialEnv  string `yaml:"service_credential_env"`
	PlanTTL               string `yaml:"plan_ttl"`
	ReceiptTTL            string `yaml:"receipt_ttl"`
	OperationPollInterval string `yaml:"operation_poll_interval"`
	OperationWaitTimeout  string `yaml:"operation_wait_timeout"`
	LookupPageSize        int    `yaml:"lookup_page_size"`
	LookupMaxPages        int    `yaml:"lookup_max_pages"`
	MaxResources          int    `yaml:"max_resources"`
	MaxRequestBytes       int64  `yaml:"max_request_bytes"`
	MaxHeaderBytes        int    `yaml:"max_header_bytes"`
	ReadHeaderTimeout     string `yaml:"read_header_timeout"`
	ReadTimeout           string `yaml:"read_timeout"`
	WriteTimeout          string `yaml:"write_timeout"`
	IdleTimeout           string `yaml:"idle_timeout"`
}

type ConfigurationRPCSettings struct {
	SystemID, Address, CertificateFile, PrivateKeyFile, ClientCAFile               string
	ServiceCredential                                                              string
	SigningKey                                                                     []byte
	PlanTTL, ReceiptTTL, ReadHeaderTimeout, ReadTimeout, WriteTimeout, IdleTimeout time.Duration
	OperationPollInterval, OperationWaitTimeout                                    time.Duration
	LookupPageSize, LookupMaxPages                                                 int
	MaxResources, MaxHeaderBytes                                                   int
	MaxRequestBytes                                                                int64
}

var configurationSystemID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func resolveConfigurationRPC(c *ConfigurationRPC, getenv func(string) string) (*ConfigurationRPCSettings, error) {
	if c == nil {
		return nil, nil
	}
	invalid := errors.New("invalid explicit configuration RPC settings")
	if !configurationSystemID.MatchString(c.SystemID) || !envName.MatchString(c.SigningKeyEnv) ||
		!envName.MatchString(c.ServiceCredentialEnv) || c.MaxResources < 1 || c.MaxResources > 10000 ||
		c.LookupPageSize < 1 || c.LookupPageSize > 1000 || c.LookupMaxPages < 1 || c.LookupMaxPages > 10000 ||
		c.MaxRequestBytes < 1024 || c.MaxRequestBytes > 16<<20 || c.MaxHeaderBytes < 1024 || c.MaxHeaderBytes > 1<<20 {
		return nil, invalid
	}
	if host, port, err := net.SplitHostPort(c.Address); err != nil || host == "" || port == "" {
		return nil, invalid
	}
	for _, path := range []string{c.CertificateFile, c.PrivateKeyFile, c.ClientCAFile} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == string(filepath.Separator) {
			return nil, invalid
		}
	}
	key, err := base64.StdEncoding.DecodeString(getenv(c.SigningKeyEnv))
	credential := getenv(c.ServiceCredentialEnv)
	if err != nil || len(key) < 32 || credential == "" {
		return nil, invalid
	}
	out := &ConfigurationRPCSettings{SystemID: c.SystemID, Address: c.Address, CertificateFile: c.CertificateFile,
		PrivateKeyFile: c.PrivateKeyFile, ClientCAFile: c.ClientCAFile, SigningKey: key, ServiceCredential: credential,
		LookupPageSize: c.LookupPageSize, LookupMaxPages: c.LookupMaxPages, MaxResources: c.MaxResources, MaxRequestBytes: c.MaxRequestBytes, MaxHeaderBytes: c.MaxHeaderBytes}
	for _, item := range []struct {
		raw  string
		dest *time.Duration
	}{
		{c.PlanTTL, &out.PlanTTL}, {c.ReceiptTTL, &out.ReceiptTTL}, {c.ReadHeaderTimeout, &out.ReadHeaderTimeout},
		{c.ReadTimeout, &out.ReadTimeout}, {c.WriteTimeout, &out.WriteTimeout}, {c.IdleTimeout, &out.IdleTimeout},
		{c.OperationPollInterval, &out.OperationPollInterval}, {c.OperationWaitTimeout, &out.OperationWaitTimeout},
	} {
		value, err := time.ParseDuration(item.raw)
		if err != nil || value <= 0 {
			return nil, invalid
		}
		*item.dest = value
	}
	if out.ReceiptTTL <= out.PlanTTL || out.OperationPollInterval > out.OperationWaitTimeout {
		return nil, invalid
	}
	return out, nil
}
