package dockerexecutor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func validConfig(directory string) Config {
	return Config{
		Binary: "/usr/bin/docker", Host: "tcp://executor.internal:2376",
		CACertFile:     filepath.Join(directory, "ca.pem"),
		ClientCertFile: filepath.Join(directory, "client.pem"),
		ClientKeyFile:  filepath.Join(directory, "client-key.pem"),
	}
}

func TestConfigRequiresRemoteTCPAndExplicitMutualTLS(t *testing.T) {
	directory := t.TempDir()
	base := validConfig(directory)
	if err := base.Validate(); err != nil {
		t.Fatalf("complete executor config rejected: %v", err)
	}
	if got, want := base.CLIArgs(), []string{
		"--host", base.Host, "--tlsverify",
		"--tlscacert", base.CACertFile, "--tlscert", base.ClientCertFile,
		"--tlskey", base.ClientKeyFile,
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("CLIArgs() = %#v, want %#v", got, want)
	}
	for _, host := range []string{
		"", "unix:///var/run/docker.sock", "tcp://127.0.0.1:2376", "tcp://0.0.0.0:2376",
		"tcp://executor.internal", "tcp://executor.internal:0", "tcp://executor.internal:65536",
		"tcp://user@executor.internal:2376", "tcp://executor.internal:2376/path", "http://executor.internal:2376",
	} {
		t.Run(strings.ReplaceAll(host, "/", "_"), func(t *testing.T) {
			config := base
			config.Host = host
			if err := config.Validate(); err == nil {
				t.Fatalf("unsafe or incomplete endpoint %q was accepted", host)
			}
		})
	}
	for _, mutate := range []func(*Config){
		func(c *Config) { c.Binary = "docker" },
		func(c *Config) { c.CACertFile = "" },
		func(c *Config) { c.ClientCertFile = c.CACertFile },
		func(c *Config) { c.ClientKeyFile = "/tmp/../key.pem" },
	} {
		config := base
		mutate(&config)
		if err := config.Validate(); err == nil {
			t.Fatalf("invalid executor config %+v was accepted", config)
		}
	}
}

func TestValidateMaterialRequiresPrivateReadableRegularFiles(t *testing.T) {
	directory := t.TempDir()
	config := validConfig(directory)
	for _, path := range []string{config.CACertFile, config.ClientCertFile, config.ClientKeyFile} {
		mode := os.FileMode(0o644)
		if path == config.ClientKeyFile {
			mode = 0o600
		}
		if err := os.WriteFile(path, []byte("test material"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.ValidateMaterial(); err != nil {
		t.Fatalf("valid private material rejected: %v", err)
	}
	if err := os.Chmod(config.ClientKeyFile, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := config.ValidateMaterial(); err == nil {
		t.Fatal("group-readable private key was accepted")
	}
	if err := os.Chmod(config.ClientKeyFile, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(config.ClientCertFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(config.CACertFile, config.ClientCertFile); err != nil {
		t.Fatal(err)
	}
	if err := config.ValidateMaterial(); err == nil {
		t.Fatal("symlinked client certificate was accepted")
	}
}
