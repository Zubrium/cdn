package appconfig

import (
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

type PlacementAuthorityConfig struct {
	Endpoint         string `yaml:"endpoint"`
	ServerName       string `yaml:"server_name"`
	CAFile           string `yaml:"ca_file"`
	CertificateFile  string `yaml:"certificate_file"`
	PrivateKeyFile   string `yaml:"private_key_file"`
	SigningKeyFile   string `yaml:"signing_key_file"`
	Timeout          string `yaml:"timeout"`
	MaxValidity      string `yaml:"max_validity"`
	MaxResponseBytes int64  `yaml:"max_response_bytes"`
	MaxPayloadBytes  int    `yaml:"max_payload_bytes"`
	MaxResources     int    `yaml:"max_resources"`
	MaxConcurrent    int    `yaml:"max_concurrent"`
}

func (c Core) resolvePlacementAuthority() (*platform.PlacementAuthority, error) {
	if c.PlacementAuthority == nil {
		return nil, nil
	}
	a := c.PlacementAuthority
	invalid := errors.New("invalid Core placement authority configuration")
	for _, path := range []string{a.CAFile, a.CertificateFile, a.PrivateKeyFile, a.SigningKeyFile} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return nil, invalid
		}
	}
	timeout, err := time.ParseDuration(a.Timeout)
	if err != nil || timeout <= 0 {
		return nil, invalid
	}
	validity, err := time.ParseDuration(a.MaxValidity)
	if err != nil || validity <= 0 {
		return nil, invalid
	}
	readPEM := func(path string) ([]byte, error) {
		b, err := os.ReadFile(path)
		if err != nil || len(b) == 0 || len(b) > 1<<20 {
			return nil, invalid
		}
		return b, nil
	}
	ca, err := readPEM(a.CAFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, invalid
	}
	certPEM, err := readPEM(a.CertificateFile)
	if err != nil {
		return nil, err
	}
	keyPEM, err := readPEM(a.PrivateKeyFile)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, invalid
	}
	signingPEM, err := readPEM(a.SigningKeyFile)
	if err != nil {
		return nil, err
	}
	block, rest := pem.Decode(signingPEM)
	if block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 {
		return nil, invalid
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, invalid
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, invalid
	}
	authority, err := platform.NewPlacementAuthority(platform.PlacementAuthorityConfig{
		Endpoint: a.Endpoint, ServerName: a.ServerName, Roots: roots, Certificate: cert, SigningKey: key,
		Timeout: timeout, MaxValidity: validity, MaxResponseBytes: a.MaxResponseBytes,
		MaxPayloadBytes: a.MaxPayloadBytes, MaxResources: a.MaxResources, MaxConcurrent: a.MaxConcurrent,
	})
	if err != nil {
		return nil, invalid
	}
	return authority, nil
}
