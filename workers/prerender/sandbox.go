package prerender

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zubrium/cdn/pkg/contracts"
	"github.com/Zubrium/cdn/pkg/contracts/dockerexecutor"
)

var (
	containerSequence     atomic.Uint64
	ErrSandboxUnavailable = errors.New("prerender sandbox preflight failed")
	//go:embed runner.mjs
	runnerSource []byte
	//go:embed image/seccomp.json
	seccompProfile []byte
)

// SandboxState is the read-only proof gathered from inside the exact container
// used for rendering. It is never derived from host state.
type SandboxState struct {
	Backend          string    `json:"backend"`
	Image            string    `json:"image"`
	Platform         string    `json:"platform"`
	SeccompMode      int       `json:"seccomp_mode"`
	CapEff           string    `json:"cap_eff"`
	NoNewPrivs       bool      `json:"no_new_privs"`
	CPUQuota         string    `json:"cpu_quota"`
	MemoryLimitBytes int64     `json:"memory_limit_bytes"`
	PIDsLimit        int64     `json:"pids_limit"`
	ReadOnlyRootFS   bool      `json:"read_only_root_fs"`
	NetworkDenied    bool      `json:"network_denied"`
	BrowserVersion   string    `json:"browser_version"`
	VerifiedAt       time.Time `json:"verified_at"`
}

// DockerSandboxConfig is trusted startup configuration. Every limit is
// explicit and the image must be pinned by digest.
type DockerSandboxConfig struct {
	Image            string
	Platform         string
	Executor         dockerexecutor.Config
	StagingRoot      string
	CPUs             string
	MemoryLimitBytes int64
	PIDsLimit        int64
	MaxDocumentBytes int64
	Timeout          time.Duration
}

// DockerSandbox renders one trusted, bounded document in a one-shot Linux
// container. The kernel enforces seccomp, dropped capabilities, no-new-privs,
// cgroup limits, read-only rootfs and no network. Staged inputs are mounted read-only and the browser has a bounded tmpfs.
type DockerSandbox struct {
	config DockerSandboxConfig
	state  SandboxState
}

func NewDockerSandbox(ctx context.Context, config DockerSandboxConfig) (*DockerSandbox, error) {
	if err := validateSandboxConfig(config); err != nil {
		return nil, err
	}
	sandbox := &DockerSandbox{config: config}
	state, err := sandbox.Probe(ctx)
	if err != nil {
		return nil, err
	}
	sandbox.state = state
	return sandbox, nil
}

func (s *DockerSandbox) Isolated() bool {
	return s != nil && !s.state.VerifiedAt.IsZero() && s.state.SeccompMode >= 2 &&
		s.state.CapEff == strings.Repeat("0", 16) && s.state.NoNewPrivs && s.state.ReadOnlyRootFS &&
		s.state.NetworkDenied && s.state.CPUQuota != "" && s.state.MemoryLimitBytes > 0 &&
		s.state.PIDsLimit > 0 && s.state.BrowserVersion != ""
}

func (s *DockerSandbox) SandboxState() SandboxState {
	if s == nil {
		return SandboxState{}
	}
	return s.state
}

type sandboxResponse struct {
	State     SandboxState `json:"state"`
	Fragments []string     `json:"fragments"`
	Document  string       `json:"document"`
}

// Probe starts the same browser with the same limits used for rendering.
func (s *DockerSandbox) Probe(ctx context.Context) (SandboxState, error) {
	out, err := s.execute(ctx, "probe", nil, nil)
	return out.State, err
}

func (s *DockerSandbox) execute(ctx context.Context, mode string, payload []byte, files []renderFile) (sandboxResponse, error) {
	if s == nil || ctx == nil {
		return sandboxResponse{}, ErrSandboxUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, s.config.Timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return sandboxResponse{}, err
	}
	work, err := s.newWorkDir()
	if err != nil {
		return sandboxResponse{}, err
	}
	defer os.RemoveAll(work)
	input := filepath.Join(work, "input")
	if err := os.Mkdir(input, 0o755); err != nil {
		return sandboxResponse{}, ErrSandboxUnavailable
	}
	stage := func(name string, data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(input, name), data, 0o644); err != nil {
			return ErrSandboxUnavailable
		}
		return nil
	}
	if err := stage("runner.mjs", runnerSource); err != nil {
		return sandboxResponse{}, err
	}
	if mode == "render" {
		if err := stage("render.json", payload); err != nil {
			return sandboxResponse{}, err
		}
		for index, file := range files {
			if err := stage(strconv.Itoa(index), file.body); err != nil {
				return sandboxResponse{}, err
			}
		}
	}
	profile := filepath.Join(work, "seccomp.json")
	if err := os.WriteFile(profile, seccompProfile, 0o600); err != nil {
		return sandboxResponse{}, ErrSandboxUnavailable
	}
	name := "zubrium-prerender-" + strconv.FormatUint(containerSequence.Add(1), 10) + "-" +
		strconv.FormatInt(time.Now().UnixNano(), 10)
	args := []string{
		"run", "--rm", "--name", name, "--platform", s.config.Platform, "--pull", "never", "--init",
		"--network", "none", "--read-only", "--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges:true", "--security-opt", "seccomp=" + profile,
		"--cpus", s.config.CPUs, "--memory", strconv.FormatInt(s.config.MemoryLimitBytes, 10),
		"--memory-swap", strconv.FormatInt(s.config.MemoryLimitBytes, 10),
		"--pids-limit", strconv.FormatInt(s.config.PIDsLimit, 10),
		"--env", "HOME=/tmp", "--env", "TZ=UTC", "--mount", "type=bind,src=" + input + ",dst=/input,readonly",
		"--user", "pwuser", "--entrypoint", "/usr/bin/node", s.config.Image, "/input/runner.mjs", mode,
	}
	output := boundedOutput{remaining: s.config.MaxDocumentBytes*6 + 65536}
	stderr := boundedOutput{remaining: 8192}
	cmd := s.docker(ctx, args...)
	cmd.Stdout = &output
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = s.docker(cleanup, "rm", "-f", name).Run()
		if ctx.Err() != nil {
			return sandboxResponse{}, ctx.Err()
		}
		return sandboxResponse{}, sandboxFailure(sandboxFailureCode(stderr.buffer.Bytes()))
	}
	var out sandboxResponse
	if output.exceeded || json.Unmarshal(output.buffer.Bytes(), &out) != nil {
		return sandboxResponse{}, sandboxFailure("invalid_runner_output")
	}
	out.State.Backend = "docker-linux"
	out.State.Image = s.config.Image
	out.State.Platform = s.config.Platform
	out.State.VerifiedAt = time.Now().UTC()
	check := DockerSandbox{state: out.State}
	if !check.Isolated() || !cpuLimitMatches(s.config.CPUs, out.State.CPUQuota) ||
		out.State.MemoryLimitBytes != s.config.MemoryLimitBytes || out.State.PIDsLimit != s.config.PIDsLimit {
		return sandboxResponse{}, sandboxFailure("sandbox_isolation_mismatch")
	}
	return out, nil
}

