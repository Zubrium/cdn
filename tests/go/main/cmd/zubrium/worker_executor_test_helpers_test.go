//go:build website_acceptance

package main

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/Zubrium/cdn/pkg/contracts/dockerexecutor"
)

func websiteTestExecutor(t testing.TB) dockerexecutor.Config {
	t.Helper()
	config := dockerexecutor.Config{
		Binary:         os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_BINARY"),
		Host:           os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_HOST"),
		CACertFile:     os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE"),
		ClientCertFile: os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE"),
		ClientKeyFile:  os.Getenv("WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE"),
	}
	if err := config.ValidateMaterial(); err != nil {
		t.Fatal("set run-scoped Docker executor endpoint and private mTLS material")
	}
	return config
}

func websiteExecutorCommand(ctx context.Context, executor dockerexecutor.Config, args ...string) *exec.Cmd {
	commandArgs := append(executor.CLIArgs(), args...)
	command := exec.CommandContext(ctx, executor.Binary, commandArgs...)
	command.Env = []string{"LANG=C", "LC_ALL=C", "PATH=/usr/bin:/bin"}
	return command
}
