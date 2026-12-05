// Package dockerexecutor defines the explicit transport contract used by
// sandbox workers to reach a dedicated Docker Engine.
package dockerexecutor

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var ErrInvalidConfig = errors.New("invalid isolated Docker executor configuration")

// Config contains the only supported worker-to-executor transport: mutually
// authenticated TLS to a TCP endpoint. Local Docker sockets and ambient CLI
// contexts are deliberately outside this contract.
type Config struct {
	Binary         string
	Host           string
	CACertFile     string
	ClientCertFile string
	ClientKeyFile  string
}

func (c Config) Validate() error {
	parsed, err := url.Parse(c.Host)
	if err != nil || parsed.Scheme != "tcp" || parsed.Opaque != "" || parsed.User != nil ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrInvalidConfig
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	port, portErr := strconv.Atoi(portText)
	if err != nil || strings.TrimSpace(host) != host || host == "" || portErr != nil || port < 1 || port > 65535 {
		return ErrInvalidConfig
	}
	if address := net.ParseIP(host); address != nil && (address.IsLoopback() || address.IsUnspecified() || address.IsLinkLocalUnicast()) {
		return ErrInvalidConfig
	}
	if strings.TrimSpace(c.Binary) != c.Binary || c.Binary == "" || !filepath.IsAbs(c.Binary) || filepath.Clean(c.Binary) != c.Binary {
		return ErrInvalidConfig
	}
	for _, path := range []string{c.CACertFile, c.ClientCertFile, c.ClientKeyFile} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == string(filepath.Separator) {
			return ErrInvalidConfig
		}
	}
	if c.CACertFile == c.ClientCertFile || c.CACertFile == c.ClientKeyFile || c.ClientCertFile == c.ClientKeyFile {
		return ErrInvalidConfig
	}
	return nil
}

// ValidateMaterial confirms the client has readable, non-symlinked TLS files
// and that the private key is not accessible to group or other users.
func (c Config) ValidateMaterial() error {
	if err := c.Validate(); err != nil {
		return err
	}
	for index, path := range []string{c.CACertFile, c.ClientCertFile, c.ClientKeyFile} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return ErrInvalidConfig
		}
		if index == 2 && info.Mode().Perm()&0o077 != 0 || index < 2 && info.Mode().Perm()&0o022 != 0 {
			return ErrInvalidConfig
		}
		file, err := os.Open(path)
		if err != nil {
			return ErrInvalidConfig
		}
		if err := file.Close(); err != nil {
			return ErrInvalidConfig
		}
	}
	return nil
}

// CLIArgs returns mandatory global flags. Every command uses this prefix so
// it cannot fall back to a local socket, default context, or ambient config.
func (c Config) CLIArgs() []string {
	return []string{
		"--host", c.Host,
		"--tlsverify",
		"--tlscacert", c.CACertFile,
		"--tlscert", c.ClientCertFile,
		"--tlskey", c.ClientKeyFile,
	}
}