// sandboxFailureCode maps untrusted process output to a small, fixed diagnostic
// vocabulary. Raw stderr can contain feature code, paths, or data and must not
// cross the worker boundary into durable Coordinator task records.
func sandboxFailureCode(stderr []byte) string {
	message := string(stderr)
	switch {
	case strings.Contains(message, "style_unavailable"):
		return "feature_style_unavailable"
	case strings.Contains(message, "render_failed"):
		return "feature_render_failed"
	case strings.Contains(message, "invalid media context"), strings.Contains(message, "invalid feature context"),
		strings.Contains(message, "secret-like key in feature context"):
		return "runtime_context_invalid"
	case strings.Contains(message, "SyntaxError"), strings.Contains(message, "ReferenceError"), strings.Contains(message, "TypeError"):
		return "runner_javascript_error"
	default:
		return "container_exit"
	}
}

func sandboxFailure(code string) error {
	switch code {
	case "feature_style_unavailable", "feature_render_failed", "runtime_context_invalid", "runner_javascript_error",
		"invalid_runner_output", "sandbox_isolation_mismatch", "container_exit":
		return fmt.Errorf("%w: %s", ErrSandboxUnavailable, code)
	default:
		return fmt.Errorf("%w: container_exit", ErrSandboxUnavailable)
	}
}

func cpuLimitMatches(configured, observed string) bool {
	cpus, err := strconv.ParseFloat(configured, 64)
	fields := strings.Fields(observed)
	if err != nil || len(fields) != 2 || !(cpus > 0) || math.IsInf(cpus, 0) {
		return false
	}
	quota, qerr := strconv.ParseInt(fields[0], 10, 64)
	period, perr := strconv.ParseInt(fields[1], 10, 64)
	return qerr == nil && perr == nil && quota > 0 && period > 0 &&
		math.Abs(float64(quota)-cpus*float64(period)) <= 1
}

func (s *DockerSandbox) docker(ctx context.Context, args ...string) *exec.Cmd {
	commandArgs := append(s.config.Executor.CLIArgs(), args...)
	cmd := exec.CommandContext(ctx, s.config.Executor.Binary, commandArgs...)
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "PATH=/usr/bin:/bin"}
	return cmd
}

type boundedOutput struct {
	buffer    bytes.Buffer
	remaining int64
	exceeded  bool
}

func (out *boundedOutput) Write(data []byte) (int, error) {
	if int64(len(data)) > out.remaining {
		out.exceeded = true
		return len(data), nil
	}
	out.remaining -= int64(len(data))
	return out.buffer.Write(data)
}

func (s *DockerSandbox) newWorkDir() (string, error) {
	work, err := os.MkdirTemp(s.config.StagingRoot, "prerender-")
	if err != nil {
		return "", ErrSandboxUnavailable
	}
	if err := os.Chmod(work, 0o700); err != nil {
		os.RemoveAll(work)
		return "", ErrSandboxUnavailable
	}
	return work, nil
}

func validateSandboxConfig(config DockerSandboxConfig) error {
	if !contracts.IsPinnedDockerImageReference(config.Image) ||
		(config.Platform != "linux/amd64" && config.Platform != "linux/arm64") ||
		config.Executor.ValidateMaterial() != nil ||
		!filepath.IsAbs(config.StagingRoot) || filepath.Clean(config.StagingRoot) != config.StagingRoot ||
		config.CPUs == "" || config.MemoryLimitBytes <= 0 || config.PIDsLimit <= 0 ||
		config.MaxDocumentBytes <= 0 || config.MaxDocumentBytes > 16<<20 || config.Timeout <= 0 {
		return ErrSandboxUnavailable
	}
	info, err := os.Lstat(config.StagingRoot)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return ErrSandboxUnavailable
	}
	return nil
}
